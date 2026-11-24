//go:build windows

package keyring

// 进程内存扫描：所有策略的底座。
//
// 微信把明文 key 放在 std::string / 自研结构里，两者都是 {ptr, len} 布局，
// 长度字段紧跟在指针之后（x64 8 字节，x86 4 字节），所以可以用「长度=32」
// 这个特征反查指针。候选最终是否可用完全交给 validator 判断，这里不做任何猜测。

import (
	"bytes"
	"encoding/binary"
	"encoding/hex"
	"fmt"
	"log"
	"path/filepath"
	"strings"
	"unsafe"

	"golang.org/x/sys/windows"

	"github.com/chenz/chat-analyze/internal/source/wechat/sqlcipher"
)

const userSpaceMax = 0x0000800000000000

type memRegion struct {
	base uintptr
	buf  []byte
}

func openTargetProcess(pid uint32) (windows.Handle, error) {
	h, err := windows.OpenProcess(windows.PROCESS_QUERY_INFORMATION|windows.PROCESS_VM_READ, false, pid)
	if err != nil {
		return 0, fmt.Errorf("打开微信进程失败(PID=%d): %w；请以管理员身份运行", pid, err)
	}
	return h, nil
}

func readMem(h windows.Handle, addr uintptr, size int) ([]byte, bool) {
	if addr < 0x10000 || uint64(addr) >= userSpaceMax {
		return nil, false
	}
	buf := make([]byte, size)
	var got uintptr
	if err := windows.ReadProcessMemory(h, addr, &buf[0], uintptr(size), &got); err != nil {
		return nil, false
	}
	return buf[:got], uint64(got) == uint64(size)
}

// collectKeyCandidates 在全内存里找「{指针, 长度=32}」结构，读出 32 字节候选。
func collectKeyCandidates(pid uint32, is64 bool, limit int) ([][]byte, string, error) {
	h, err := openTargetProcess(pid)
	if err != nil {
		return nil, "", err
	}
	defer windows.CloseHandle(h)

	marker8 := []byte{KeySize, 0, 0, 0, 0, 0, 0, 0}
	marker4 := []byte{KeySize, 0, 0, 0}

	seen := make(map[string]struct{}, 1024)
	out := make([][]byte, 0, 256)

	readAt := func(addr uint64) {
		if len(out) >= limit {
			return
		}
		buf, ok := readMem(h, uintptr(addr), KeySize)
		if !ok {
			return
		}
		id := string(buf)
		if _, dup := seen[id]; dup {
			return
		}
		seen[id] = struct{}{}
		out = append(out, buf)
	}

	regions, scanned := 0, 0
	var mbi windows.MemoryBasicInformation
	var addr uintptr
	for len(out) < limit {
		if err := windows.VirtualQueryEx(h, addr, &mbi, unsafe.Sizeof(mbi)); err != nil {
			break
		}
		if mbi.RegionSize == 0 {
			break
		}
		next := mbi.BaseAddress + mbi.RegionSize

		if mbi.State == windows.MEM_COMMIT && mbi.RegionSize <= 256<<20 &&
			mbi.Protect&windows.PAGE_GUARD == 0 && mbi.Protect&windows.PAGE_NOACCESS == 0 {
			buf := make([]byte, mbi.RegionSize)
			var got uintptr
			if err := windows.ReadProcessMemory(h, mbi.BaseAddress, &buf[0], mbi.RegionSize, &got); err == nil && got > 0 {
				buf = buf[:got]
				regions++
				scanned += int(got)

				marker := marker4
				step := 4
				if is64 {
					marker, step = marker8, 8
				}
				off := 0
				for len(out) < limit {
					i := bytes.Index(buf[off:], marker)
					if i < 0 {
						break
					}
					pos := off + i
					off = pos + len(marker)
					if pos < step {
						continue
					}
					if is64 {
						readAt(binary.LittleEndian.Uint64(buf[pos-step : pos]))
					} else {
						readAt(uint64(binary.LittleEndian.Uint32(buf[pos-step : pos])))
					}
				}
			}
		}

		if next <= addr {
			break
		}
		addr = next
	}
	return out, fmt.Sprintf("区域=%d 扫描=%dMB", regions, scanned>>20), nil
}

