package importer

import (
	"crypto/md5"
	"encoding/hex"
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/chenz/chat-analyze/internal/archive"
	"github.com/chenz/chat-analyze/internal/model"
)

// Options 描述一次合并：把 Messages 补进归档里的某个会话。
type Options struct {
	// Dir 是归档目录：<数据根>/<source>/<account>。
	Dir string
	// SessionID 优先；为空时按 SessionName 匹配会话名 / 备注。
	SessionID   string
	SessionName string
	// SelfName 是「我」在该会话里显示的昵称；为空时从已有消息里推断。
	SelfName string
	Messages []model.Message
}

// Result 是一次合并的统计。
type Result struct {
	SessionID   string    `json:"sessionId"`
	SessionName string    `json:"sessionName"`
	Parsed      int       `json:"parsed"`
	Added       int       `json:"added"`
	Skipped     int       `json:"skipped"`
	SessionTotal int      `json:"sessionTotal"`
	FirstAt     time.Time `json:"firstAt,omitempty"`
	LastAt      time.Time `json:"lastAt,omitempty"`
}

// Merge 把补充消息写入 <Dir>/imports/messages.jsonl。
//
// 去重口径：同一会话内「发送时间（秒）+ 发送人 + 正文」完全相同的消息视为同一条。
// 这样 PC 端已经导出的部分不会重复出现，重复导入同一份文本也保持幂等。
func Merge(opt Options) (Result, error) {
	res := Result{
		SessionID:   opt.SessionID,
		SessionName: opt.SessionName,
		Parsed:      len(opt.Messages),
	}

	rd, err := archive.Open(opt.Dir)
	if err != nil {
		return res, err
	}
	manifest := rd.Manifest()

	sessions, err := rd.Sessions()
	if err != nil {
		return res, err
	}
	target, err := pickSession(sessions, opt.SessionID, opt.SessionName)
	if err != nil {
		return res, err
	}
	res.SessionID = target.ID
	res.SessionName = target.Title()

	existing := map[string]struct{}{}
	existingIDs := map[string]struct{}{}
	selfCount := map[string]int{}
	allSelfCount := map[string]int{}
	existingCount := 0

	err = rd.IterateMessages(func(m model.Message) error {
		if m.IsSelf && m.SenderName != "" {
			allSelfCount[m.SenderName]++
		}
		if m.SessionID != target.ID {
			return nil
		}
		existingCount++
		existing[fingerprintOf(m)] = struct{}{}
		existingIDs[m.ID] = struct{}{}
		if m.IsSelf && m.SenderName != "" {
			selfCount[m.SenderName]++
		}
		return nil
	})
	if err != nil {
		return res, err
	}

	self := strings.TrimSpace(opt.SelfName)
	if self == "" {
		self = mostFrequent(selfCount)
	}
	if self == "" {
		self = mostFrequent(allSelfCount)
	}
	if self == "" {
		return res, fmt.Errorf("无法判断哪一方是你：请在页面上填写你的昵称（与聊天里显示的昵称一致）后再导入")
	}

	incoming := make([]model.Message, 0, len(opt.Messages))
	seen := map[string]struct{}{}
	for _, m := range opt.Messages {
		if m.SentAt.IsZero() {
			res.Skipped++
			continue
		}
		m.Source = manifest.Source
		m.Account = manifest.Account
		m.SessionID = target.ID
		m.SenderName = strings.TrimSpace(m.SenderName)
		if isSelfAlias(m.SenderName) {
			m.SenderName = self
		}
		m.IsSelf = m.SenderName == self && m.Kind != model.KindSystem
		if m.Kind.IsZero() {
			m.Kind = model.KindOther
		}

		fp := fingerprintOf(m)
		if _, dup := existing[fp]; dup {
			res.Skipped++
			continue
		}
		if _, dup := seen[fp]; dup {
			res.Skipped++
			continue
		}
		seen[fp] = struct{}{}

		m.ID = importID(manifest, m)
		if _, dup := existingIDs[m.ID]; dup {
			res.Skipped++
			continue
		}
		if m.Extra == nil {
			m.Extra = map[string]string{}
		}
		// import: 前缀表示「非来源数据」，与 wechat:/dingtalk: 命名空间并列。
		m.Extra["import:origin"] = "text"
		incoming = append(incoming, m)
	}

	if len(incoming) == 0 {
		res.SessionTotal = existingCount
		return res, nil
	}

	// 保持 seq 单调，便于后续按文件顺序阅读；真正排序仍以 sent_at 为准。
	sort.SliceStable(incoming, func(i, j int) bool { return incoming[i].SentAt.Before(incoming[j].SentAt) })
	var prev int64
	for i := range incoming {
		seq := incoming[i].SentAt.UnixMilli()
		if seq <= prev {
			seq = prev + 1
		}
		incoming[i].Seq = seq
		prev = seq
	}

	if err := archive.AppendImports(opt.Dir, incoming); err != nil {
		return res, err
	}
	if err := archive.BumpImportRevision(opt.Dir); err != nil {
		return res, err
	}

	res.Added = len(incoming)
	res.SessionTotal = existingCount + len(incoming)
	res.FirstAt = incoming[0].SentAt
	res.LastAt = incoming[len(incoming)-1].SentAt
	return res, nil
}

func pickSession(sessions []model.Session, id, name string) (model.Session, error) {
	if id != "" {
		for _, s := range sessions {
			if s.ID == id {
				return s, nil
			}
		}
		return model.Session{}, fmt.Errorf("归档里找不到会话 %q，请重新选择", id)
	}
	want := normalizeName(name)
	if want != "" {
		for _, s := range sessions {
			if normalizeName(s.Title()) == want || normalizeName(s.Name) == want {
				return s, nil
			}
		}
	}
	return model.Session{}, fmt.Errorf("归档里找不到会话 %q：请先导出 PC 端聊天记录，或从会话列表里选择", name)
}

func normalizeName(s string) string {
	return strings.ToLower(strings.TrimSpace(s))
}

// fingerprintOf 是跨来源的去重键。
//
// 只用秒级时间：提示词允许不写秒，同一秒内完全相同的内容本来就无法区分。
func fingerprintOf(m model.Message) string {
	return fmt.Sprintf("%d|%s|%s", m.SentAt.Unix(), strings.TrimSpace(m.SenderName), strings.TrimSpace(m.Text))
}

// importID 生成稳定 ID：同一份文本重复导入会得到同样的 ID。
func importID(manifest archive.Manifest, m model.Message) string {
	sum := md5.Sum([]byte(strings.Join([]string{
		manifest.Source, manifest.Account, m.SessionID,
		fmt.Sprint(m.SentAt.Unix()), m.SenderName, m.Text,
	}, "\x00")))
	return "imp-" + hex.EncodeToString(sum[:8])
}

func isSelfAlias(s string) bool {
	switch strings.TrimSpace(s) {
	case "我", "自己", "本人", "me":
		return true
	}
	return false
}

func mostFrequent(counts map[string]int) string {
	best := ""
	max := 0
	for name, n := range counts {
		if n > max || (n == max && name < best) {
			best, max = name, n
		}
	}
	return best
}
