package app

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/chenz/chat-analyze/internal/ai"
	"github.com/chenz/chat-analyze/internal/index"
	"github.com/chenz/chat-analyze/internal/sticker"
)

// StickerJob 是表情任务的进度快照。
//
// 与导出任务一样用轮询而不是 SSE：打标要调外部模型，单张可能好几秒，
// 轮询在这个量级下更简单可靠。
type StickerJob struct {
	Running   bool      `json:"running"`
	Kind      string    `json:"kind"` // sync / classify
	Done      int       `json:"done"`
	Total     int       `json:"total"`
	OK        int       `json:"ok"`
	Message   string    `json:"message"`
	Error     string    `json:"error,omitempty"`
	StartedAt time.Time `json:"startedAt"`
	EndedAt   time.Time `json:"endedAt,omitempty"`

	// Keys/DoneKeys 是本次打标的目标与已处理项。
	// 前端据此在每张卡片上显示 loading，并在处理完后逐张撤掉。
	Keys     []string `json:"keys,omitempty"`
	DoneKeys []string `json:"doneKeys,omitempty"`
}

type stickerJobState struct {
	mu  sync.Mutex
	job StickerJob
}

// Stickers 返回表情库。
func (s *Service) Stickers() *sticker.Store { return s.stickers }

// StickerJob 返回当前任务状态。
func (s *Service) StickerJob() StickerJob {
	s.stickerJob.mu.Lock()
	defer s.stickerJob.mu.Unlock()
	return s.stickerJob.job
}

func (s *Service) updateStickerJob(fn func(*StickerJob)) {
	s.stickerJob.mu.Lock()
	defer s.stickerJob.mu.Unlock()
	fn(&s.stickerJob.job)
}

func (s *Service) beginStickerJob(kind string, total int, keys []string) error {
	s.stickerJob.mu.Lock()
	defer s.stickerJob.mu.Unlock()
	if s.stickerJob.job.Running {
		return errors.New("已有表情任务在进行")
	}
	s.stickerJob.job = StickerJob{
		Running: true, Kind: kind, Total: total, StartedAt: time.Now(), Keys: keys,
	}
	return nil
}

func (s *Service) endStickerJob(err error) {
	s.updateStickerJob(func(j *StickerJob) {
		j.Running = false
		j.EndedAt = time.Now()
		if err != nil {
			j.Error = err.Error()
		}
	})
}

// StartStickerSync 扫描归档里的表情并入库（后台执行）。
func (s *Service) StartStickerSync() error {
	if err := s.beginStickerJob("sync", 0, nil); err != nil {
		return err
	}
	go func() {
		defer func() {
			if r := recover(); r != nil {
				s.endStickerJob(fmt.Errorf("扫描异常: %v", r))
			}
		}()
		s.updateStickerJob(func(j *StickerJob) { j.Message = "正在扫描归档…" })
		res, err := s.stickers.Sync(s.idx, s.cfg.DataRoot)
		s.updateStickerJob(func(j *StickerJob) {
			j.Done = res.Scanned
			j.Total = res.Scanned
			j.OK = res.Added
			switch {
			case res.Scanned == 0:
				j.Message = "当前归档里没有识别到表情（表情包通常是动图 .gif；纯照片不会被收集）"
			case res.Added == 0 && res.Updated > 0:
				j.Message = fmt.Sprintf("没有新表情：已有 %d 张都在库中", res.Updated)
			default:
				msg := fmt.Sprintf("扫描 %d 条引用，新增 %d 张（动图 %d），已有 %d 张",
					res.Scanned, res.Added, res.Animated, res.Updated)
				if res.Fetched > 0 {
					msg += fmt.Sprintf("，其中 %d 张由远端地址下载", res.Fetched)
				}
				if res.Failed > 0 {
					msg += fmt.Sprintf("，%d 张下载失败（地址可能已过期）", res.Failed)
				}
				j.Message = msg
			}
		})
		s.endStickerJob(err)
	}()
	return nil
}

// classifyTask 是一次「打标一批表情」的请求，也是队列元素。
type classifyTask struct {
	items      []sticker.Item
	model      ai.Model
	apiKey     string
	batch      int
	contextFor func(sticker.Item) string
}

