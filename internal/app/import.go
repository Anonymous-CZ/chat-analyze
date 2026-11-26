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
type ImportRequest struct {
	Source      string `json:"source"`
	Account     string `json:"account"`
	SessionID   string `json:"sessionId"`
	SessionName string `json:"sessionName,omitempty"`
	// Self 是「我」的昵称；留空时从已有消息里自动推断。
	Self string `json:"self,omitempty"`
	Text string `json:"text"`
}

// ImportResult 返回给页面用于展示导入效果。
type ImportResult struct {
	SessionID    string      `json:"sessionId"`
	SessionName  string      `json:"sessionName"`
	Parsed       int         `json:"parsed"`
	Added        int         `json:"added"`
	Skipped      int         `json:"skipped"`
	SessionTotal int         `json:"sessionTotal"`
	FirstAt      *time.Time  `json:"firstAt,omitempty"`
	LastAt       *time.Time  `json:"lastAt,omitempty"`
	BadLines     []int       `json:"badLines,omitempty"`
	BadLineCount int         `json:"badLineCount"`
	Warnings     []string    `json:"warnings,omitempty"`
	Synced       index.Stats `json:"synced"`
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

	parsed, err := importer.Parse(req.Text)
	if err != nil {
		return res, err
	}

	sessionName := req.SessionName
	if sessionName == "" {
		sessionName = parsed.Meta.Session
	}
	self := req.Self
	if self == "" {
		self = parsed.Meta.Self
	}

	// 同一时刻只允许一个导入：两次并发写入会打乱去重与版本号。
	s.importMu.Lock()
	merged, err := importer.Merge(importer.Options{
		Dir:         dir,
		SessionID:   req.SessionID,
		SessionName: sessionName,
		SelfName:    self,
		Messages:    parsed.Messages,
	})
	s.importMu.Unlock()
	if err != nil {
		return res, err
	}

	res.SessionID = merged.SessionID
	res.SessionName = merged.SessionName
	res.Parsed = merged.Parsed
	res.Added = merged.Added
	res.Skipped = merged.Skipped
	res.SessionTotal = merged.SessionTotal
	if !merged.FirstAt.IsZero() {
		first := merged.FirstAt
		res.FirstAt = &first
	}
	if !merged.LastAt.IsZero() {
		last := merged.LastAt
		res.LastAt = &last
	}

	// 解析失败的行不阻断导入，但必须让用户知道「有内容没进来」。
	res.BadLineCount = len(parsed.Skipped)
	if len(parsed.Skipped) > 20 {
		res.BadLines = parsed.Skipped[:20]
	} else {
		res.BadLines = parsed.Skipped
	}
	if res.BadLineCount > 0 {
		res.Warnings = append(res.Warnings, fmt.Sprintf(
			"有 %d 行无法识别（时间或制表符分隔不对），已跳过；可对照提示词重新导出这几条", res.BadLineCount))
	}
	if parsed.Meta.Platform != "" && parsed.Meta.Platform != req.Source {
		res.Warnings = append(res.Warnings, fmt.Sprintf(
			"文本头部标注的来源是 %s，但导入到了 %s，请确认没有选错", parsed.Meta.Platform, req.Source))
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
