package app

import (
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"time"

	"github.com/chenz/chat-analyze/internal/archive"
	"github.com/chenz/chat-analyze/internal/importer"
	"github.com/chenz/chat-analyze/internal/index"
)

// 超大导入的确认阈值：解析完后才知道真实规模，所以由服务端在写库前拦截。
const (
	largeImportMessages = 20000
	largeImportBytes    = 2 << 20 // 2MB 正文
)

// LargeImportError 表示本次导入超过阈值，需要用户显式确认。
type LargeImportError struct {
	Parsed int   `json:"parsed"`
	Bytes  int64 `json:"bytes"`
}

func (e *LargeImportError) Error() string { return "本次导入较大，请确认后继续" }

// ImportRequest 是页面提交的一次补充导入。
//
// 三种输入按优先级：zipBase64 > jsonText > text。
// zip 是手机端全量导出的推荐形式：6.1MB 文本打成 zip 后只有一两 MB，
// 用户不需要在对话里分 173 批复制粘贴。
type ImportRequest struct {
	Source      string `json:"source"`
	Account     string `json:"account"`
	SessionID   string `json:"sessionId"`
	SessionName string `json:"sessionName,omitempty"`
	// Self 是「我」的昵称；留空时从已有消息里自动推断。
	Self string `json:"self,omitempty"`
	// CreateMissing 为 true 时，归档里没有的会话会自动新建（全量补全）。
	CreateMissing bool `json:"createMissing"`
	// ConfirmLarge 由前端在用户确认后置为 true。
	ConfirmLarge bool `json:"confirmLarge"`

	Text      string `json:"text,omitempty"`
	ZipBase64 string `json:"zipBase64,omitempty"`
	JSONText  string `json:"jsonText,omitempty"`
}

// ImportResult 返回给页面用于展示导入效果。
type ImportResult struct {
	Sessions []importer.SessionResult `json:"sessions"`
	Parsed   int                      `json:"parsed"`
	Added    int                      `json:"added"`
	Skipped  int                      `json:"skipped"`
	Created  int                      `json:"created"`
	Bytes    int64                    `json:"bytes"`
	// Unmatched 是「归档里没有、且未允许新建」的会话名。
	Unmatched []string `json:"unmatched,omitempty"`

	// 单会话模式的兼容字段（前端展示「会话现在共 N 条」用）。
	SessionID    string     `json:"sessionId,omitempty"`
	SessionName  string     `json:"sessionName,omitempty"`
	SessionTotal int        `json:"sessionTotal,omitempty"`
	FirstAt      *time.Time `json:"firstAt,omitempty"`
	LastAt       *time.Time `json:"lastAt,omitempty"`

	// BadLines 是格式化后的坏消息位置，例如「施睿华.txt 第 12 行」。
	BadLines     []string    `json:"badLines,omitempty"`
	BadLineCount int         `json:"badLineCount"`
	Files        []string    `json:"files,omitempty"`
	Ignored      []string    `json:"ignored,omitempty"`
	Warnings     []string    `json:"warnings,omitempty"`
	Synced       index.Stats `json:"synced"`
}

// needsConfirm 判断是否需要用户确认后再写入。
func needsConfirm(messages int, bytes int64) bool {
	return messages > largeImportMessages || bytes > largeImportBytes
}

// normalizeSelf 过滤提示词里的占位符，避免被当成真实昵称。
func normalizeSelf(s string) string {
	s = strings.TrimSpace(s)
	switch s {
	case "", "我的昵称", "（我的昵称）", "<我的昵称>", "昵称":
		return ""
	}
	return s
}

