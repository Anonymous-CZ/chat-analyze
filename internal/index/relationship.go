package index

import (
	"context"
	"database/sql"
	"errors"
	"time"

	"github.com/chenz/chat-analyze/internal/model"
)

const (
	conversationGap      = 30 * time.Minute
	silenceGap           = 24 * time.Hour
	conversationMessages = "m.kind not in ('system','recall','call','other','')"
)

type Interaction struct {
	Messages    int         `json:"messages"`
	Starts      int         `json:"starts"`
	Ends        int         `json:"ends"`
	Returns     int         `json:"returns"`
	Replies     int         `json:"replies"`
	ReplyMillis int64       `json:"replyMillis"`
	Followups   map[int]int `json:"followups"`
}

type InteractionMonth struct {
	Month string      `json:"month"`
	Self  Interaction `json:"self"`
	Peer  Interaction `json:"peer"`
}

func (m *InteractionMonth) side(self bool) *Interaction {
	if self {
		return &m.Self
	}
	return &m.Peer
}

type Relationship struct {
	Status string              `json:"status"`
	Months []*InteractionMonth `json:"months"`
}

// Relationship 只读取指定私聊的元数据，保留上一条有效消息即可完成分段。
// 事件归入发生时的本地月份，跨月段落的开头与结尾可能落在不同月份。
func (x *Index) Relationship(ctx context.Context, o InsightsOptions) (Relationship, error) {
	where, args, err := x.insightsWhere(o)
	if err != nil {
		return Relationship{}, err
	}
	if o.Scope != "session" {
		return Relationship{Status: "scope"}, nil
	}
	loc, _ := o.location()
	tx, err := x.db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return Relationship{}, err
	}
	defer tx.Rollback()
	// 默认会话列表即使只有一个来源也使用融合名。仅当名称唯一时恢复真实身份。
	if o.Source == "mix" {
		var count int
		err = tx.QueryRowContext(ctx, `select count(*),coalesce(min(source),''),coalesce(min(account),''),coalesce(min(session_id),'')
			from session where `+mixedSessionMatch, o.SessionID).Scan(&count, &o.Source, &o.Account, &o.SessionID)
		if err != nil {
			return Relationship{}, err
		}
		if count != 1 {
			return Relationship{Status: "scope"}, nil
		}
	}
	var typ model.SessionType
	err = tx.QueryRowContext(ctx, `select coalesce(type,'') from session where source=? and account=? and session_id=?`, o.Source, o.Account, o.SessionID).Scan(&typ)
	if errors.Is(err, sql.ErrNoRows) {
		return Relationship{Status: "empty"}, nil
	}
	if err != nil {
		return Relationship{}, err
	}
	if typ != model.SessionPrivate {
		return Relationship{Status: "scope"}, nil
	}

	rows, err := tx.QueryContext(ctx, `select m.sent_at,coalesce(m.sender_id,''),coalesce(m.is_self,0)
 from msg m where `+where+` and `+conversationMessages+`
 order by m.sent_at,m.seq,m.id`, args...)
	if err != nil {
		return Relationship{}, err
	}
	defer rows.Close()
	out := Relationship{Status: "empty"}
	var month *InteractionMonth
	var prev *Interaction
	var last int64
	var lastSelf bool
	var peer string
	for rows.Next() {
		var at int64
		var sender string
		var self bool
		if err := rows.Scan(&at, &sender, &self); err != nil {
			return Relationship{}, err
		}
		// 部分微信归档没有正确写入本人标记，但发送者 ID 与本机账号一致。
		self = self || (o.Source == "wechat" && sender == o.Account)
		if !self {
			if sender == "" || (peer != "" && sender != peer) {
				return Relationship{Status: "ambiguous"}, nil
			}
			peer = sender
		}
		key := time.UnixMilli(at).In(loc).Format("2006-01")
		if month == nil || month.Month != key {
			month = &InteractionMonth{Month: key}
			out.Months = append(out.Months, month)
		}
		current := month.side(self)
		current.Messages++
		gap := time.Duration(at-last) * time.Millisecond
		switch {
		case prev == nil:
			current.Starts++
		case gap > conversationGap:
			prev.Ends++
			current.Starts++
			if gap > silenceGap {
				current.Returns++
			}
		case self != lastSelf:
			current.Replies++
			current.ReplyMillis += at - last
		default:
			if current.Followups == nil {
				current.Followups = make(map[int]int)
			}
			for _, minutes := range []int{1, 5, 15} {
				if gap <= time.Duration(minutes)*time.Minute {
					current.Followups[minutes]++
				}
			}
		}
		prev, last, lastSelf = current, at, self
	}
	if err := rows.Err(); err != nil {
		return Relationship{}, err
	}
	if prev != nil {
		prev.Ends++
		out.Status = "ok"
	}
	return out, nil
}