// snapshotMemory 把进程所有可读区域读进内存（4.x Config.Cipher 定位需要交叉引用）。
func snapshotMemory(h windows.Handle, maxRegion uintptr) ([]memRegion, error) {
	var regions []memRegion
	var mbi windows.MemoryBasicInformation
	var addr uintptr
	for {
		if err := windows.VirtualQueryEx(h, addr, &mbi, unsafe.Sizeof(mbi)); err != nil {
			break
		}
		if mbi.RegionSize == 0 {
			break
		}
		if mbi.State == windows.MEM_COMMIT && mbi.RegionSize <= maxRegion &&
			mbi.Protect&windows.PAGE_GUARD == 0 && mbi.Protect&windows.PAGE_NOACCESS == 0 {
			buf := make([]byte, mbi.RegionSize)
			var got uintptr
			if err := windows.ReadProcessMemory(h, mbi.BaseAddress, &buf[0], mbi.RegionSize, &got); err == nil && got > 0 {
				regions = append(regions, memRegion{base: mbi.BaseAddress, buf: buf[:got]})
			}
		}
		next := mbi.BaseAddress + mbi.RegionSize
		if next <= addr {
			break
		}
		addr = next
	}
	if len(regions) == 0 {
		return nil, fmt.Errorf("无法读取目标进程内存")
	}
	return regions, nil
}

// ---------------------------------------------------------------------------
// 4.1+ Config.Cipher 链路
//
//	"com.Tencent.WCDB.Config.Cipher"
//	  -> {ptr, len=30} 引用对 (qaddr)
//	  -> node_base = qaddr-0x10, node[0x28] = config_ptr
//	  -> config_ptr+0x88 处是 std::string{ptr,len}，内容为 99 字节混淆 blob
//	  -> 用 32 字节循环 XOR 还原 x'<64hex enc_key><32hex salt>'
// ---------------------------------------------------------------------------

const (
	v4ConfigCipherName = "com.Tencent.WCDB.Config.Cipher"
	v4BlobLen          = 99
	v4MaskLen          = 32
)

func u64le(b []byte) uint64 {
	if len(b) < 8 {
		return 0
	}
	return binary.LittleEndian.Uint64(b)
}

// scanCipherKeysV4 走完整条定位链路，返回 相对路径 -> enc_key。
func scanCipherKeysV4(pid uint32, dbStorage string, v *validator) (map[string][]byte, error) {
	h, err := openTargetProcess(pid)
	if err != nil {
		return nil, err
	}
	defer windows.CloseHandle(h)

	regions, err := snapshotMemory(h, 512<<20)
	if err != nil {
		return nil, err
	}
	blobs := collectCipherBlobs(h, regions)
	if len(blobs) == 0 {
		return nil, fmt.Errorf("未找到 Config.Cipher blob（该版本可能不再缓存明文 key）")
	}

	var b99 [][]byte
	for _, b := range blobs {
		if len(b) == v4BlobLen {
			b99 = append(b99, b)
		}
	}
	if len(b99) == 0 {
		return nil, fmt.Errorf("没有 %d 字节的 cipher blob（共 %d 个）", v4BlobLen, len(blobs))
	}

	mask, ambiguous := solveMask(b99)
	if mask == nil {
		return nil, fmt.Errorf("无法从 %d 个 blob 解出 XOR mask", len(b99))
	}
	if ambiguous > 0 {
		log.Printf("wechat v4: mask 有 %d 个字节存在歧义", ambiguous)
	}

	result := make(map[string][]byte, len(b99))
	for _, blob := range b99 {
		decoded := make([]byte, len(blob))
		for i := range blob {
			decoded[i] = blob[i] ^ mask[i%v4MaskLen]
		}
		s := string(decoded)
		if len(s) < v4BlobLen || s[1] != '\'' || s[v4BlobLen-1] != '\'' {
			continue
		}
		run := strings.ToLower(s[2 : v4BlobLen-1])
		if len(run) != 96 || !isHexString(run) {
			continue
		}
		key, decErr := hex.DecodeString(run[:64])
		if decErr != nil || len(key) != KeySize {
			continue
		}
		// 优先用内嵌 salt 直接定位到具体数据库，避免逐库试错。
		if rel, ok := v.saltRel(run[64:96]); ok {
			if v.CheckOne(rel, key) {
				result[rel] = key
				continue
			}
		}
		for _, rel := range v.Match(key) {
			result[rel] = key
		}
	}

	if len(result) == 0 {
		return nil, fmt.Errorf("解出的 key 与任何数据库都不匹配")
	}
	return result, nil
}