// ImportText 解析并合并补充聊天记录，成功后自动增量同步索引。
func (s *Service) ImportText(ctx context.Context, req ImportRequest) (ImportResult, error) {
	var res ImportResult

	if req.Source == "" || req.Account == "" {
		return res, errors.New("缺少来源或账号")
	}
	if req.Source == "mix" {
		return res, errors.New("融合视图不能作为导入目标，请选择具体账号")
	}
	// 来源与账号来自 HTTP，必须走归档路径校验，避免 ../ 穿越到数据根之外。
	if err := archive.SafeRel(req.Source); err != nil {
		return res, fmt.Errorf("来源标识非法: %w", err)
	}
	if err := archive.SafeRel(req.Account); err != nil {
		return res, fmt.Errorf("账号标识非法: %w", err)
	}

	// 导出会把整份归档目录原子替换掉，此时再往 imports/ 里追写会写到即将被删除的目录。
	s.job.mu.Lock()
	exporting := s.job.running
	s.job.mu.Unlock()
	if exporting {
		return res, errors.New("正在导出，请等导出结束后再导入补充记录")
	}

	doc, err := parseImportPayload(req)
	if err != nil {
		return res, err
	}
	if total := doc.TotalMessages(); total == 0 {
		return res, errors.New("没有解析到任何消息")
	}
	res.Bytes = doc.Bytes
	res.Files = doc.Files
	res.Ignored = doc.Ignored

	// 先确认规模再写库：6.1MB / 8.6 万条的全量导入要几十秒，不能悄悄开始。
	if !req.ConfirmLarge && needsConfirm(doc.TotalMessages(), doc.Bytes) {
		return res, &LargeImportError{Parsed: doc.TotalMessages(), Bytes: doc.Bytes}
	}

	sections := doc.Sections
	if len(sections) == 1 && sections[0].Meta.Session == "" {
		// 单会话模式：文本里没有 #session，用页面选中的会话。
		sections[0].Meta.Session = req.SessionName
	}
	// 提示词里会写「我的昵称」占位；如果模型原样抄回来，绝不能当成真实昵称，
	// 否则整份导入的左右方向都会反掉。留空交给 Merge 从已有消息推断。
	self := normalizeSelf(req.Self)
	if self == "" {
		self = normalizeSelf(doc.Meta.Self)
	}

	dir := filepath.Join(s.cfg.DataRoot, req.Source, req.Account)

	// 同一时刻只允许一个导入：两次并发写入会打乱去重与版本号。
	s.activityMu.Lock()
	defer s.activityMu.Unlock()
	s.job.mu.Lock()
	occupied := s.job.running || pending(s.job.snap.Status)
	s.job.mu.Unlock()
	if occupied {
		return res, errors.New("导出任务仍有未完成的断点，请继续或取消后再导入")
	}
	s.job.mu.Lock()
	lockErr := s.claimLocked(s.cfg.DataRoot)
	s.job.mu.Unlock()
	if lockErr != nil {
		return res, lockErr
	}
	defer func() { s.job.mu.Lock(); s.releaseLocked(); s.job.mu.Unlock() }()
	s.importMu.Lock()
	merged, err := importer.Merge(importer.Options{
		Dir:           dir,
		SessionID:     req.SessionID,
		SessionName:   req.SessionName,
		SelfName:      self,
		Sections:      sections,
		CreateMissing: req.CreateMissing,
	})
	s.importMu.Unlock()
	if err != nil {
		return res, err
	}

	res.Sessions = merged.Sessions
	res.Parsed = merged.Parsed
	res.Added = merged.Added
	res.Skipped = merged.Skipped
	res.Created = merged.Created
	res.Unmatched = merged.Unmatched

	if len(merged.Sessions) == 1 {
		one := merged.Sessions[0]
		res.SessionID = one.SessionID
		res.SessionName = one.SessionName
		res.SessionTotal = one.Total
		if !one.FirstAt.IsZero() {
			first := one.FirstAt
			res.FirstAt = &first
		}
		if !one.LastAt.IsZero() {
			last := one.LastAt
			res.LastAt = &last
		}
	}

	// 解析失败的消息不阻断导入，但必须让用户知道「哪份文件的第几条没进来」。
	res.BadLineCount = len(doc.BadLines)
	for i, b := range doc.BadLines {
		if i >= 20 {
			break
		}
		if b.File != "" {
			res.BadLines = append(res.BadLines, fmt.Sprintf("%s 第 %d 行", b.File, b.Line))
		} else {
			res.BadLines = append(res.BadLines, fmt.Sprintf("第 %d 行", b.Line))
		}
	}
	if res.BadLineCount > 0 {
		res.Warnings = append(res.Warnings, fmt.Sprintf(
			"有 %d 条消息无法识别（时间或制表符分隔不对），已跳过", res.BadLineCount))
	}
	if len(doc.Ignored) > 0 {
		shown := doc.Ignored
		if len(shown) > 5 {
			shown = shown[:5]
		}
		msg := "压缩包里跳过了 " + fmt.Sprint(len(doc.Ignored)) + " 个文件：" + strings.Join(shown, "、")
		if len(doc.Ignored) > 5 {
			msg += " 等"
		}
		res.Warnings = append(res.Warnings, msg)
	}
	if len(merged.Unmatched) > 0 {
		shown := merged.Unmatched
		if len(shown) > 5 {
			shown = shown[:5]
		}
		hint := "归档里没有这些会话，已跳过：" + strings.Join(shown, "、")
		if len(merged.Unmatched) > 5 {
			hint += " 等 " + fmt.Sprint(len(merged.Unmatched)) + " 个"
		}
		hint += "。切到「全部会话」模式可以自动新建。"
		res.Warnings = append(res.Warnings, hint)
	}
	if doc.Meta.Platform != "" && doc.Meta.Platform != req.Source {
		res.Warnings = append(res.Warnings, fmt.Sprintf(
			"导入内容标注的来源是 %s，但导入到了 %s，请确认没有选错", doc.Meta.Platform, req.Source))
	}

	// 索引失败不影响已写入的数据：下次启动或手动同步会自动补上。
	st, syncErr := s.Sync(ctx)
	if syncErr != nil {
		res.Warnings = append(res.Warnings, "消息已写入归档，但索引更新失败："+syncErr.Error()+"（重启后会自动重建）")
	} else {
		res.Synced = st
	}
	return res, nil
}

// parseImportPayload 按 zip > json > text 的优先级选择解析器。
func parseImportPayload(req ImportRequest) (importer.Document, error) {
	if strings.TrimSpace(req.ZipBase64) != "" {
		data, err := decodeBase64(req.ZipBase64)
		if err != nil {
			return importer.Document{}, fmt.Errorf("zip 内容不是合法 base64: %w", err)
		}
		if len(data) > 48<<20 {
			return importer.Document{}, errors.New("压缩包超过 48MB，请拆分后再导入")
		}
		return importer.ParseZip(data)
	}
	if strings.TrimSpace(req.JSONText) != "" {
		return importer.ParseJSON([]byte(req.JSONText))
	}
	if strings.TrimSpace(req.Text) != "" {
		return importer.Parse(req.Text)
	}
	return importer.Document{}, errors.New("导入内容为空")
}

// decodeBase64 兼容标准 / 无填充 base64 与 data URL 前缀。
func decodeBase64(s string) ([]byte, error) {
	s = strings.TrimSpace(s)
	if i := strings.Index(s, "base64,"); i >= 0 {
		s = s[i+len("base64,"):]
	}
	if data, err := base64.StdEncoding.DecodeString(s); err == nil {
		return data, nil
	}
	return base64.RawStdEncoding.DecodeString(s)
}
