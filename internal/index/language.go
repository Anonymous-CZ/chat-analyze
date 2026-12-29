package index

import (
	"sort"
	"strings"
	"unicode"
	"unicode/utf8"
)

type PhraseCount struct {
	Phrase   string `json:"phrase"`
	Messages int    `json:"messages"`
}

// LanguageCounts 只随话题统计返回汇总结果。未重复的短句不进入响应。
type LanguageCounts struct {
	Particles    map[string]int `json:"particles"`
	Punctuation  map[string]int `json:"punctuation"`
	Phrases      []PhraseCount  `json:"phrases"`
	phraseCounts map[string]int
}

func punctuationGroup(r rune) string {
	switch r {
	case '，', ',', '、':
		return "逗号与顿号"
	case '。', '.':
		return "句号"
	case '？', '?':
		return "问号"
	case '！', '!':
		return "感叹号"
	case '…':
		return "省略号"
	case '～', '~':
		return "波浪号"
	}
	if unicode.IsPunct(r) {
		return "其他标点"
	}
	return ""
}

func (c *LanguageCounts) addText(text string) {
	if c.Particles == nil {
		c.Particles = map[string]int{}
		c.Punctuation = map[string]int{}
		c.phraseCounts = map[string]int{}
	}
	// 每条消息中相同的完整短句只计一次。按标点和换行切分，不跨片段拼接。
	seen := map[string]bool{}
	split := func(s string) {
		s = strings.TrimSpace(s)
		if s == "" {
			return
		}
		last, _ := utf8.DecodeLastRuneInString(s)
		if strings.ContainsRune("吗呢吧啊呀啦嘛哦哇哟诶呗哎噢喽哩耶", last) {
			c.Particles[string(last)]++
		}
		n := utf8.RuneCountInString(s)
		if n < 2 || n > 12 || strings.IndexFunc(s, unicode.IsLetter) < 0 || seen[s] {
			return
		}
		seen[s] = true
		// 不让一个短切片持有整条长消息。
		c.phraseCounts[strings.Clone(s)]++
	}
	start := 0
	for i, r := range text {
		group := punctuationGroup(r)
		if group != "" {
			c.Punctuation[group]++
		}
		if group != "" || r == '\n' || r == '\r' {
			split(text[start:i])
			start = i + utf8.RuneLen(r)
		}
	}
	split(text[start:])
}

func (c *LanguageCounts) finish() {
	c.Phrases = []PhraseCount{}
	for phrase, n := range c.phraseCounts {
		if n >= 2 {
			c.Phrases = append(c.Phrases, PhraseCount{phrase, n})
		}
	}
	c.phraseCounts = nil
	sort.Slice(c.Phrases, func(i, j int) bool {
		a, b := c.Phrases[i], c.Phrases[j]
		if a.Messages != b.Messages {
			return a.Messages > b.Messages
		}
		return a.Phrase < b.Phrase
	})
	if len(c.Phrases) > 10 {
		c.Phrases = c.Phrases[:10]
	}
}
