package index

import (
	"context"
	"sort"
	"strings"
	"unicode/utf8"

	"github.com/chenz/chat-analyze/internal/model"
)

// TypeCounts 只传递频数，客户端可调整阈值和分箱，无需读取正文或再次扫描索引。
type TypeCounts struct {
	Messages int                `json:"messages"`
	Kinds    map[model.Kind]int `json:"kinds"`
	Text     map[int]int        `json:"text"`
	Voice    map[int]int        `json:"voice"`
}

func (c *TypeCounts) add(kind model.Kind, length int) {
	if c.Messages == 0 {
		c.Kinds = make(map[model.Kind]int)
	}
	c.Messages++
	c.Kinds[kind]++
	if length == 0 {
		return
	}
	hist := &c.Text
	if kind == model.KindVoice {
		hist = &c.Voice
	}
	if *hist == nil {
		*hist = make(map[int]int)
	}
	(*hist)[length]++
}

type MemberIdentity struct {
	Source  string `json:"source"`
	Account string `json:"account"`
	Sender  string `json:"sender"`
	Self    bool   `json:"self"`
	Name    string `json:"name"`
}

type TypeMember struct {
	MemberIdentity
	TypeCounts
}

// 私聊中 sender_id 可以是 session_id。仅在群聊中排除以群 ID 代替成员的记录。
const memberColumns = `m.source,m.account,coalesce(m.is_self,0),
 case when m.sender_id=m.session_id and exists (
 select 1 from session s where s.source=m.source and s.account=m.account and s.session_id=m.session_id and s.type='group'
 ) then '' else coalesce(m.sender_id,'') end,coalesce(m.sender_name,'')`

type memberKey struct{ source, account, sender string }

func (k *memberKey) identify(self bool, name string) (MemberIdentity, bool) {
	self = self || (k.source == "wechat" && k.sender == k.account && k.account != "")
	if self {
		k.sender, name = "", "我"
	} else if strings.TrimSpace(k.sender) == "" {
		return MemberIdentity{}, false
	}
	return MemberIdentity{Source: k.source, Account: k.account, Sender: k.sender, Self: self, Name: name}, true
}

type TypeStats struct {
	All     TypeCounts    `json:"all"`
	Members []*TypeMember `json:"members"`
}

func (x *Index) TypeStats(ctx context.Context, o InsightsOptions) (TypeStats, error) {
	where, args, err := x.insightsWhere(o)
	if err != nil {
		return TypeStats{}, err
	}
	rows, err := x.db.QueryContext(ctx, `select `+memberColumns+`,m.kind,
 case m.kind when 'text' then coalesce(m.text,'') when 'voice' then coalesce(m.voice_text,'') else '' end
 from msg m where `+where, args...)
	if err != nil {
		return TypeStats{}, err
	}
	defer rows.Close()
	placeholders := map[string]bool{"": true}
	for _, spec := range model.AllKinds() {
		placeholders[spec.Placeholder] = true
	}
	members := make(map[memberKey]*TypeMember)
	out := TypeStats{Members: []*TypeMember{}}
	for rows.Next() {
		var key memberKey
		var name, body string
		var self bool
		var kind model.Kind
		if err := rows.Scan(&key.source, &key.account, &self, &key.sender, &name, &kind, &body); err != nil {
			return TypeStats{}, err
		}
		body = strings.TrimSpace(body)
		length := 0
		if !placeholders[body] {
			length = utf8.RuneCountInString(body)
		}
		out.All.add(kind, length)
		id, ok := key.identify(self, name)
		if !ok {
			// 不用昵称推断身份，无法归属的记录只进入全部成员。
			continue
		}
		member := members[key]
		if member == nil {
			member = &TypeMember{MemberIdentity: id}
			members[key] = member
			out.Members = append(out.Members, member)
		}
		if id.Name != "" && (member.Name == "" || id.Name < member.Name) {
			member.Name = id.Name
		}
		member.add(kind, length)
	}
	if err := rows.Err(); err != nil {
		return TypeStats{}, err
	}
	sort.Slice(out.Members, func(i, j int) bool {
		a, b := out.Members[i], out.Members[j]
		if a.Self != b.Self {
			return a.Self
		}
		if a.Messages != b.Messages {
			return a.Messages > b.Messages
		}
		if a.Source != b.Source {
			return a.Source < b.Source
		}
		if a.Account != b.Account {
			return a.Account < b.Account
		}
		return a.Sender < b.Sender
	})
	return out, nil
}
