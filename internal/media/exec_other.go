//go:build !windows

package media

import "os/exec"

// applyHiddenProcess 在非 Windows 平台不需要特殊处理。
func applyHiddenProcess(cmd *exec.Cmd) {}
