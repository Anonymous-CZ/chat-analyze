//go:build !windows

package platform

import "errors"

// IsWindows 供上层做能力判断。
const IsWindows = false

var errUnsupported = errors.New("当前平台不支持 DPAPI，密钥加密能力不可用")

// Protect 非 Windows 平台暂不提供等价的安全存储。
func Protect(plain, entropy []byte) ([]byte, error) { return nil, errUnsupported }

// Unprotect 非 Windows 平台暂不提供等价的安全存储。
func Unprotect(blob, entropy []byte) ([]byte, error) { return nil, errUnsupported }
