//go:build windows

package wechat

import (
	"context"
	"os"
	"path/filepath"

	"github.com/chenz/chat-analyze/internal/media"
	"github.com/chenz/chat-analyze/internal/platform"
	"github.com/chenz/chat-analyze/internal/source"
	"github.com/chenz/chat-analyze/internal/source/wechat/keyring"
)

// toolVersion 由构建脚本注入（-ldflags "-X ...toolVersion=0.1.0"）。
var toolVersion = "dev"

// Source 是微信适配器。
type Source struct{}

// ID 返回稳定的来源标识。
func (s *Source) ID() string { return "wechat" }

// DisplayName 返回界面展示名。
func (s *Source) DisplayName() string { return "微信" }

// Diagnose 输出环境自检项。
func (s *Source) Diagnose(ctx context.Context) []source.Check {
	var checks []source.Check

	v4Procs := platform.ListProcesses(exeV4)
	v3Procs := platform.ListProcesses(exeV3)
	switch {
	case len(v4Procs) > 0:
		checks = append(checks, source.Check{
			Name: "微信 4.x 进程", Status: source.StatusOK,
			Detail: versionOf(v4Procs[0].PID, "Weixin.dll"),
		})
	case len(v3Procs) > 0:
		checks = append(checks, source.Check{
			Name: "微信 3.x 进程", Status: source.StatusOK,
			Detail: versionOf(v3Procs[0].PID, "WeChatWin.dll"),
		})
	default:
		checks = append(checks, source.Check{
			Name: "微信进程", Status: source.StatusWarn,
			Detail: "未检测到正在运行的微信",
			Hint:   "打开并登录 PC 微信后再导出；若微信已退出，可尝试从磁盘数据目录导出（需要密钥缓存）",
		})
	}

	// 优先从进程句柄反推（能覆盖非默认安装路径），失败再扫磁盘。
	var dbStorage, account string
	if p, ok := s.findV4Process(); ok {
		dbStorage, account = locateV4Storage(p)
	}
	if dbStorage == "" {
		dbStorage, account = locateV4StorageByDefault()
	}
	if dbStorage == "" {
		checks = append(checks, source.Check{
			Name: "4.x 数据目录", Status: source.StatusWarn,
			Detail: "未找到 xwechat_files\\<账号>\\db_storage",
			Hint:   "确认微信 4.x 已登录过，或用 export -data 手工指定账号目录",
		})
	} else {
		pages, err := keyring.LoadV4Pages(dbStorage)
		status := source.StatusOK
		detail := account + "：" + dbStorage
		hint := ""
		if err != nil {
			status = source.StatusFail
			detail = err.Error()
			hint = "检查目录权限"
		}
		checks = append(checks, source.Check{Name: "4.x 数据目录", Status: status, Detail: detail, Hint: hint})
		_ = pages
	}

	if platform.IsWindows {
		checks = append(checks, source.Check{
			Name: "密钥缓存", Status: source.StatusOK,
			Detail: keyring.DefaultCachePath(),
			Hint:   "缓存使用 DPAPI 加密，绑定当前 Windows 账户",
		})
	}

	ff := media.SharedFFmpeg("")
	st := ff.Status()
	status := source.StatusOK
	if !st.Available {
		status = source.StatusWarn
	}
	checks = append(checks, source.Check{
		Name: "ffmpeg", Status: status, Detail: st.Path, Hint: st.Hint,
	})

	if home, err := os.UserHomeDir(); err == nil {
		legacy := filepath.Join(home, "Documents", "WeChat Files")
		if entries, e := os.ReadDir(legacy); e == nil && len(entries) > 0 {
			checks = append(checks, source.Check{
				Name: "3.x 数据目录", Status: source.StatusOK, Detail: legacy,
			})
		}
	}
	return checks
}

func versionOf(pid uint32, dll string) string {
	if m, ok := platform.FindModule(pid, dll); ok && m.Version != "" {
		return m.Version
	}
	return "版本未知"
}
