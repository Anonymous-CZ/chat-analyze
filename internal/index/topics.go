package index

import (
	"context"
	"fmt"
	"sort"
	"time"
)

type TopicMember struct {
	MemberIdentity
	LanguageCounts
	Messages int `json:"messages"`
}

type TopicTerm struct {
	Word string `json:"word"`
	termRule
	Count int `json:"count"`
	// 仅记录可识别成员的词频，下标对应本次结果的 Members。
	ByMember map[int]int `json:"byMember"`
}

type Topics struct {
	Messages int           `json:"messages"`
	Members  []TopicMember `json:"members"`
	Terms    []*TopicTerm  `json:"terms"`
}

func (x *Index) Topics(ctx context.Context, o InsightsOptions) (Topics, error) {
	where, args, err := x.insightsWhere(o)
	if err != nil {
		return Topics{}, err
	}
	rows, err := x.db.QueryContext(ctx, `select `+memberColumns+`,m.text from msg m where `+where+` and m.kind='text' and m.text is not null`, args...)
	if err != nil {
		return Topics{}, err
	}
	defer rows.Close()
	out := Topics{Members: []TopicMember{}, Terms: []*TopicTerm{}}
	members := map[memberKey]int{}
	terms := map[string]*TopicTerm{}
	for rows.Next() {
		var k memberKey
		var name, body string
		var self bool
		if err := rows.Scan(&k.source, &k.account, &self, &k.sender, &name, &body); err != nil {
			return Topics{}, err
		}
		id, known := k.identify(self, name)
		index, exists := members[k]
		seen := false
		topicTokens(body, func(word string) {
			if !seen {
				seen = true
				out.Messages++
				if known {
					if !exists {
						index = len(out.Members)
						members[k] = index
						out.Members = append(out.Members, TopicMember{MemberIdentity: id})
					}
					m := &out.Members[index]
					m.Messages++
					m.addText(body)
					if id.Name != "" && (m.Name == "" || id.Name < m.Name) {
						m.Name = id.Name
					}
				}
			}
			term := terms[word]
			if term == nil {
				rule, ok := topicLexicon[word]
				if !ok {
					rule.POS = "未标注"
				}
				term = &TopicTerm{Word: word, termRule: rule, ByMember: map[int]int{}}
				terms[word] = term
				out.Terms = append(out.Terms, term)
			}
			term.Count++
			if known {
				term.ByMember[index]++
			}
		})
	}
	if err := rows.Err(); err != nil {
		return Topics{}, err
	}
	for i := range out.Members {
		out.Members[i].finish()
	}
	sort.Slice(out.Terms, func(i, j int) bool {
		a, b := out.Terms[i], out.Terms[j]
		if a.Count != b.Count {
			return a.Count > b.Count
		}
		return a.Word < b.Word
	})
	return out, nil
}

type TopicHit struct {
	Source    string    `json:"source"`
	Account   string    `json:"account"`
	SessionID string    `json:"sessionId"`
	Session   string    `json:"session"`
	ID        string    `json:"id"`
	Sender    string    `json:"sender"`
	Text      string    `json:"text"`
	SentAt    time.Time `json:"sentAt"`
}

// FTS 先缩小候选集，随后按同一分词规则核验，避免将“文档”中的“文”误算为独立词。
func (x *Index) TopicHits(ctx context.Context, o InsightsOptions, word string, member *MemberIdentity) ([]TopicHit, error) {
	where, args, err := x.insightsWhere(o)
	if err != nil {
		return nil, err
	}
	if len(word) > 160 || FTSQuery(word) == "" {
		return nil, fmt.Errorf("%w：词项无效", ErrInvalidInsights)
	}
	if member != nil {
		where += " and m.source=? and m.account=?"
		args = append(args, member.Source, member.Account)
	}
	rows, err := x.db.QueryContext(ctx, `select `+memberColumns+`,m.session_id,m.id,m.sent_at,m.text,coalesce(nullif(s.remark,''),nullif(s.name,''),m.session_id)
 from msg_fts cross join msg m on m.docid=msg_fts.rowid
 left join session s using(source,account,session_id)
 where `+where+` and m.kind='text' and m.text is not null and msg_fts match ?
 order by m.sent_at desc,m.docid desc`, append(args, "text : "+FTSQuery(word))...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	hits := []TopicHit{}
	for rows.Next() {
		var k memberKey
		var self bool
		var name string
		var at int64
		var h TopicHit
		if err := rows.Scan(&k.source, &k.account, &self, &k.sender, &name, &h.SessionID, &h.ID, &at, &h.Text, &h.Session); err != nil {
			return nil, err
		}
		id, known := k.identify(self, name)
		if member != nil && (!known || member.Self != id.Self || member.Sender != id.Sender) {
			continue
		}
		match := false
		topicTokens(h.Text, func(w string) {
			if w == word {
				match = true
			}
		})
		if !match {
			continue
		}
		h.Source, h.Account, h.SentAt = k.source, k.account, time.UnixMilli(at)
		h.Sender = id.Name
		if h.Sender == "" {
			h.Sender = id.Sender
		}
		if h.Sender == "" {
			h.Sender = "未知成员"
		}
		hits = append(hits, h)
		if len(hits) == 50 {
			break
		}
	}
	return hits, rows.Err()
}
