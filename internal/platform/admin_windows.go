//go:build windows

package platform

import (
	"fmt"
	"os"
	"strings"
	"unsafe"

	"golang.org/x/sys/windows"
)

// IsAdmin 判断当前进程是否已提权。
//
// 微信 4.x 的密钥要读进程内存，普通权限下 OpenProcess 会失败，
// 界面上需要据此给出「以管理员身份重新启动」的按钮。
func IsAdmin() bool {
	token := windows.GetCurrentProcessToken()
	return token.IsElevated()
}

// RelaunchAsAdmin 以管理员身份重新启动当前程序，返回是否成功发起。
//
// 成功后当前进程应立即退出，否则会出现两个实例抢同一个端口。
func RelaunchAsAdmin(args []string) error {
	exe, err := os.Executable()
	if err != nil {
		return err
	}

	verb, err := windows.UTF16PtrFromString("runas")
	if err != nil {
		return err
	}
	exePtr, err := windows.UTF16PtrFromString(exe)
	if err != nil {
		return err
	}
	quoted := make([]string, 0, len(args))
	for _, a := range args {
		if strings.ContainsAny(a, " \t") {
			quoted = append(quoted, `"`+a+`"`)
		} else {
			quoted = append(quoted, a)
		}
	}
	params, err := windows.UTF16PtrFromString(strings.Join(quoted, " "))
	if err != nil {
		return err
	}

	// ShellExecuteW 的返回值 > 32 表示成功；用户点「否」时返回 5（拒绝访问）。
	ret, _, _ := procShellExecuteW.Call(
		0,
		uintptr(unsafe.Pointer(verb)),
		uintptr(unsafe.Pointer(exePtr)),
		uintptr(unsafe.Pointer(params)),
		0,
		windows.SW_SHOWNORMAL,
	)
	if ret <= 32 {
		if ret == 5 {
			return fmt.Errorf("用户取消了提权")
		}
		return fmt.Errorf("提权失败（ShellExecute 返回 %d）", ret)
	}
	return nil
}

var procShellExecuteW = windows.NewLazySystemDLL("shell32.dll").NewProc("ShellExecuteW")