func collectCipherBlobs(h windows.Handle, regions []memRegion) [][]byte {
	needle := []byte(v4ConfigCipherName)

	var needleAddrs []uintptr
	for _, r := range regions {
		off := 0
		for {
			i := bytes.Index(r.buf[off:], needle)
			if i < 0 {
				break
			}
			needleAddrs = append(needleAddrs, r.base+uintptr(off+i))
			off += i + len(needle)
			if off >= len(r.buf) {
				break
			}
		}
	}
	if len(needleAddrs) == 0 {
		return nil
	}

	var blobs [][]byte
	seenCfg := map[uintptr]bool{}
	for _, na := range needleAddrs {
		pat := make([]byte, 16)
		binary.LittleEndian.PutUint64(pat[0:], uint64(na))
		binary.LittleEndian.PutUint64(pat[8:], uint64(len(needle)))

		for _, r := range regions {
			off := 0
			for {
				i := bytes.Index(r.buf[off:], pat)
				if i < 0 {
					break
				}
				qaddr := r.base + uintptr(off+i)
				off += i + 1
				if off >= len(r.buf) {
					break
				}

				node, ok := readMem(h, qaddr-0x10, 0x50)
				if !ok {
					continue
				}
				if uintptr(u64le(node[0x10:])) != na || u64le(node[0x18:]) != uint64(len(needle)) {
					continue
				}
				cfgPtr := uintptr(u64le(node[0x28:]))
				if cfgPtr < 0x10000 || uint64(cfgPtr) >= userSpaceMax || seenCfg[cfgPtr] {
					continue
				}
				seenCfg[cfgPtr] = true

				obj, ok := readMem(h, cfgPtr+0x88, 0x28)
				if !ok {
					continue
				}
				dataPtr := uintptr(u64le(obj[0x8:]))
				dataLen := u64le(obj[0x10:])
				if dataLen == 0 || dataLen > 1024 || dataPtr < 0x10000 || uint64(dataPtr) >= userSpaceMax {
					continue
				}
				blob, ok := readMem(h, dataPtr, int(dataLen))
				if !ok {
					continue
				}
				blobs = append(blobs, blob)
			}
		}
	}
	return blobs
}

// solveMask 用多个 blob 联合求解 32 字节循环 XOR mask。
// 明文形态固定为 x' + 96 个 hex + '，所以每个字节位置可以独立求解。
func solveMask(blobs [][]byte) ([]byte, int) {
	mask := make([]byte, v4MaskLen)
	ambiguous := 0
	for i := 0; i < v4MaskLen; i++ {
		found := -1
		cnt := 0
		for m := 0; m < 256; m++ {
			ok := true
			for _, blob := range blobs {
				n := len(blob)
				for j := i; j < n; j += v4MaskLen {
					p := blob[j] ^ byte(m)
					switch {
					case j == 0:
						ok = p == 'x' || p == 'X'
					case j == 1:
						ok = p == '\''
					case j == n-1:
						ok = p == '\''
					default:
						ok = isHexByte(p)
					}
					if !ok {
						break
					}
				}
				if !ok {
					break
				}
			}
			if ok {
				cnt++
				if found < 0 {
					found = m
				}
			}
		}
		if cnt > 1 {
			ambiguous++
		}
		if found < 0 {
			return nil, -1
		}
		mask[i] = byte(found)
	}
	return mask, ambiguous
}