// StartStickerClassify 用指定模型给待标注的表情打标（后台执行，可重复入队）。
//
// status / minHits / maxHits 来自页面筛选：只处理用户当前看得到的表情，
// 避免「只看高引用」时仍然把整个库重新打一遍。
// 连点「AI 打标」不再返回「已有任务在进行」：后来的请求进入队列，卡片立刻显示
// loading，等前一批处理完自动继续。
func (s *Service) StartStickerClassify(modelID string, status string, minHits, maxHits int, source, modelOverride string, keys []string, withContext bool) error {
	model, apiKey, err := s.classifyModel(modelID, modelOverride)
	if err != nil {
		return err
	}

	var items []sticker.Item
	if len(keys) > 0 {
		// 手动勾选：按勾选顺序处理，不再套用页面筛选。
		for _, k := range keys {
			if it, ok := s.stickers.Get(k); ok {
				items = append(items, it)
			}
		}
		if len(items) == 0 {
			return errors.New("选中的表情都不在库里，先点「扫描表情」")
		}
	} else {
		items, err = s.stickers.PendingForAI(status, minHits, maxHits, source, 60)
		if err != nil {
			return err
		}
		if len(items) == 0 {
			if status == "reviewed" || status == "ignored" {
				return errors.New("当前筛选是「已确认 / 已忽略」，没有可打标的表情")
			}
			if minHits > 0 || maxHits > 0 {
				return errors.New("当前引用次数筛选下没有待标注的表情，可以放宽筛选或先扫描")
			}
			return errors.New("没有待标注的表情，先点「扫描表情」")
		}
	}

	batch := 4
	var contextFor func(sticker.Item) string
	if withContext {
		// 联合上下文时一张一送：上下文必须和图严格对应，混批容易串号。
		batch = 1
		contextFor = s.stickerContext
	}
	task := classifyTask{items: items, model: model, apiKey: apiKey, batch: batch, contextFor: contextFor}

	keysOf := make([]string, 0, len(items))
	for _, it := range items {
		keysOf = append(keysOf, it.Key)
	}

	s.classifyMu.Lock()
	// 先锁 job 快照再决定入队：扫描任务与打标共用同一个快照，
	// 两边同时开始时必须有一方明确失败，否则进度语义会乱。
	s.stickerJob.mu.Lock()
	if s.stickerJob.job.Running && s.stickerJob.job.Kind != "classify" {
		s.stickerJob.mu.Unlock()
		s.classifyMu.Unlock()
		return errors.New("正在扫描表情，等扫描结束再打标")
	}
	s.classifyQueue = append(s.classifyQueue, task)
	if !s.stickerJob.job.Running {
		s.stickerJob.job = StickerJob{
			Running: true, Kind: "classify", Total: len(items), Keys: keysOf, StartedAt: time.Now(),
			Message: fmt.Sprintf("已加入打标队列，共 %d 张", len(items)),
		}
	} else {
		s.stickerJob.job.Total += len(items)
		s.stickerJob.job.Keys = append(s.stickerJob.job.Keys, keysOf...)
	}
	s.stickerJob.mu.Unlock()

	start := !s.classifyRunning
	s.classifyRunning = true
	s.classifyMu.Unlock()

	if start {
		go s.drainClassify()
	}
	return nil
}

// drainClassify 串行消费打标队列；处理完一批继续下一批。
func (s *Service) drainClassify() {
	defer func() {
		if r := recover(); r != nil {
			s.updateStickerJob(func(j *StickerJob) { j.Error = fmt.Sprintf("打标异常: %v", r) })
			s.classifyMu.Lock()
			s.classifyRunning = false
			s.classifyMu.Unlock()
			s.endStickerJob(nil)
		}
	}()

	for {
		s.classifyMu.Lock()
		if len(s.classifyQueue) == 0 {
			// 在同一把锁里收尾：否则新请求刚入队就被这里置为已完成。
			s.classifyRunning = false
			s.stickerJob.mu.Lock()
			s.stickerJob.job.Running = false
			s.stickerJob.job.EndedAt = time.Now()
			s.stickerJob.mu.Unlock()
			s.classifyMu.Unlock()
			return
		}
		task := s.classifyQueue[0]
		s.classifyQueue = s.classifyQueue[1:]
		s.classifyMu.Unlock()

		s.runClassifyTask(task)
	}
}

// runClassifyTask 执行一批打标，并逐张回报完成情况。
func (s *Service) runClassifyTask(task classifyTask) {
	store := s.assistant.Store()
	client := ai.NewClient(task.model, task.apiKey)
	vision := func(ctx context.Context, prompt string, images []ai.ImagePart) (string, error) {
		if err := store.WaitTurn(ctx, task.model.ID); err != nil {
			return "", err
		}
		return client.Vision(ctx, prompt, images)
	}

	s.classifyMu.Lock()
	queued := len(s.classifyQueue)
	s.classifyMu.Unlock()

	ok, err := s.stickers.Classify(context.Background(), task.items, vision, task.model.Name, task.batch, task.contextFor,
		func(key string) {
			// 每处理完一张就记下来，前端轮询到这里就把那张的 loading 撤掉。
			s.updateStickerJob(func(j *StickerJob) {
				j.DoneKeys = append(j.DoneKeys, key)
				j.Done++
			})
		},
		func(done, total, okCount int, msg string) {
			s.updateStickerJob(func(j *StickerJob) {
				j.Message = msg
				if queued > 0 {
					j.Message = fmt.Sprintf("%s（队列还有 %d 批）", msg, queued)
				}
			})
		})
	s.updateStickerJob(func(j *StickerJob) {
		j.OK += ok
		if err != nil {
			j.Error = explainVisionError(err).Error()
		} else {
			// 后续批次成功说明服务恢复，旧错误不再留着。
			j.Error = ""
		}
	})
}

