// Package source 定义聊天软件适配器的扩展点。
//
// 新增一个聊天软件只需要三步：
//  1. 在 internal/source/<name>/ 实现 Source 接口；
//  2. 在 internal/source/registry.go 的 builtin() 里注册；
//  3. 前端无需改动——来源列表、类型文案、归档都在 /api/meta 里下发。
//
// 适配器是唯一允许接触原始数据库、进程内存、私有文件格式的层。
// 它必须把一切翻译成 model 结构，再用 archive.Writer 落盘。
package source

import (
	"context"

	"github.com/chenz/chat-analyze/internal/archive"
	"github.com/chenz/chat-analyze/internal/model"
)

// DiscoverOptions 控制一次账号探测。
type DiscoverOptions struct {
	// ManualPath 允许用户手工指定数据目录，探测失败时的兜底。
	ManualPath string
	// IncludeUnavailable 为 true 时把"检测到但不可用"的账号也返回（带 Note）。
	IncludeUnavailable bool
}

// Source 是一个聊天软件的解析适配器。
type Source interface {
	// ID 是稳定的英文标识（wechat / dingtalk），会写进归档与 API。
	ID() string
	// DisplayName 是界面展示名（微信 / 钉钉）。
	DisplayName() string
	// Discover 列出本机可导出的账号。
	Discover(ctx context.Context, o DiscoverOptions) ([]model.Account, error)
	// Export 把一个账号的数据导出为标准归档，返回最终 manifest。
	Export(ctx context.Context, acc model.Account, dst string, o model.ExportOptions, p ProgressFunc) (*archive.Manifest, error)
	// Diagnose 输出环境自检项，`doctor` 子命令直接展示。
	Diagnose(ctx context.Context) []Check
}

// ProgressFunc 接收导出进度；实现方可能并发调用，调用方需自行保证线程安全。
type ProgressFunc func(model.Progress)

// Status 是自检项的结果等级。
type Status string

const (
	StatusOK   Status = "ok"
	StatusWarn Status = "warn"
	StatusFail Status = "fail"
	StatusSkip Status = "skip"
)

// Check 是一条自检结果。
type Check struct {
	Name   string `json:"name"`
	Status Status `json:"status"`
	Detail string `json:"detail,omitempty"`
	// Hint 是可执行的修复建议，不能只是"失败了"。
	Hint string `json:"hint,omitempty"`
}

// Nop 是一个空的进度回调。
func Nop(model.Progress) {}
