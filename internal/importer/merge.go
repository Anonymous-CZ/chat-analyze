package importer

import (
	"crypto/md5"
	"encoding/hex"
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/chenz/chat-analyze/internal/archive"
	"github.com/chenz/chat-analyze/internal/model"
)

// Options 描述一次合并：把 Sections 补进归档。
type Options struct {
	// Dir 是归档目录：<数据根>/<source>/<account>。
	Dir string
	// SessionID 是单会话模式下的目标；为空表示按段里的 #session 名称匹配。
	SessionID string
	// SessionName 是单会话模式下按名字匹配的兜底。
	SessionName string
	// SelfName 是「我」在该会话里显示的昵称；为空时从已有消息里推断。
	SelfName string
	// Sections 是解析出来的一段或多段会话消息。
	Sections []Section
	// CreateMissing 为 true 时，归档里找不到的同名会话会自动新建。
	// 手机端全量导出会包含 PC 端从未同步过的会话，这正是补全的价值所在。
	CreateMissing bool
}

// SessionResult 是单个会话的导入结果。
type SessionResult struct {
	SessionID   string    `json:"sessionId"`
	SessionName string    `json:"sessionName"`
	Added       int       `json:"added"`
	Skipped     int       `json:"skipped"`
	Total       int       `json:"total"`
	Created     bool      `json:"created"`
	FirstAt     time.Time `json:"firstAt,omitempty"`
	LastAt      time.Time `json:"lastAt,omitempty"`
}

// Result 是一次合并的统计。
type Result struct {
	Sessions []SessionResult `json:"sessions"`
	Parsed   int             `json:"parsed"`
	Added    int             `json:"added"`
	Skipped  int             `json:"skipped"`
	Created  int             `json:"created"`
	// Unmatched 是「归档里找不到、且不允许新建」的会话名。
	Unmatched []string `json:"unmatched,omitempty"`
}

