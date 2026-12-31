package app

import (
	"golang.org/x/sys/windows"
	"os"
)

// 文件句柄关闭或进程退出即释放，不用按 PID 猜测锁是否过期。
func lockExportFile(f *os.File) error {
	return windows.LockFileEx(windows.Handle(f.Fd()), windows.LOCKFILE_EXCLUSIVE_LOCK|windows.LOCKFILE_FAIL_IMMEDIATELY, 0, 1, 0, &windows.Overlapped{})
}
