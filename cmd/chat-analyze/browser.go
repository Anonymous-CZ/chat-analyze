package main

import (
	"fmt"
	"os/exec"
	"runtime"
)

// openBrowser 用系统默认浏览器打开本地地址。
func openBrowser(url string) error {
	switch runtime.GOOS {
	case "windows":
		// rundll32 比 `cmd /c start` 更稳：不会因为 URL 里的 & 被 shell 截断。
		return exec.Command("rundll32", "url.dll,FileProtocolHandler", url).Start()
	case "darwin":
		return exec.Command("open", url).Start()
	default:
		if err := exec.Command("xdg-open", url).Start(); err != nil {
			return fmt.Errorf("无法打开浏览器: %w", err)
		}
		return nil
	}
}