// Merge 把补充消息写入 <Dir>/imports/。
//
// 去重口径：同一会话内「发送时间（秒）+ 发送人 + 正文」完全相同的消息视为同一条。
// 这样 PC 端已经导出的部分不会重复出现，重复导入同一份文本也保持幂等。
func Merge(opt Options) (Result, error) {
	var res Result

	rd, err := archive.Open(opt.Dir)
	if err != nil {
		return res, err
	}
	manifest := rd.Manifest()

	sessions, err := rd.Sessions()
	if err != nil {
		return res, err
	}

	byID := make(map[string]model.Session, len(sessions))
	byName := make(map[string]model.Session, len(sessions)*2)
	for _, s := range sessions {
		byID[s.ID] = s
		if k := normalizeName(s.Title()); k != "" {
			byName[k] = s
		}
		if k := normalizeName(s.Name); k != "" {
			if _, exists := byName[k]; !exists {
				byName[k] = s
			}
		}
	}

	// 一次遍历收集：每会话的去重键、已有 ID、消息数、本人昵称候选。
	fps := map[string]map[string]struct{}{}
	ids := map[string]map[string]struct{}{}
	counts := map[string]int{}
	selfCount := map[string]int{}
	allSelfCount := map[string]int{}

	err = rd.IterateMessages(func(m model.Message) error {
		if m.IsSelf && m.SenderName != "" {
			allSelfCount[m.SenderName]++
		}
		counts[m.SessionID]++
		if fps[m.SessionID] == nil {
			fps[m.SessionID] = map[string]struct{}{}
		}
		fps[m.SessionID][fingerprintOf(m)] = struct{}{}
		if ids[m.SessionID] == nil {
			ids[m.SessionID] = map[string]struct{}{}
		}
		ids[m.SessionID][m.ID] = struct{}{}
		if m.IsSelf && m.SenderName != "" {
			selfCount[m.SenderName]++
		}
		return nil
	})
	if err != nil {
		return res, err
	}

	self := strings.TrimSpace(opt.SelfName)
	if self == "" {
		self = mostFrequent(selfCount)
	}
	if self == "" {
		self = mostFrequent(allSelfCount)
	}
	if self == "" {
		return res, fmt.Errorf("无法判断哪一方是你：请在页面上填写你的昵称（与聊天里显示的昵称一致）后再导入")
	}

	createdSet := map[string]*model.Session{}
	lastSeq := map[string]int64{}
	incoming := make([]model.Message, 0, 512)

	for _, sec := range opt.Sections {
		name := strings.TrimSpace(sec.Meta.Session)
		if name == "" {
			name = strings.TrimSpace(opt.SessionName)
		}

		target, found := resolveSession(byID, byName, opt.SessionID, name)
		if !found {
			if !opt.CreateMissing {
				if name == "" {
					name = "未命名会话"
				}
				res.Unmatched = append(res.Unmatched, name)
				res.Parsed += len(sec.Messages)
				res.Skipped += len(sec.Messages)
				res.Sessions = append(res.Sessions, SessionResult{
					SessionName: name, Skipped: len(sec.Messages),
				})
				continue
			}
			if name == "" {
				name = "未命名会话"
			}
			s := model.Session{
				ID:      importSessionID(manifest, name),
				Source:  manifest.Source,
				Account: manifest.Account,
				Name:    name,
				Type:    model.SessionPrivate,
				LastAt:  sec.LastAt,
			}
			createdSet[s.ID] = &s
			byID[s.ID] = s
			byName[normalizeName(name)] = s
			fps[s.ID] = map[string]struct{}{}
			ids[s.ID] = map[string]struct{}{}
			target = s
		}

		// 目标会话可能存在但一条消息都没有（PC 端从没同步过、只有会话壳）。
		// 这种情况下 fps/ids 里没有它的 key，后面写入会命中 nil map 直接 panic。
		if fps[target.ID] == nil {
			fps[target.ID] = map[string]struct{}{}
		}
		if ids[target.ID] == nil {
			ids[target.ID] = map[string]struct{}{}
		}

		sr := SessionResult{
			SessionID:   target.ID,
			SessionName: target.Title(),
			Created:     !found,
		}
		for _, m := range sec.Messages {
			res.Parsed++
			if m.SentAt.IsZero() {
				sr.Skipped++
				continue
			}
			m.Source = manifest.Source
			m.Account = manifest.Account
			m.SessionID = target.ID
			m.SenderName = strings.TrimSpace(m.SenderName)
			if isSelfAlias(m.SenderName) {
				m.SenderName = self
			}
			m.IsSelf = m.SenderName == self && m.Kind != model.KindSystem
			if m.Kind.IsZero() {
				m.Kind = model.KindOther
			}

			fp := fingerprintOf(m)
			if _, dup := fps[target.ID][fp]; dup {
				sr.Skipped++
				continue
			}
			fps[target.ID][fp] = struct{}{}

			m.ID = importID(manifest, m)
			if _, dup := ids[target.ID][m.ID]; dup {
				sr.Skipped++
				continue
			}
			ids[target.ID][m.ID] = struct{}{}

			if m.Extra == nil {
				m.Extra = map[string]string{}
			}
			// import: 前缀表示「非来源数据」，与 wechat:/dingtalk: 命名空间并列。
			m.Extra["import:origin"] = "text"

			seq := m.SentAt.UnixMilli()
			if seq <= lastSeq[target.ID] {
				seq = lastSeq[target.ID] + 1
			}
			m.Seq = seq
			lastSeq[target.ID] = seq

			incoming = append(incoming, m)
			sr.Added++
			if sr.FirstAt.IsZero() || m.SentAt.Before(sr.FirstAt) {
				sr.FirstAt = m.SentAt
			}
			if m.SentAt.After(sr.LastAt) {
				sr.LastAt = m.SentAt
			}
		}

		sr.Total = counts[target.ID] + sr.Added
		res.Added += sr.Added
		res.Skipped += sr.Skipped
		res.Sessions = append(res.Sessions, sr)

		if s, ok := createdSet[target.ID]; ok {
			s.Messages = sr.Total
			if s.LastAt.IsZero() || sr.LastAt.After(s.LastAt) {
				s.LastAt = sr.LastAt
			}
			s.LastText, s.LastKind = sectionSummary(sec.Messages)
		}
	}

	if len(incoming) == 0 {
		return res, nil
	}

	sort.SliceStable(incoming, func(i, j int) bool { return incoming[i].SentAt.Before(incoming[j].SentAt) })

	if len(createdSet) > 0 {
		created := make([]model.Session, 0, len(createdSet))
		for _, s := range createdSet {
			created = append(created, *s)
		}
		sort.Slice(created, func(i, j int) bool { return created[i].Name < created[j].Name })
		if err := archive.AppendImportedSessions(opt.Dir, created); err != nil {
			return res, err
		}
		res.Created = len(created)
	}

	if err := archive.AppendImports(opt.Dir, incoming); err != nil {
		return res, err
	}
	if err := archive.BumpImportRevision(opt.Dir); err != nil {
		return res, err
	}
	return res, nil
}

