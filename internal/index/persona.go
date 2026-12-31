package index

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"sort"
	"strings"
	"time"
	"unicode/utf8"
)

type PersonaScope struct {
	Source   string   `json:"source"`
	Account  string   `json:"account"`
	Start    string   `json:"start"`
	End      string   `json:"end"`
	Timezone string   `json:"timezone"`
	Excluded []string `json:"excluded"`
}
type PersonaNotes struct {
	Phrases   string `json:"phrases"`
	Words     string `json:"words"`
	Style     string `json:"style"`
	Interests string `json:"interests"`
	Events    string `json:"events"`
}
type PersonaSample struct {
	Key     string `json:"key"`
	Session string `json:"session"`
	At      string `json:"at"`
	Text    string `json:"text"`
}
type PersonaStats struct {
	Count       int    `json:"count"`
	Days        int    `json:"days"`
	First       string `json:"first"`
	Last        string `json:"last"`
	Limited     bool   `json:"limited"`
	Fingerprint string `json:"fingerprint"`
}
type PersonaPreview struct {
	Stats   PersonaStats    `json:"stats"`
	Notes   PersonaNotes    `json:"notes"`
	Samples []PersonaSample `json:"samples"`
}

func rankedTerms(counts map[string]int, threshold, limit int) string {
	var keys []string
	for k, v := range counts {
		if v >= threshold {
			keys = append(keys, k)
		}
	}
	sort.Slice(keys, func(i, j int) bool {
		a, b := keys[i], keys[j]
		if counts[a] == counts[b] {
			return a < b
		}
		return counts[a] > counts[b]
	})
	var labels []string
	for _, k := range keys[:min(limit, len(keys))] {
		labels = append(labels, fmt.Sprintf("%s ×%d", k, counts[k]))
	}
	return strings.Join(labels, "、")
}

// RelatedSamples 只在已核对的样本中按不同非停用词的交集排序，同分保留时间顺序。
func (p PersonaPreview) RelatedSamples(question string) []PersonaSample {
	terms := map[string]bool{}
	topicTokens(question, func(w string) {
		if !topicLexicon[w].Stop && utf8.RuneCountInString(w) >= 2 {
			terms[w] = true
		}
	})
	scores := map[string]int{}
	var hits []PersonaSample
	for _, sample := range p.Samples {
		seen := map[string]bool{}
		topicTokens(sample.Text, func(w string) {
			if terms[w] {
				seen[w] = true
			}
		})
		if len(seen) > 0 {
			scores[sample.Key] = len(seen)
			hits = append(hits, sample)
		}
	}
	sort.SliceStable(hits, func(i, j int) bool { return scores[hits[i].Key] > scores[hits[j].Key] })
	return hits[:min(2, len(hits))]
}

