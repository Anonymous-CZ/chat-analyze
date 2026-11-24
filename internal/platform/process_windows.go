//go:build windows

package platform

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"unsafe"

	"github.com/shirou/gopsutil/v3/process"
	"golang.org/x/sys/windows"
)

// Process 是一个被识别到的聊天软件进程。
type Process struct {
	PID      uint32
	Name     string
	Is64Bits bool
	Version  string
	// OpenFiles 是该进程当前打开的文件路径（去掉 \\?\ 前缀），
	// 用于从「正在被写入的数据库」反推账号数据目录。
	OpenFiles []string
}

// ListProcesses 枚举目标可执行名对应的进程。
func ListProcesses(names ...string) []Process {
	want := make(map[string]struct{}, len(names))
	for _, n := range names {
		want[strings.ToLower(n)] = struct{}{}
	}

	procs, err := process.Processes()
	if err != nil {
		return nil
	}
	var out []Process
	for _, p := range procs {
		name, err := p.Name()
		if err != nil {
			continue
		}
		if _, ok := want[strings.ToLower(name)]; !ok {
			continue
		}
		item := Process{PID: uint32(p.Pid), Name: name}
		item.Is64Bits, _ = Is64BitProcess(item.PID)
		if files, err := p.OpenFiles(); err == nil {
			item.OpenFiles = make([]string, 0, len(files))
			for _, f := range files {
				item.OpenFiles = append(item.OpenFiles, trimLongPath(f.Path))
			}
		}
		out = append(out, item)
	}
	return out
}

// Is64BitProcess 判断进程是否为 64 位。
func Is64BitProcess(pid uint32) (bool, error) {
	h, err := windows.OpenProcess(windows.PROCESS_QUERY_INFORMATION, false, pid)
	if err != nil {
		return false, fmt.Errorf("OpenProcess(%d) 失败: %w", pid, err)
	}
	defer windows.CloseHandle(h)
	var wow64 bool
	if err := windows.IsWow64Process(h, &wow64); err != nil {
		return false, err
	}
	return !wow64, nil
}

// Module 是进程内已加载模块。
type Module struct {
	Name    string
	Path    string
	Base    uintptr
	Size    uint32
	Version string
}

// Modules 列出某个进程加载的全部模块（含文件版本）。
func Modules(pid uint32) []Module {
	snap, err := windows.CreateToolhelp32Snapshot(windows.TH32CS_SNAPMODULE|windows.TH32CS_SNAPMODULE32, pid)
	if err != nil {
		return nil
	}
	defer windows.CloseHandle(snap)

	var out []Module
	var me windows.ModuleEntry32
	me.Size = uint32(windows.SizeofModuleEntry32)
	for err = windows.Module32First(snap, &me); err == nil; err = windows.Module32Next(snap, &me) {
		p := windows.UTF16ToString(me.ExePath[:])
		out = append(out, Module{
			Name:    windows.UTF16ToString(me.Module[:]),
			Path:    p,
			Base:    me.ModBaseAddr,
			Size:    me.ModBaseSize,
			Version: FileVersion(p),
		})
	}
	return out
}

// FindModule 在进程模块表里按名字（大小写不敏感）查找。
func FindModule(pid uint32, name string) (Module, bool) {
	for _, m := range Modules(pid) {
		if strings.EqualFold(m.Name, name) {
			return m, true
		}
	}
	return Module{}, false
}

// FileVersion 读取 PE 固定版本号，形如 4.0.3.16。
func FileVersion(path string) string {
	if path == "" {
		return ""
	}
	var zero windows.Handle
	size, err := windows.GetFileVersionInfoSize(path, &zero)
	if err != nil || size == 0 {
		return ""
	}
	buf := make([]byte, size)
	if err := windows.GetFileVersionInfo(path, 0, size, unsafe.Pointer(&buf[0])); err != nil {
		return ""
	}
	var fixed *windows.VS_FIXEDFILEINFO
	n := uint32(unsafe.Sizeof(*fixed))
	if err := windows.VerQueryValue(unsafe.Pointer(&buf[0]), `\`, unsafe.Pointer(&fixed), &n); err != nil {
		return ""
	}
	return fmt.Sprintf("%d.%d.%d.%d",
		(fixed.FileVersionMS>>16)&0xff,
		(fixed.FileVersionMS>>0)&0xff,
		(fixed.FileVersionLS>>16)&0xff,
		(fixed.FileVersionLS>>0)&0xff)
}

// DefaultV4Roots 返回微信 4.x 可能的数据根目录。
func DefaultV4Roots() []string {
	var roots []string
	if home, err := os.UserHomeDir(); err == nil {
		roots = append(roots,
			filepath.Join(home, "Documents", "xwechat_files"),
			filepath.Join(home, "xwechat_files"),
		)
	}
	for _, drive := range []string{"C:", "D:", "E:", "F:"} {
		roots = append(roots, filepath.Join(drive+string(filepath.Separator), "xwechat_files"))
	}
	return roots
}

func trimLongPath(p string) string {
	p = strings.TrimPrefix(p, `\\?\`)
	return strings.TrimPrefix(p, `\??\`)
}
