//go:build !windows

package platform

import "errors"

// IsAdmin 在非 Windows 上恒为 true：没有 UAC 这个概念，
// 密钥提取在其它平台本来也未实现。
func IsAdmin() bool { return true }

// RelaunchAsAdmin 在非 Windows 上不支持。
func RelaunchAsAdmin(args []string) error {
	return errors.New("当前平台不支持提权重启")
}