// PersonaPreview uses an explicit archive identity and a fixed candidate window.
// Exclusions never pull in unreviewed rows from outside that window.
func (x *Index) PersonaPreview(ctx context.Context, s PersonaScope, uid string) (PersonaPreview, error) {
	out := PersonaPreview{Samples: []PersonaSample{}}
	if s.Source == "" || s.Source == "mix" || s.Account == "" || s.Timezone == "" || len(s.Excluded) > 10000 {
		return out, fmt.Errorf("请选择独立平台、账号和时区")
	}
	if uid == "" {
		switch s.Source {
		case "wechat":
			uid = wechatSelfUID(s.Account)
			if uid == "wxid" {
				uid = s.Account
			}
		case "dingtalk":
			uid = leadingDigits(s.Account, 9, 10)
		}
	}
	if uid == "" {
		return out, fmt.Errorf("无法核实归档本人 ID")
	}
	o := InsightsOptions{Scope: "all", Source: s.Source, Account: s.Account, Timezone: s.Timezone}
	loc, err := o.location()
	if err != nil {
		return out, fmt.Errorf("时区无效")
	}
	start, e1 := time.ParseInLocation(time.DateOnly, s.Start, loc)
	end, e2 := time.ParseInLocation(time.DateOnly, s.End, loc)
	if e1 != nil || e2 != nil || start.UnixMilli() <= 0 || end.Before(start) || s.End > time.Now().In(loc).Format(time.DateOnly) {
		return out, fmt.Errorf("请选择有效的历史日期范围")
	}
	o.From = start.UnixMilli()
	o.To = end.AddDate(0, 0, 1).UnixMilli() - 1
	where, args, err := scopeWhere(o, false)
	if err != nil {
		return out, err
	}
	rows, err := x.db.QueryContext(ctx, `select m.id,m.session_id,m.sent_at,m.text from msg m where `+where+`
 and m.is_self=1 and m.sender_id=? and m.kind='text' and m.session_id<>'' and m.id<>''
 and coalesce(m.quote_sender,'')='' and coalesce(m.quote_text,'')=''
 and length(m.text) between 1 and 500
 order by m.sent_at desc,m.seq desc,m.id desc limit 301`, append(args, uid)...)
	if err != nil {
		return out, err
	}
	defer rows.Close()
	excluded := map[string]bool{}
	for _, key := range s.Excluded {
		excluded[key] = true
	}
	words, interests := map[string]int{}, map[string]int{}
	var lang LanguageCounts
	var events []string
	var candidates, chars int
	for rows.Next() {
		var id, session, body string
		var at int64
		if err := rows.Scan(&id, &session, &at, &body); err != nil {
			return out, err
		}
		candidates++
		if candidates > 300 {
			out.Stats.Limited = true
			break
		}
		sum := sha256.Sum256([]byte(id))
		key := hex.EncodeToString(sum[:])
		if excluded[key] {
			continue
		}
		body = strings.TrimSpace(body)
		seen := false
		topicTokens(body, func(w string) {
			seen = true
			rule := topicLexicon[w]
			if !rule.Stop && utf8.RuneCountInString(w) >= 2 {
				words[w]++
			}
			if rule.POS == "名词" {
				interests[w]++
			}
		})
		if !seen {
			continue
		}
		stamp := time.UnixMilli(at).In(loc).Format("2006-01-02 15:04:05")
		if out.Stats.First != stamp[:10] {
			out.Stats.Days++
		}
		out.Stats.First = stamp[:10]
		if out.Stats.Last == "" {
			out.Stats.Last = stamp[:10]
		}
		out.Samples = append(out.Samples, PersonaSample{key, session, stamp, body})
		chars += utf8.RuneCountInString(body)
		lang.addText(body)
		if len(events) < 5 && utf8.RuneCountInString(body) <= 80 {
			for _, marker := range []string{"今天", "昨天", "周末", "参加", "完成", "去了", "开始", "刚刚", "明天", "下周", "计划", "准备", "出差", "开会", "考试", "发布"} {
				if strings.Contains(body, marker) {
					events = append(events, stamp[:10]+" · "+body)
					break
				}
			}
		}
	}
	if err := rows.Err(); err != nil {
		return out, err
	}
	out.Stats.Count = len(out.Samples)
	hash := sha256.New()
	json.NewEncoder(hash).Encode(s)
	json.NewEncoder(hash).Encode(out.Samples)
	out.Stats.Fingerprint = hex.EncodeToString(hash.Sum(nil))
	if out.Stats.Count < 5 {
		return out, nil
	}
	lang.finish()
	var phrases []string
	for _, p := range lang.Phrases {
		phrases = append(phrases, fmt.Sprintf("%s ×%d", p.Phrase, p.Messages))
	}
	out.Notes.Phrases = strings.Join(phrases, "、")
	out.Notes.Words = rankedTerms(words, 2, 12)
	out.Notes.Interests = rankedTerms(interests, 1, 10)
	out.Notes.Events = strings.Join(events, "\n")
	out.Notes.Style = fmt.Sprintf("平均 %.1f 字符/条", float64(chars)/float64(out.Stats.Count))
	if p := rankedTerms(lang.Particles, 1, 5); p != "" {
		out.Notes.Style += "\n句尾语气词 · " + p
	}
	if p := rankedTerms(lang.Punctuation, 1, 5); p != "" {
		out.Notes.Style += "\n标点 · " + p
	}
	return out, nil
}