// stickerContext 取这张表情首次出现位置前后的聊天记录，供模型判断语气。
//
// 只取文字（表情/图片本身没有文字，占了也没用），最多 20 条 / 1200 字：
// 打标的主角仍是图片，上下文只是佐料。
func (s *Service) stickerContext(it sticker.Item) string {
	if it.SampleSession == "" || it.SampleAt <= 0 {
		return ""
	}
	at := time.UnixMilli(it.SampleAt)
	f := index.Filter{Source: it.SampleSource, Account: it.SampleAccount}
	msgs, err := s.idx.RangeMessages(f, it.SampleSession,
		at.Add(-10*time.Minute).UnixMilli(), at.Add(10*time.Minute).UnixMilli(), 0)
	if err != nil {
		return ""
	}

	lines := make([]string, 0, 20)
	chars := 0
	for _, m := range msgs {
		if len(lines) >= 20 || chars >= 1200 {
			break
		}
		body := strings.TrimSpace(m.Text)
		if body == "" {
			body = strings.TrimSpace(m.VoiceText)
		}
		if body == "" {
			continue
		}
		who := m.SenderName
		if m.IsSelf {
			who = "我"
		}
		if who == "" {
			who = m.SenderID
		}
		line := fmt.Sprintf("%s %s：%s", m.SentAt.Format("15:04"), who, truncateRunes(body, 120))
		lines = append(lines, line)
		chars += len([]rune(line))
	}
	return strings.Join(lines, "\n")
}

func truncateRunes(s string, n int) string {
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return string(r[:n]) + "…"
}

// ClassifySticker 给单张表情打标（同步）：点一下等几秒，比排队等整批任务直观。
func (s *Service) ClassifySticker(ctx context.Context, modelID, modelOverride, key string, withContext bool) (sticker.Item, error) {
	if s.StickerJob().Running {
		return sticker.Item{}, errors.New("已有表情任务在进行，等它结束再单独打标")
	}
	item, ok := s.stickers.Get(key)
	if !ok {
		return sticker.Item{}, errors.New("表情不存在")
	}
	model, apiKey, err := s.classifyModel(modelID, modelOverride)
	if err != nil {
		return sticker.Item{}, err
	}

	client := ai.NewClient(model, apiKey)
	vision := func(ctx context.Context, prompt string, images []ai.ImagePart) (string, error) {
		if err := s.assistant.Store().WaitTurn(ctx, model.ID); err != nil {
			return "", err
		}
		return client.Vision(ctx, prompt, images)
	}
	ctxText := ""
	if withContext {
		ctxText = s.stickerContext(item)
	}
	updated, err := s.stickers.ClassifyOne(ctx, item, vision, model.Name, ctxText)
	if err != nil {
		return sticker.Item{}, explainVisionError(err)
	}
	// 单张打标成功说明服务已恢复，顺手清掉上一次批量任务留下的错误横幅。
	s.DismissStickerJobError()
	return updated, nil
}

// DismissStickerJobError 清掉上一次任务的错误提示。
//
// 任务错误是持久化在内存快照里的，不主动清就会一直挂在页面上——
// 供应商恢复、后续打标成功之后还显示红条，很容易让人以为又失败了。
func (s *Service) DismissStickerJobError() {
	s.updateStickerJob(func(j *StickerJob) { j.Error = "" })
}

// classifyModel 解析打标要用的模型与 Key：传空则退化为第一个模型。
// modelOverride 是供应商模型清单里选的 model id，覆盖配置里的默认值。
func (s *Service) classifyModel(modelID, modelOverride string) (ai.Model, string, error) {
	store := s.assistant.Store()
	model, ok := store.Get(modelID)
	if !ok {
		models := store.Models()
		if len(models) == 0 {
			return ai.Model{}, "", errors.New("还没有配置模型，请先到设置里添加")
		}
		model, ok = store.Get(models[0].ID)
	}
	if !ok {
		return ai.Model{}, "", errors.New("找不到可用的模型")
	}
	if v := strings.TrimSpace(modelOverride); v != "" {
		model.Model = v
	}
	apiKey, err := store.APIKey(model)
	if err != nil {
		return ai.Model{}, "", err
	}
	return model, apiKey, nil
}

// explainVisionError 把「网络层」的失败翻译成用户能照做的提示。
//
// 打标必须访问模型服务，本地缓存的只是图片本身；域名解析失败常被误认为
// 「表情没缓存」，所以这里点名说清楚。
func explainVisionError(err error) error {
	if err == nil {
		return nil
	}
	low := strings.ToLower(err.Error())
	switch {
	case strings.Contains(low, "no such host"), strings.Contains(low, "server misbehaving"):
		return fmt.Errorf("模型服务域名解析失败（%w）。表情图片已缓存在本地，打标只需要能访问模型接口：请检查网络、DNS 或代理设置", err)
	case strings.Contains(low, "i/o timeout"), strings.Contains(low, "connection refused"), strings.Contains(low, "connectex"):
		return fmt.Errorf("连不上模型服务（%w）：请检查网络、代理或接口地址", err)
	}
	return err
}
