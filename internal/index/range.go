package index

import (
	"strings"

	"github.com/chenz/chat-analyze/internal/model"
)

// RangeMessages 返回一个会话在 [from, to] 内的消息，按时间升序。
//
// 与 Messages 的差别：这里不做游标分页，而是按时间窗取全量（受 limit 保护），
// 专供 AI 上下文构建使用——上下文必须按时间正序摊平，否则模型读不懂对话顺序。
func (x *Index) RangeMessages(f Filter, sessionID string, from, to int64, limit int) ([]model.Message, error) {
	if limit <= 0 || limit > 200000 {
		limit = 200000
	}

	var conds []string
	var args []any
	if f.Source == "" || f.Source == "mix" {
		// 融合视图传进来的是展示名（备注优先），要反查真实会话键；
		// 只按 session_id 匹配会让「有备注的微信会话」查到 0 条。
		keys, err := x.sessionKeysByTitle(sessionID)
		if err != nil {
			return nil, err
		}
		if len(keys) == 0 {
			return nil, nil
		}
		or := make([]string, 0, len(keys))
		for _, k := range keys {
			or = append(or, `(source=? and account=? and session_id=?)`)
			args = append(args, k.source, k.account, k.sessionID)
		}
		conds = append(conds, "("+strings.Join(or, " or ")+")")
	} else {
		conds = append(conds, `source = ?`, `session_id = ?`)
		args = append(args, f.Source, sessionID)
	}
	if f.Account != "" {
		conds = append(conds, `account = ?`)
		args = append(args, f.Account)
	}
	if from > 0 {
		conds = append(conds, `sent_at >= ?`)
		args = append(args, from)
	}
	if to > 0 {
		conds = append(conds, `sent_at <= ?`)
		args = append(args, to)
	}
	args = append(args, limit)

	query := `select source, account, id, session_id, seq, sent_at, ifnull(sender_id,''),
	                 ifnull(sender_name,''), is_self, kind, ifnull(text,''), ifnull(voice_text,''),
	                 ifnull(quote_sender,''), ifnull(quote_text,''), ifnull(attachments,''), ifnull(extra,'')
	          from msg where ` + strings.Join(conds, " and ") + ` order by sent_at asc limit ?;`
	return x.scanMessages(query, args...)
}

// SessionTitle 返回会话展示名。
func (x *Index) SessionTitle(f Filter, sessionID string) string {
	// 融合视图的 ID 本身就是展示名（s.Title()），直接返回。
	if f.Source == "" || f.Source == "mix" {
		return sessionID
	}
	conds := []string{`session_id = ?`}
	args := []any{sessionID}
	conds = append(conds, `source = ?`)
	args = append(args, f.Source)
	if f.Account != "" {
		conds = append(conds, `account = ?`)
		args = append(args, f.Account)
	}
	var name, remark string
	query := `select ifnull(name,''), ifnull(remark,'') from session where ` + strings.Join(conds, " and ") + ` limit 1;`
	if err := x.db.QueryRow(query, args...).Scan(&name, &remark); err != nil {
		return sessionID
	}
	// 与 Session.Title() 保持一致：备注优先。
	if remark != "" {
		return remark
	}
	if name != "" {
		return name
	}
	return sessionID
}