func isHexByte(c byte) bool {
	return (c >= '0' && c <= '9') || (c >= 'a' && c <= 'f') || (c >= 'A' && c <= 'F')
}

func isHexString(s string) bool {
	for i := 0; i < len(s); i++ {
		if !isHexByte(s[i]) {
			return false
		}
	}
	return true
}

// ---------------------------------------------------------------------------
// 3.x WeChatWin.dll 映像扫描
// ---------------------------------------------------------------------------

var deviceSymbols = [][]byte{
	[]byte("android\x00\x00\x00\x00\x00\x00\x00\x00\x00\x07\x00\x00\x00"),
	[]byte("pad-android\x00\x00\x00\x00\x00\x0b\x00\x00\x00"),
	[]byte("iphone\x00\x00\x00\x00\x00\x00\x00\x00\x00\x00\x06\x00\x00\x00"),
	[]byte("ipad\x00\x00\x00\x00\x00\x00\x00\x00\x00\x00\x00\x00\x04\x00\x00\x00"),
	[]byte("OHOS\x00\x00\x00\x00\x00\x00\x00\x00\x00\x00\x00\x00\x04\x00\x00\x00"),
}

// scanDLLImageKey 在 WeChatWin.dll 映像里定位 {ptr,len=32} 并逐候选校验。
func scanDLLImageKey(req Request) ([]byte, string, error) {
	page, err := sqlcipher.LoadPage(filepath.Join(req.AccountDir, "Msg", "Media.db"))
	if err != nil {
		return nil, "", fmt.Errorf("读取 Media.db 失败: %w", err)
	}

	h, err := openTargetProcess(req.PID)
	if err != nil {
		return nil, "", err
	}
	defer windows.CloseHandle(h)

	image := make([]byte, req.DllBaseSize)
	var got uintptr
	if err := windows.ReadProcessMemory(h, req.DllBaseAddr, &image[0], uintptr(len(image)), &got); err != nil {
		return nil, "读取 DLL 映像失败", err
	}
	image = image[:got]

	offset := 0
	for {
		idx := findDeviceSymbol(image[offset:])
		if idx < 0 {
			return nil, "映像中未找到设备标识", nil
		}
		idx += offset
		for _, ptr := range findKeyPtrs(image[offset:idx], req.Is64Bits) {
			if len(ptr) < 4 {
				continue
			}
			var addr uint64
			if req.Is64Bits {
				if len(ptr) < 8 {
					continue
				}
				addr = binary.LittleEndian.Uint64(ptr)
			} else {
				addr = uint64(binary.LittleEndian.Uint32(ptr))
			}
			if addr == 0 {
				continue
			}
			key, ok := readMem(h, uintptr(addr), KeySize)
			if !ok {
				continue
			}
			if sqlcipher.V3.CheckPage1(page, key) {
				return key, "DLL 映像命中", nil
			}
		}
		offset = idx + 20
		if offset >= len(image) {
			return nil, "已扫描到映像末尾", nil
		}
	}
}

func findDeviceSymbol(buf []byte) int {
	for _, s := range deviceSymbols {
		if i := bytes.Index(buf, s); i >= 0 {
			return i
		}
	}
	return -1
}

// findKeyPtrs 倒序扫描「长度字段=32」的位置，取它前一个指针宽度的字节作为候选指针。
func findKeyPtrs(buf []byte, is64 bool) [][]byte {
	step := 8
	if !is64 {
		step = 4
	}
	marker := make([]byte, step)
	marker[0] = KeySize

	var out [][]byte
	for pos := len(buf) - step; pos >= step; pos -= step {
		if bytes.Equal(buf[pos:pos+step], marker) {
			out = append(out, buf[pos-step:pos])
		}
	}
	return out
}