func resolveSession(byID, byName map[string]model.Session, sessionID, name string) (model.Session, bool) {
	if k := normalizeName(name); k != "" {
		if s, ok := byName[k]; ok {
			return s, true
		}
	}
	if sessionID != "" {
		if s, ok := byID[sessionID]; ok {
			return s, true
		}
	}
	return model.Session{}, false
}

func normalizeName(s string) string {
	return strings.ToLower(strings.TrimSpace(s))
}

// fingerprintOf 是跨来源的去重键。
//
// 只用秒级时间：提示词允许不写秒，同一秒内完全相同的内容本来就无法区分。
func fingerprintOf(m model.Message) string {
	return fmt.Sprintf("%d|%s|%s", m.SentAt.Unix(), strings.TrimSpace(m.SenderName), strings.TrimSpace(m.Text))
}

// importID 生成稳定 ID：同一份文本重复导入会得到同样的 ID。
func importID(manifest archive.Manifest, m model.Message) string {
	sum := md5.Sum([]byte(strings.Join([]string{
		manifest.Source, manifest.Account, m.SessionID,
		fmt.Sprint(m.SentAt.Unix()), m.SenderName, m.Text,
	}, "\x00")))
	return "imp-" + hex.EncodeToString(sum[:8])
}

// importSessionID 为「PC 端没有的会话」生成稳定 ID。
func importSessionID(manifest archive.Manifest, name string) string {
	sum := md5.Sum([]byte(manifest.Source + "\x00" + manifest.Account + "\x00" + normalizeName(name)))
	return "imp-sess-" + hex.EncodeToString(sum[:8])
}

func isSelfAlias(s string) bool {
	switch strings.TrimSpace(s) {
	case "我", "自己", "本人", "me":
		return true
	}
	return false
}

// sectionSummary 取这一段最后一条「有正文」的消息作为会话摘要。
func sectionSummary(msgs []model.Message) (string, model.Kind) {
	var lastText, lastAny *model.Message
	for i := range msgs {
		m := &msgs[i]
		if lastAny == nil || m.SentAt.After(lastAny.SentAt) {
			lastAny = m
		}
		if strings.TrimSpace(m.Text) != "" && (lastText == nil || m.SentAt.After(lastText.SentAt)) {
			lastText = m
		}
	}
	if lastText != nil {
		return lastText.Text, lastText.Kind
	}
	if lastAny != nil {
		return lastAny.Kind.Label(), lastAny.Kind
	}
	return "", ""
}

func mostFrequent(counts map[string]int) string {
	best := ""
	max := 0
	for name, n := range counts {
		if n > max || (n == max && name < best) {
			best, max = name, n
		}
	}
	return best
}
