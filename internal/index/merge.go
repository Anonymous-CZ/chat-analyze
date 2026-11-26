package index

import (
	"sort"

	"github.com/chenz/chat-analyze/internal/model"
)

// MergeSessions 把多个来源的同名会话合并成一条「融合会话」。
//
// 与源项目 `index.NewMerged` 的差别：这里不创建第二套索引，也不持有多个 Indexer，
// 只是对已查出的会话列表做一次内存聚合，消息查询时再按名字反查 session 键。
// 好处是融合视图不引入任何新的存储结构，关掉融合也不会有残留数据。
func MergeSessions(list []model.Session) []model.Session {
	if len(list) == 0 {
		return nil
	}

	type bucket struct {
		merged model.Session
		srcs   map[string]bool
	}
	buckets := map[string]*bucket{}
	order := make([]string, 0, len(list))

	for _, s := range list {
		key := s.Title()
		if key == "" {
			key = s.ID
		}
		b, ok := buckets[key]
		if !ok {
			merged := s
			// 融合会话的 ID 用名字，前端跳转时按 (source=mix, id=名字) 请求消息。
			merged.ID = key
			merged.Source = "mix"
			merged.Account = ""
			merged.Members = nil
			b = &bucket{merged: merged, srcs: map[string]bool{s.Source: true}}
			buckets[key] = b
			order = append(order, key)
			continue
		}
		b.srcs[s.Source] = true
		b.merged.Messages += s.Messages
		if s.LastAt.After(b.merged.LastAt) {
			b.merged.LastAt = s.LastAt
			b.merged.LastText = s.LastText
			b.merged.LastKind = s.LastKind
			b.merged.Avatar = s.Avatar
		}
		if b.merged.Type == "" {
			b.merged.Type = s.Type
		}
	}

	out := make([]model.Session, 0, len(order))
	for _, key := range order {
		b := buckets[key]
		// 来源用独立字段表达，不能写进 Remark：Remark 是备注名，
		// 写进去会把会话标题改成「微信 · 钉钉」，也会覆盖真实的备注。
		b.merged.Sources = sortedSources(b.srcs)
		out = append(out, b.merged)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].LastAt.After(out[j].LastAt) })
	return out
}

func sortedSources(srcs map[string]bool) []string {
	out := make([]string, 0, len(srcs))
	for s := range srcs {
		out = append(out, s)
	}
	sort.Strings(out)
	return out
}
