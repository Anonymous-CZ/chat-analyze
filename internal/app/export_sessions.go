package app

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"time"

	"github.com/chenz/chat-analyze/internal/archive"
	"github.com/chenz/chat-analyze/internal/model"
	"github.com/chenz/chat-analyze/internal/source"
)

// ExportSession 是「按会话导出」面板里的一行。
type ExportSession struct {
	ID          string    `json:"id"`
	Name        string    `json:"name"`
	Remark      string    `json:"remark,omitempty"`
	Type        string    `json:"type,omitempty"`
	Messages    int       `json:"messages"`
	LastAt      time.Time `json:"lastAt,omitempty"`
	MemberCount int       `json:"memberCount,omitempty"`
}

// ExportSessionList 是一个账号的会话清单。
type ExportSessionList struct {
	Account string `json:"account"`
	// NeedsExport 表示该账号还没有可用归档，必须先完整导出一次。
	NeedsExport bool            `json:"needsExport"`
	Sessions    []ExportSession `json:"sessions"`
}

// ExportSessions 从归档里读出一个账号的会话清单（不走索引，避免索引过期）。
//
// 消息数不在 sessions.jsonl 里（归档只存会话摘要），所以顺带流式扫一遍
// messages.jsonl 统计条数与最近时间；几十万条消息约一两秒，只在打开
// 「按会话导出」面板时发生一次。
func (s *Service) ExportSessions(ctx context.Context, key string) (ExportSessionList, error) {
	srcID, account, ok := splitKey(key)
	if !ok {
		return ExportSessionList{}, errors.New("账号标识不合法")
	}
	if _, found := source.Get(srcID); !found {
		return ExportSessionList{}, fmt.Errorf("未知来源：%s", srcID)
	}

	out := ExportSessionList{Account: key}
	dir := filepath.Join(s.cfg.DataRoot, srcID, account)
	if _, statErr := os.Stat(filepath.Join(dir, "manifest.json")); statErr != nil {
		// 没有归档是「还没导出过」的引导态，前端会提示先完整导出一次。
		out.NeedsExport = true
		return out, nil //nolint:nilerr // 可预期的空结果，不应作为 500 返回
	}
	rd, err := archive.Open(dir)
	if err != nil {
		// 归档存在但读不出来（版本不匹配等）：如实报错，别让用户以为没导出过。
		return out, err
	}

	sessions, err := rd.Sessions()
	if err != nil {
		return out, err
	}

	counts := make(map[string]int, len(sessions))
	lastAt := make(map[string]time.Time, len(sessions))
	scanned := 0
	if err := rd.IterateMessages(func(m model.Message) error {
		scanned++
		if scanned%2000 == 0 {
			select {
			case <-ctx.Done():
				return ctx.Err()
			default:
			}
		}
		counts[m.SessionID]++
		if m.SentAt.After(lastAt[m.SessionID]) {
			lastAt[m.SessionID] = m.SentAt
		}
		return nil
	}); err != nil {
		return out, err
	}

	out.Sessions = make([]ExportSession, 0, len(sessions))
	for _, ses := range sessions {
		item := ExportSession{
			ID:          ses.ID,
			Name:        ses.Name,
			Remark:      ses.Remark,
			Type:        string(ses.Type),
			Messages:    counts[ses.ID],
			LastAt:      ses.LastAt,
			MemberCount: ses.MemberCount,
		}
		if item.Messages == 0 {
			item.Messages = ses.Messages
		}
		if t := lastAt[ses.ID]; t.After(item.LastAt) {
			item.LastAt = t
		}
		if item.Name == "" {
			item.Name = ses.Title()
		}
		out.Sessions = append(out.Sessions, item)
	}
	// 最近活跃的排前面：勾选会话时几乎总是先找刚聊过的。
	sort.SliceStable(out.Sessions, func(i, j int) bool {
		if out.Sessions[i].LastAt.Equal(out.Sessions[j].LastAt) {
			return out.Sessions[i].Messages > out.Sessions[j].Messages
		}
		return out.Sessions[i].LastAt.After(out.Sessions[j].LastAt)
	})
	return out, nil
}
