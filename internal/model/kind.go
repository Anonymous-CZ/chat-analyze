// Package model 定义跨来源的统一数据模型。
//
// 设计原则：本包只描述“聊天记录长什么样”，不包含任何聊天软件特有的
// 常量、SQL、路径规则。任何来源（微信、钉钉、未来的飞书/Slack）都必须
// 先把自己的原始数据翻译成本包的结构，再交给归档层落盘。
package model

// Kind 是跨来源统一的消息类型标识。
//
// 它取代了源项目里分散在三处的类型文案
// （pkg/index/stats.go:typeLabels、web/src/lib/format.ts、
// dingwave config.py:CONTENT_TYPE_NAMES），由后端经 /api/meta 统一下发。
type Kind string

const (
	KindText        Kind = "text"
	KindImage       Kind = "image"
	KindVoice       Kind = "voice"
	KindVideo       Kind = "video"
	KindFile        Kind = "file"
	KindSticker     Kind = "sticker"
	KindLink        Kind = "link"
	KindQuote       Kind = "quote"
	KindCard        Kind = "card"
	KindLocation    Kind = "location"
	KindContact     Kind = "contact"
	KindCall        Kind = "call"
	KindTransfer    Kind = "transfer"
	KindRedPacket   Kind = "red_packet"
	KindMiniProgram Kind = "mini_program"
	KindMusic       Kind = "music"
	KindChannel     Kind = "channel"
	KindForward     Kind = "forward"
	KindSystem      Kind = "system"
	KindRecall      Kind = "recall"
	KindOther       Kind = "other"
)

// Category 用于前端分组、统计与筛选口径。
type Category string

const (
	CategoryText   Category = "text"   // 可参与全文检索的纯文本
	CategoryMedia  Category = "media"  // 图片 / 语音 / 视频 / 表情
	CategoryRich   Category = "rich"   // 链接 / 文件 / 卡片 / 引用等
	CategorySystem Category = "system" // 系统提示、撤回、通话等噪声
)

// KindSpec 描述一种消息类型的展示与检索语义。
type KindSpec struct {
	Kind       Kind     `json:"kind"`
	Label      string   `json:"label"`      // 中文展示名，全项目唯一来源
	Category   Category `json:"category"`   // 分组口径
	Icon       string   `json:"icon"`       // 前端图标名（lucide）
	Searchable bool     `json:"searchable"` // 是否进入全文索引
	// Placeholder 是消息正文为空时给 AI 与前端看的占位文字，
	// 例如图片消息在上下文里表现为 "[图片]"。
	Placeholder string `json:"placeholder"`
}

// kindSpecs 是类型的唯一真相来源。新增类型只改这里。
var kindSpecs = []KindSpec{
	{KindText, "文本", CategoryText, "message-square", true, ""},
	{KindImage, "图片", CategoryMedia, "image", false, "[图片]"},
	{KindVoice, "语音", CategoryMedia, "mic", false, "[语音]"},
	{KindVideo, "视频", CategoryMedia, "video", false, "[视频]"},
	{KindFile, "文件", CategoryRich, "file", true, "[文件]"},
	{KindSticker, "表情", CategoryMedia, "smile", false, "[表情]"},
	{KindLink, "链接", CategoryRich, "link", true, "[链接]"},
	{KindQuote, "引用", CategoryRich, "quote", true, "[引用]"},
	{KindCard, "卡片", CategoryRich, "layout-template", true, "[卡片]"},
	{KindLocation, "位置", CategoryRich, "map-pin", true, "[位置]"},
	{KindContact, "名片", CategoryRich, "contact", true, "[名片]"},
	{KindCall, "通话", CategorySystem, "phone", false, "[通话]"},
	{KindTransfer, "转账", CategoryRich, "wallet", true, "[转账]"},
	{KindRedPacket, "红包", CategoryRich, "gift", true, "[红包]"},
	{KindMiniProgram, "小程序", CategoryRich, "app-window", true, "[小程序]"},
	{KindMusic, "音乐", CategoryRich, "music", true, "[音乐]"},
	{KindChannel, "视频号", CategoryRich, "radio", true, "[视频号]"},
	{KindForward, "合并转发", CategoryRich, "copy", true, "[聊天记录]"},
	{KindSystem, "系统消息", CategorySystem, "info", true, ""},
	{KindRecall, "撤回", CategorySystem, "undo", false, "[撤回了一条消息]"},
	{KindOther, "其他", CategorySystem, "help-circle", false, "[其他消息]"},
}

var kindIndex = func() map[Kind]KindSpec {
	m := make(map[Kind]KindSpec, len(kindSpecs))
	for _, s := range kindSpecs {
		m[s.Kind] = s
	}
	return m
}()

// AllKinds 返回全部类型定义，供 /api/meta 下发。
func AllKinds() []KindSpec {
	out := make([]KindSpec, len(kindSpecs))
	copy(out, kindSpecs)
	return out
}

// LookupKind 返回类型定义；未知类型退化为 KindOther 的定义并修正 Kind 字段。
func LookupKind(k Kind) KindSpec {
	if s, ok := kindIndex[k]; ok {
		return s
	}
	s := kindIndex[KindOther]
	s.Kind = k
	if s.Label == "" {
		s.Label = string(k)
	}
	return s
}

// Label 返回中文展示名。
func (k Kind) Label() string { return LookupKind(k).Label }

// Placeholder 返回正文为空时的占位文字。
func (k Kind) Placeholder() string {
	if s, ok := kindIndex[k]; ok {
		return s.Placeholder
	}
	return "[其他消息]"
}

// IsZero 判断是否未设置。
func (k Kind) IsZero() bool { return k == "" }
