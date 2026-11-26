//go:build windows

package media

import (
	"os/exec"
	"syscall"
)

// applyHiddenProcess 让 ffmpeg 子进程在后台静默运行。
//
// 导出时会有几万个缩略图/原图转码，不隐藏窗口会在屏幕上不断弹出控制台。
func applyHiddenProcess(cmd *exec.Cmd) {
	const createNoWindow = 0x08000000
	const createNewProcessGroup = 0x00000200

	if cmd.SysProcAttr == nil {
		cmd.SysProcAttr = &syscall.SysProcAttr{}
	}
	cmd.SysProcAttr.HideWindow = true
	cmd.SysProcAttr.CreationFlags |= createNoWindow | createNewProcessGroup
}
