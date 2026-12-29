package index

import (
	"context"
	"fmt"
	"time"
)

type ChangeMonth struct {
	Messages int   `json:"messages"`
	Days     int   `json:"days"`
	Starts   int   `json:"starts"`
	Replies  int   `json:"replies"`
	Last     int64 `json:"last"`
}

type ChangeContact struct {
	ID     string                  `json:"id"`
	Name   string                  `json:"name"`
	Months map[string]*ChangeMonth `json:"months"`
}

type GroupActivity struct {
	Messages int `json:"messages"`
	Sent     int `json:"sent"`
	Quotes   int `json:"quotes"`
}

type ChangeAccount struct {
	Source   string                    `json:"source"`
	Account  string                    `json:"account"`
	First    string                    `json:"first"`
	Last     string                    `json:"last"`
	Contacts []*ChangeContact          `json:"contacts"`
	Groups   map[string]*GroupActivity `json:"groups"`
	Skipped  int                       `json:"skipped"`
}

// FootprintChanges keeps the full observed history for calendar comparisons.
// Only monthly aggregates leave the index. Quote labels cannot identify people.
func (x *Index) FootprintChanges(ctx context.Context, o InsightsOptions) ([]*ChangeAccount, error) {
	if o.Scope != "all" {
		return nil, fmt.Errorf("%w：足迹仅支持按平台和账号筛选", ErrInvalidInsights)
	}
	where, args, err := x.insightsWhere(o)
	if err != nil {
		return nil, err
	}
	loc, _ := o.location()
	rows, err := x.db.QueryContext(ctx, `select m.source,m.account,m.session_id,
 coalesce(nullif(s.remark,''),nullif(s.name,''),m.session_id),s.type,
 m.sent_at,coalesce(m.sender_id,''),m.is_self,
 (coalesce(m.quote_sender,'')<>'' or coalesce(m.quote_text,'')<>'')
 from msg m join session s using(source,account,session_id)
 where `+where+` and m.sent_at>0 and `+conversationMessages+`
 and m.session_id<>'' and m.account<>'' and (s.type='group' or
 (s.type='private' and s.member_count<=2 and m.session_id<>m.account))
 order by m.source,m.account,m.session_id,m.sent_at,m.seq,m.id`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	result := []*ChangeAccount{}
	var a *ChangeAccount
	var c *ChangeContact
	var peer, previousDay string
	var previous int64
	var wasSelf, ambiguous bool
	finish := func() {
		if c == nil {
			return
		}
		if ambiguous {
			a.Skipped++
		} else {
			a.Contacts = append(a.Contacts, c)
		}
		c = nil
	}
	for rows.Next() {
		var source, account, id, name, kind, sender string
		var at int64
		var self, quote bool
		if err := rows.Scan(&source, &account, &id, &name, &kind, &at, &sender, &self, &quote); err != nil {
			return nil, err
		}
		day := time.UnixMilli(at).In(loc).Format(time.DateOnly)
		month := day[:7]
		if a == nil || a.Source != source || a.Account != account {
			finish()
			a = &ChangeAccount{Source: source, Account: account, First: day, Last: day, Contacts: []*ChangeContact{}, Groups: map[string]*GroupActivity{}}
			result = append(result, a)
		}
		a.First = min(a.First, day)
		a.Last = max(a.Last, day)
		self = self || (source == "wechat" && sender == account)
		if kind == "group" {
			g := a.Groups[month]
			if g == nil {
				g = &GroupActivity{}
				a.Groups[month] = g
			}
			g.Messages++
			if self {
				g.Sent++
			}
			if quote {
				g.Quotes++
			}
			continue
		}
		if c == nil || c.ID != id {
			finish()
			c = &ChangeContact{ID: id, Name: name, Months: map[string]*ChangeMonth{}}
			peer, previousDay, previous, ambiguous = "", "", 0, false
		}
		if !self {
			if sender == "" || (peer != "" && sender != peer) {
				ambiguous = true
			}
			peer = sender
		} else if sender == id {
			ambiguous = true
		}
		bucket := c.Months[month]
		if bucket == nil {
			bucket = &ChangeMonth{}
			c.Months[month] = bucket
		}
		bucket.Messages++
		bucket.Last = at
		if previousDay != day {
			bucket.Days++
		}
		// Keep the preceding turn across midnight and month boundaries.
		if self {
			if previous == 0 || at-previous > conversationGap.Milliseconds() {
				bucket.Starts++
			} else if !wasSelf {
				bucket.Replies++
			}
		}
		previousDay, previous, wasSelf = day, at, self
	}
	finish()
	return result, rows.Err()
}
