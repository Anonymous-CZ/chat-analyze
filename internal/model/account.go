package model

import (
	"sync"
	"time"
)

// Account 是某个聊天软件里的一个可导出账号。
type Account struct {
	Source      string `json:"source"` // wechat / dingtalk
	ID          string `json:"id"`     // wxid_xxx / 钉钉 uid
	DisplayName string `json:"displayName,omitempty"`
	Avatar      string `json:"avatar,omitempty"`
	// DataDir 是原始数据位置（进程内存反推出的目录），只用于展示与诊断，
	// 不会写进归档，避免泄漏本机绝对路径。
	DataDir string `json:"-"`
	// ProcessID 是该账号对应的进程，导出时用于读取进程内存（提取密钥）。
	// 不写进归档；进程退出后该值失效，需重新探测。
	ProcessID uint32 `json:"-"`
	// Version 是被解析软件的版本，例如 3.9.12 / 4.0.3 / v3。
	Version   string    `json:"version,omitempty"`
	Detected  time.Time `json:"detected,omitempty"`
	Available bool      `json:"available"`
	// Note 记录不可用的原因，展示给用户（例如「需要管理员权限」）。
	Note string `json:"note,omitempty"`
}

// Key 返回跨来源唯一标识。
func (a Account) Key() string { return a.Source + ":" + a.ID }

// ExportOptions 控制一次导出行为，各来源按需读取自己认识的字段。
type ExportOptions struct {
	// JobID 非空时允许保留未提交的批次。Boundary 在安全边界返回暂停或取消信号。
	CommitLock sync.Locker
	JobID      string
	Boundary   func(completed, total, messages int) error
	// Full 为 true 时忽略增量水位，全量重导。
	Full bool
	// Incremental 为 true 时基于上次水位只导新增。
	Incremental bool
	// WithMedia 控制是否还原图片/语音/视频等附件。
	WithMedia bool
	// MediaWorkers 是媒体处理并发数，0 表示用来源默认值（当前为 1）。
	//
	// 并发只覆盖「解密 / 转码 / 拷贝」这类纯 CPU+IO 工作；归档写入仍是单线程，
	// 因此 messages.jsonl 的顺序与串行导出一致。
	MediaWorkers int
	// BeginMediaBatch 在上一批全部写完后读取本批并发，返回的释放函数在所有 worker 退出后调用。
	BeginMediaBatch func() (workers int, end func(), err error)
	// DeferImages 为 true 时不在导出阶段调用 ffmpeg 把 wxgf 转成 JPEG，
	// 归档里保留 .wxgf 原图，查看时由 /media 按需转码并写本机缓存。
	// 解密（dat → 明文）仍然立即完成：它依赖当前进程内存里的密钥，不能延后。
	DeferImages bool
	// Sessions 非空时只导出这些会话（会话 ID 列表）；空表示整账号。
	// 片段导出由调用方写入独立目录，绝不覆盖整账号归档。
	Sessions []string
	// FFmpegPath 由装配层注入，来源不自行探测。
	FFmpegPath string
	// Since 只导出该时间之后的消息，Zero 表示不限。
	Since time.Time
}

// Progress 是一次导出进度快照。
type Progress struct {
	Phase   string `json:"phase"` // discover / keys / decrypt / parse / media / done
	Current int    `json:"current"`
	Total   int    `json:"total"`
	Message string `json:"message,omitempty"`
	// Err 非空表示该阶段出错但导出可能继续（例如个别附件解密失败）。
	Err string `json:"err,omitempty"`
}
