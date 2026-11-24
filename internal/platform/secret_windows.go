//go:build windows

// Package platform 封装与操作系统强相关的底层能力：DPAPI 加密、进程与模块探测。
//
// 这一层是唯一允许出现 golang.org/x/sys/windows 的地方，其余包只依赖本包导出的
// 与平台无关的函数签名，为将来支持 macOS/Linux 留出替换点。
package platform

import (
	"errors"
	"fmt"
	"unsafe"

	"golang.org/x/sys/windows"
)

// cryptProtectUIForbidden 禁止 DPAPI 弹 UI，否则后台导出会被阻塞。
const cryptProtectUIForbidden = 0x1

var (
	modCrypt32             = windows.NewLazySystemDLL("crypt32.dll")
	modKernel32            = windows.NewLazySystemDLL("kernel32.dll")
	procCryptProtectData   = modCrypt32.NewProc("CryptProtectData")
	procCryptUnprotectData = modCrypt32.NewProc("CryptUnprotectData")
	procLocalFree          = modKernel32.NewProc("LocalFree")
)

// dataBlob 对应 Win32 DATA_BLOB。
type dataBlob struct {
	size uint32
	ptr  *byte
}

func newDataBlob(b []byte) dataBlob {
	if len(b) == 0 {
		return dataBlob{}
	}
	return dataBlob{size: uint32(len(b)), ptr: &b[0]}
}

// Protect 用当前 Windows 用户的 DPAPI 密钥加密。
//
// 换用户或换机器都解不开，因此密钥缓存与 API Key 都可以安全落盘。
// entropy 必须是稳定的固定值，否则换版本后无法解密历史数据。
func Protect(plain, entropy []byte) ([]byte, error) {
	if len(plain) == 0 {
		return nil, errors.New("protect: 空数据")
	}
	in := newDataBlob(plain)
	ent := newDataBlob(entropy)
	var out dataBlob
	ret, _, callErr := procCryptProtectData.Call(
		uintptr(unsafe.Pointer(&in)),
		0,
		uintptr(unsafe.Pointer(&ent)),
		0,
		0,
		cryptProtectUIForbidden,
		uintptr(unsafe.Pointer(&out)),
	)
	if ret == 0 {
		return nil, fmt.Errorf("CryptProtectData 失败: %w", callErr)
	}
	defer procLocalFree.Call(uintptr(unsafe.Pointer(out.ptr)))
	return append([]byte(nil), unsafe.Slice(out.ptr, out.size)...), nil
}

// Unprotect 解密 DPAPI 密文。
func Unprotect(blob, entropy []byte) ([]byte, error) {
	if len(blob) == 0 {
		return nil, errors.New("unprotect: 空数据")
	}
	in := newDataBlob(blob)
	ent := newDataBlob(entropy)
	var out dataBlob
	ret, _, callErr := procCryptUnprotectData.Call(
		uintptr(unsafe.Pointer(&in)),
		0,
		uintptr(unsafe.Pointer(&ent)),
		0,
		0,
		cryptProtectUIForbidden,
		uintptr(unsafe.Pointer(&out)),
	)
	if ret == 0 {
		return nil, fmt.Errorf("CryptUnprotectData 失败（密文可能由其他 Windows 账户创建）: %w", callErr)
	}
	defer procLocalFree.Call(uintptr(unsafe.Pointer(out.ptr)))
	return append([]byte(nil), unsafe.Slice(out.ptr, out.size)...), nil
}

// IsWindows 供上层做能力判断。
const IsWindows = true
