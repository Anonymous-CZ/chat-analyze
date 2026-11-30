package model

import "time"

// SessionType 描述会话形态。
type SessionType string

const (
	SessionPrivate  SessionType = "private"
	SessionGroup    SessionType = "group"
	SessionOfficial SessionType = "official" // 公众号 / 服务号 / 机器人
	SessionSystem   SessionType = "system"   // 文件传输助手、系统通知
)

// Attachment 是归档内一个媒体文件的引用。
//
// Path 一律是相对归档根目录的 POSIX 风格路径（如 attachments/images/ab/cd.jpg），
// 绝不允许出现绝对路径或 ..，归档可整体搬家。
type Attachment struct {
	Type     string `json:"type"`               // image / voice / video / file / sticker
	Path     string `json:"path"`               // 归档内相对路径
	FileName string `json:"fileName,omitempty"` // 原始文件名
	Mime     string `json:"mime,omitempty"`
	Size     int64  `json:"size,omitempty"`
	Width    int    `json:"width,omitempty"`
	Height   int    `json:"height,omitempty"`
	Duration int    `json:"duration,omitempty"` // 秒，语音/视频
	// Thumb 缩略图（可选），同样是归档内相对路径。
	Thumb string `json:"thumb,omitempty"`
	// URL 是原图在服务端的地址（可能带签名、会过期）。
	//
	// 存在的意义：本地缓存缺失时还能补下载——表情包尤其常见，
	// 客户端没点开过就不会落盘，但消息里带着 CDN 地址。
	URL string `json:"url,omitempty"`
}

// Quote 是被引用消息的摘要，只保留展示所需的最小字段。
type Quote struct {
	MessageID string `json:"messageId,omitempty"`
	Sender    string `json:"sender,omitempty"`
	Kind      Kind   `json:"kind,omitempty"`
	Text      string `json:"text,omitempty"`
}

// Message 是跨来源统一的单条消息。
type Message struct {
	// ID 必须在 (Source, Account) 内唯一，用于增量去重。
	ID        string    `json:"id"`
	Source    string    `json:"source"`
	Account   string    `json:"account"`
	SessionID string    `json:"sessionId"`
	Seq       int64     `json:"seq"` // 来源内单调递增的排序键；无则用时间戳
	SentAt    time.Time `json:"sentAt"`

	SenderID   string `json:"senderId,omitempty"`
	SenderName string `json:"senderName,omitempty"`
	IsSelf     bool   `json:"isSelf,omitempty"`

	Kind Kind `json:"kind"`
	// Text 是已归一化为纯文本的正文：XML/appmsg/卡片都要在这里摊平，
	// 前端与 AI 都不再处理来源私有格式。
	Text string `json:"text,omitempty"`
	// VoiceText 是聊天软件自己「语音转文字」的结果，只在本地库确实保存时才有。
	//
	// 与 Text 严格分离：语音消息的正文恒为空，转写不改变消息类型、
	// 不计入「文字消息」统计；但它会进入全文索引与 AI 上下文，
	// 这样语音也能被关键词命中，又不会被当成普通文字消息。
	VoiceText string `json:"voiceText,omitempty"`

	Quote       *Quote       `json:"quote,omitempty"`
	Attachments []Attachment `json:"attachments,omitempty"`
	// Extra 存放来源特有的少量元数据（appType、svg、url 等），
	// 键名必须带来源前缀，避免不同来源互相污染。
	Extra map[string]string `json:"extra,omitempty"`
}

// DisplayText 返回用于检索、摘要与 AI 上下文的文本。
//
// 正文优先；语音转写作为补充一起纳入（两者不会同时出现在同一条消息上，
// 但仍按「都有就都带上」处理，避免未来来源把说明文字挂在语音消息上时丢失）。
func (m Message) DisplayText() string {
	switch {
	case m.Text != "" && m.VoiceText != "":
		return m.Text + "\n" + m.VoiceText
	case m.Text != "":
		return m.Text
	case m.VoiceText != "":
		return m.VoiceText
	}
	return m.Kind.Placeholder()
}

// Session 是一个会话（单聊 / 群聊 / 公众号）。
type Session struct {
	ID      string      `json:"id"`
	Source  string      `json:"source"`
	Account string      `json:"account"`
	Name    string      `json:"name"`
	Remark  string      `json:"remark,omitempty"`
	Type    SessionType `json:"type"`

	Avatar      string    `json:"avatar,omitempty"` // 归档内相对路径
	MemberCount int       `json:"memberCount,omitempty"`
	LastAt      time.Time `json:"lastAt"`
	LastText    string    `json:"lastText,omitempty"`
	LastKind    Kind      `json:"lastKind,omitempty"`
	Messages    int       `json:"messages"`

	Members []Member `json:"members,omitempty"`
	// Sources 仅融合视图使用：这条会话来自哪些软件（wechat / dingtalk）。
	// 不写入归档、不进索引，只用于前端在「全部」视图里显示来源标签。
	Sources []string `json:"sources,omitempty"`
}

// Title 返回展示标题：有备注用备注，否则用会话名。
func (s Session) Title() string {
	if s.Remark != "" {
		return s.Remark
	}
	return s.Name
}

// Member 是群成员或联系人摘要。
type Member struct {
	ID     string `json:"id"`
	Name   string `json:"name,omitempty"`
	Remark string `json:"remark,omitempty"`
	Avatar string `json:"avatar,omitempty"`
	IsSelf bool   `json:"isSelf,omitempty"`
}

// Contact 是一个联系人或群。
type Contact struct {
	ID     string `json:"id"`
	Source string `json:"source"`
	Name   string `json:"name,omitempty"`
	Remark string `json:"remark,omitempty"`
	Alias  string `json:"alias,omitempty"`
	Type   string `json:"type,omitempty"` // friend / group / official / bot
	Avatar string `json:"avatar,omitempty"`
}

// Title 返回展示名：备注优先。
func (c Contact) Title() string {
	if c.Remark != "" {
		return c.Remark
	}
	if c.Name != "" {
		return c.Name
	}
	return c.ID
}
