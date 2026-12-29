package index

import (
	"context"
	"database/sql"
	"strings"
	"time"

	"github.com/chenz/chat-analyze/internal/model"
)

type JourneyMonth struct {
	Month    string `json:"month"`
	Messages int    `json:"messages"`
	Days     int    `json:"days"`
}

type JourneyMessage struct {
	At      int64  `json:"at"`
	Source  string `json:"source"`
	Session string `json:"session"`
	Sender  string `json:"sender"`
	Preview string `json:"preview"`
}

type JourneyInterval struct {
	Start    int64          `json:"start"`
	End      int64          `json:"end"`
	Messages int            `json:"messages,omitempty"`
	Last     JourneyMessage `json:"last"`
}

type Journey struct {
	Messages int              `json:"messages"`
	Months   []JourneyMonth   `json:"months"`
	First    JourneyMessage   `json:"first"`
	Last     JourneyMessage   `json:"last"`
	Longest  JourneyInterval  `json:"longest"`
	Silence  *JourneyInterval `json:"silence"`
}

// Journey 按时间流式汇总，融合及全局视图各自保留原会话的段落边界。
// 只在确定节点后读取少量消息摘要，不为每条消息加载正文。
func (x *Index) Journey(ctx context.Context, o InsightsOptions) (Journey, error) {
	where, args, err := x.insightsWhere(o)
	if err != nil {
		return Journey{}, err
	}
	loc, _ := o.location()
	tx, err := x.db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return Journey{}, err
	}
	defer tx.Rollback()
	rows, err := tx.QueryContext(ctx, `select m.docid,m.sent_at,m.source,m.account,m.session_id from msg m where `+where+` and m.sent_at>0 and `+conversationMessages+`
 order by m.sent_at,m.seq,m.source,m.account,m.session_id,m.id`, args...)
	if err != nil {
		return Journey{}, err
	}
	defer rows.Close()
	type sessionKey struct{ source, account, id string }
	segments := make(map[sessionKey]*JourneyInterval)
	out := Journey{Months: []JourneyMonth{}}
	var firstID, lastID, longID, resumeID int64
	var previousDay string
	for rows.Next() {
		var id, at int64
		var key sessionKey
		if err := rows.Scan(&id, &at, &key.source, &key.account, &key.id); err != nil {
			return Journey{}, err
		}
		if out.Messages == 0 {
			firstID = id
		}
		lastID = id
		out.Messages++
		day := time.UnixMilli(at).In(loc).Format(time.DateOnly)
		if day != previousDay {
			if len(out.Months) == 0 || out.Months[len(out.Months)-1].Month != day[:7] {
				out.Months = append(out.Months, JourneyMonth{Month: day[:7]})
			}
			out.Months[len(out.Months)-1].Days++
			previousDay = day
		}
		out.Months[len(out.Months)-1].Messages++
		seg := segments[key]
		if seg == nil {
			seg = &JourneyInterval{Start: at}
			segments[key] = seg
		} else if gap := at - seg.End; gap > conversationGap.Milliseconds() {
			if gap > silenceGap.Milliseconds() && (out.Silence == nil || gap > out.Silence.End-out.Silence.Start) {
				out.Silence = &JourneyInterval{Start: seg.End, End: at}
				resumeID = id
			}
			seg.Start, seg.Messages = at, 0
		}
		seg.End = at
		seg.Messages++
		if out.Messages == 1 || at-seg.Start > out.Longest.End-out.Longest.Start ||
			(at-seg.Start == out.Longest.End-out.Longest.Start && seg.Messages > out.Longest.Messages) {
			out.Longest = *seg
			longID = id
		}
	}
	if err := rows.Err(); err != nil {
		return Journey{}, err
	}
	if out.Messages == 0 {
		return out, nil
	}
	for dst, id := range map[*JourneyMessage]int64{&out.First: firstID, &out.Last: lastID, &out.Longest.Last: longID} {
		if err := dst.load(ctx, tx, id); err != nil {
			return Journey{}, err
		}
	}
	if out.Silence != nil {
		if err := out.Silence.Last.load(ctx, tx, resumeID); err != nil {
			return Journey{}, err
		}
	}
	return out, nil
}

func (msg *JourneyMessage) load(ctx context.Context, tx *sql.Tx, id int64) error {
	var kind model.Kind
	err := tx.QueryRowContext(ctx, `select m.sent_at,m.source,coalesce(nullif(s.remark,''),nullif(s.name,''),m.session_id),
 case when m.is_self or (m.source='wechat' and m.sender_id=m.account) then '我'
 when s.type='group' and (m.sender_id=m.session_id or m.sender_name=s.name or m.sender_name=s.remark)
 then coalesce(nullif(nullif(m.sender_id,m.session_id),''),'未知群成员')
 else coalesce(nullif(m.sender_name,''),nullif(m.sender_id,''),'未知发送者') end,
 m.kind,substr(coalesce(m.text,''),1,121)
 from msg m left join session s using(source,account,session_id) where m.docid=?`, id).
		Scan(&msg.At, &msg.Source, &msg.Session, &msg.Sender, &kind, &msg.Preview)
	if err != nil {
		return err
	}
	if text := []rune(msg.Preview); len(text) > 120 {
		msg.Preview = string(text[:120]) + "…"
	}
	if strings.TrimSpace(msg.Preview) == "" {
		msg.Preview = "[" + kind.Label() + "]"
	}
	return nil
}
