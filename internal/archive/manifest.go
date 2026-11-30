// Package archive 定义“标准归档格式”——来源适配器与索引层之间唯一的契约。
//
// 目录结构（每个账号一份归档）：
//
//	<root>/<source>/<accountKey>/
//	├─ manifest.json        # 版本、来源、账号、计数
//	├─ sessions.jsonl       # 每行一个 model.Session
//	├─ messages.jsonl       # 每行一个 model.Message，按 Seq 升序
//	└─ attachments/         # 媒体文件，路径记录在 Message.Attachments[].Path
//
// 任何适配器只要产出这个格式，就自动获得索引、检索、统计、AI 分析与前端浏览能力；
// 索引层不 import 任何来源包。
package archive

import (
	"errors"
	"fmt"
	"time"
)

// SchemaVersion 是归档格式版本。
//
// 演进规则：
//   - 只增字段 → +1（次版本），旧程序读到新归档要能忽略未知字段继续读；
//   - 改语义 / 删字段 / 改目录 → +10（主版本），旧程序必须拒绝并提示升级。
//
// 2: Message 新增 voiceText（语音转写文本，仅当来源本地库保存时才写）；
//
//	语音附件开始填 duration。均为可选字段，旧归档不受影响。
const SchemaVersion = 2

// ToolName 写入归档，便于排查「哪版程序产出的数据」。
const ToolName = "chat-analyze"

var (
	// ErrSchemaTooNew 表示归档由更新版本的程序产出。
	ErrSchemaTooNew = errors.New("归档格式版本高于当前程序，请升级 chat-analyze")
	// ErrSchemaTooOld 表示归档是旧版主版本，需要重新导出。
	ErrSchemaTooOld = errors.New("归档格式已不兼容，请在聊天记录页重新导出")
)

// Manifest 是归档的元信息，也是 reader 的第一道校验。
type Manifest struct {
	SchemaVersion int    `json:"schemaVersion"`
	Source        string `json:"source"`
	Account       string `json:"account"`
	DisplayName   string `json:"displayName,omitempty"`
	// AppVersion 是被解析软件的版本（微信 4.0.3 / 钉钉 v3）。
	AppVersion string `json:"appVersion,omitempty"`
	// Tool 是产出归档的程序名，固定为 ToolName。
	Tool string `json:"tool"`
	// ToolVersion 是产出归档的 chat-analyze 版本。
	ToolVersion string `json:"toolVersion"`
	// SelfUID 是「本人」在该来源里的稳定标识。
	//
	// 存在的意义：消息的 isSelf 是导出时算的，一旦判定规则出错，
	// 整个归档的左右方向就全反了。把本人 ID 一并落盘，索引层就能在
	// 读取时复核并纠正，而不必要求用户重新导出。
	SelfUID    string    `json:"selfUid,omitempty"`
	ExportedAt time.Time `json:"exportedAt"`
	Full       bool      `json:"full"`
	// Counts 便于前端在不解流整个 jsonl 的情况下展示规模。
	Sessions    int `json:"sessions"`
	Messages    int `json:"messages"`
	Attachments int `json:"attachments"`
	// Extra 存放来源特有元数据，键名必须带来源前缀。
	Extra map[string]string `json:"extra,omitempty"`
}

// Key 返回归档的唯一标识，与目录名一致。
func (m Manifest) Key() string { return m.Source + ":" + m.Account }

// Validate 校验版本兼容性。
func (m Manifest) Validate() error {
	switch {
	case m.SchemaVersion <= 0:
		return fmt.Errorf("归档缺少 schemaVersion")
	case m.SchemaVersion > SchemaVersion:
		return fmt.Errorf("%w（归档 %d > 程序 %d）", ErrSchemaTooNew, m.SchemaVersion, SchemaVersion)
	case m.SchemaVersion < SchemaVersion-9:
		return fmt.Errorf("%w（归档 %d < 程序 %d）", ErrSchemaTooOld, m.SchemaVersion, SchemaVersion)
	}
	return nil
}
