//go:build windows

package keyring

// 三条进程内策略，按代价从低到高串行：
//
//	cipher-config  4.1+ 的 WCDB Config.Cipher（XOR 混淆的 x'<96hex>'），最便宜
//	dll-image-scan 3.x 的 WeChatWin.dll 映像扫描（兼容路径）
//	rawkey-scan    全内存 {ptr,len=32} 结构扫描，覆盖「key 只在堆里」的版本
//
// rawkey-scan 代价最高，永远排最后；前序命中就不会执行。

import (
	"encoding/hex"
	"fmt"
	"runtime"
	"sync"
)

// fromCipherConfig 4.1+：走 Config.Cipher 定位链路。
func fromCipherConfig(req Request, v *validator) (map[string][]byte, string, error) {
	km, err := scanCipherKeysV4(req.PID, req.DBStorage, v)
	if err != nil {
		return nil, "", err
	}

	out := make(map[string][]byte, len(km))
	rejected := 0
	for rel, k := range km {
		if v.CheckOne(rel, k) {
			out[rel] = k
			continue
		}
		rejected++
	}
	note := fmt.Sprintf("候选=%d 通过=%d 拒绝=%d 全库=%d", len(km), len(out), rejected, v.total())
	return out, note, nil
}

// fromDLLImage 3.x：扫描 WeChatWin.dll 映像。
func fromDLLImage(req Request, v *validator) (map[string][]byte, string, error) {
	if req.DllBaseAddr == 0 || req.DllBaseSize == 0 {
		return nil, "未取得 WeChatWin.dll 基址（可能不是 3.x 进程）", nil
	}
	k, note, err := scanDLLImageKey(req)
	if err != nil {
		return nil, note, err
	}
	if k == nil {
		return nil, "DLL 映像未命中（该版本可能已改用堆内 key）", nil
	}
	if len(v.Match(k)) == 0 {
		return nil, "DLL 策略产出 key 未通过校验", nil
	}
	return map[string][]byte{V3Rel: k}, "DLL 映像命中 1 个候选", nil
}

// fromRawScan 全内存扫描 {ptr,len=0x20} 结构，逐候选过校验。
func fromRawScan(req Request, v *validator) (map[string][]byte, string, error) {
	limit := 30000 // 4.x 校验极便宜，可以放多一些
	if !req.IsV4 {
		limit = 4000 // 3.x 每个候选要跑 64000 轮 PBKDF2，必须限量
	}

	cands, stats, err := collectKeyCandidates(req.PID, req.Is64Bits, limit)
	if err != nil {
		return nil, "", err
	}
	if len(cands) == 0 {
		return nil, stats + " 候选=0", nil
	}

	out := map[string][]byte{}

	if req.IsV4 {
		for _, k := range cands {
			for _, rel := range v.Match(k) {
				out[rel] = k
			}
			if v.pending() == 0 {
				break
			}
		}
		return out, fmt.Sprintf("%s 候选=%d 通过=%d/%d", stats, len(cands), len(out), v.total()), nil
	}

	// 3.x：PBKDF2 昂贵，必须并发且命中即停。
	var (
		mu    sync.Mutex
		wg    sync.WaitGroup
		found []byte
	)
	jobs := make(chan []byte)
	workers := runtime.NumCPU()
	if workers < 2 {
		workers = 2
	}
	if workers > 8 {
		workers = 8
	}

	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for k := range jobs {
				mu.Lock()
				stop := found != nil
				mu.Unlock()
				if stop {
					continue
				}
				if len(v.Match(k)) == 0 {
					continue
				}
				mu.Lock()
				if found == nil {
					found = k
				}
				mu.Unlock()
			}
		}()
	}

	for _, k := range cands {
		mu.Lock()
		stop := found != nil
		mu.Unlock()
		if stop {
			break
		}
		jobs <- k
	}
	close(jobs)
	wg.Wait()

	if found != nil {
		out[V3Rel] = found
	}
	return out, fmt.Sprintf("%s 候选=%d 命中=%d", stats, len(cands), len(out)), nil
}

func hexKey(k []byte) string { return hex.EncodeToString(k) }
