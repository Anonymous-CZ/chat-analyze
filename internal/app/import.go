package app

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"time"

	"github.com/chenz/chat-analyze/internal/archive"
	"github.com/chenz/chat-analyze/internal/importer"
	"github.com/chenz/chat-analyze/internal/index"
)

// ImportRequest 是从页面提交的一段「外部导出的纯文本聊天记录」。
//
// 典型来源：手机端钉钉的「千问办公」——PC 端钉钉同步不全，
// 手机端能查到的历史通过 AI 导出成文本，再补进同一份归档。
// 文本里可以包含多个 #session 段，一次补全多个会话。
type ImportRequest struct {
	Source      string `json:"source"`
	Account     string `json:"account"`
	SessionID   string `json:"sessionId"`
	SessionName string `json:"sessionName,omitempty"`
	// Self 是「我」的昵称；留空时从已有消息里自动推断。
	Self string `json:"self,omitempty"`
	// CreateMissing 为 true 时，归档里没有的会话会自动新建（全量补全）。
	CreateMissing bool   `json:"createMissing"`
	Text          string `json:"text"`
}

// ImportResult 返回给页面用于展示导入效果。
type ImportResult struct {
	Sessions []importer.SessionResult `json:"sessions"`
	Parsed   int                      `json:"parsed"`
	Added    int                      `json:"added"`
	Skipped  int                      `json:"skipped"`
	Created  int                      `json:"created"`
	// Unmatched 是「归档里没有、且未允许新建」的会话名。
	Unmatched []string `json:"unmatched,omitempty"`

	// 单会话模式的兼容字段（前端展示「会话现在共 N 条」用）。
	SessionID    string     `json:"sessionId,omitempty"`
	SessionName  string     `json:"sessionName,omitempty"`
	SessionTotal int        `json:"sessionTotal,omitempty"`
	FirstAt      *time.Time `json:"firstAt,omitempty"`
	LastAt       *time.Time `json:"lastAt,omitempty"`

	BadLines     []int       `json:"badLines,omitempty"`
	BadLineCount int         `json:"badLineCount"`
	Warnings     []string    `json:"warnings,omitempty"`
	Synced       index.Stats `json:"synced"`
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
	if strings.TrimSpace(req.Text) == "" {
		return res, errors.New("导入内容为空")
	}

	// 导出会把整份归档目录原子替换掉，此时再往 imports/ 里追写会写到即将被删除的目录。
	s.job.mu.Lock()
	exporting := s.job.running
	s.job.mu.Unlock()
	if exporting {
		return res, errors.New("正在导出，请等导出结束后再导入补充记录")
	}

	dir := filepath.Join(s.cfg.DataRoot, req.Source, req.Account)

	doc, err := importer.Parse(req.Text)
	if err != nil {
		return res, err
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

	// 同一时刻只允许一个导入：两次并发写入会打乱去重与版本号。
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

	// 解析失败的行不阻断导入，但必须让用户知道「有内容没进来」。
	res.BadLineCount = len(doc.Skipped)
	if len(doc.Skipped) > 20 {
		res.BadLines = doc.Skipped[:20]
	} else {
		res.BadLines = doc.Skipped
	}
	if res.BadLineCount > 0 {
		res.Warnings = append(res.Warnings, fmt.Sprintf(
			"有 %d 行无法识别（时间或制表符分隔不对），已跳过；可对照提示词重新导出这几条", res.BadLineCount))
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
			"文本头部标注的来源是 %s，但导入到了 %s，请确认没有选错", doc.Meta.Platform, req.Source))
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
