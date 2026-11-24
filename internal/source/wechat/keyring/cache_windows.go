//go:build windows

package keyring

// 密钥缓存落盘方式：DPAPI（CurrentUser + 固定 entropy）。
//
// 明文 key 等于整个聊天记录的钥匙，绝不能裸存。DPAPI 绑定当前 Windows 用户，
// 拷走文件到别的机器或别的账户都解不开，同时免去让用户自己保管口令。
//
// 缓存的价值不只是“快”：微信不在线、或新版本改了内存结构导致提取失败时，
// 上一次成功导出的 key 仍能把增量导出跑完，这是“稳定使用”的兜底。

import (
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/chenz/chat-analyze/internal/platform"
)

const cacheVersion = 1

// cacheEntropy 固定值：换掉会让历史缓存全部失效。
var cacheEntropy = []byte("chat-analyze/keys/v1")

type cacheFile struct {
	Version int    `json:"version"`
	Cipher  string `json:"cipher"`
	Data    string `json:"data"`
}

type cachePayload struct {
	Accounts map[string]cacheAccount `json:"accounts"`
}

type cacheAccount struct {
	IsV4    bool              `json:"isV4"`
	Version string            `json:"wechatVersion"`
	Updated string            `json:"updated"`
	Keys    map[string]string `json:"keys"`
}

// DefaultCachePath %LOCALAPPDATA%\chat-analyze\keys.dat
func DefaultCachePath() string {
	if dir, err := os.UserCacheDir(); err == nil && dir != "" {
		return filepath.Join(dir, "chat-analyze", "keys.dat")
	}
	return "keys.dat"
}

func (req Request) cacheFilePath() string {
	if p := strings.TrimSpace(req.CachePath); p != "" {
		return p
	}
	return DefaultCachePath()
}

func loadCachePayload(path string) (*cachePayload, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	var cf cacheFile
	if err := json.Unmarshal(raw, &cf); err != nil {
		return nil, fmt.Errorf("缓存文件损坏: %w", err)
	}
	if cf.Cipher != "dpapi" {
		return nil, fmt.Errorf("未知缓存格式 %q", cf.Cipher)
	}
	if cf.Version != cacheVersion {
		return nil, fmt.Errorf("缓存版本 %d 不受支持", cf.Version)
	}
	blob, err := base64.StdEncoding.DecodeString(cf.Data)
	if err != nil {
		return nil, err
	}
	plain, err := platform.Unprotect(blob, cacheEntropy)
	if err != nil {
		return nil, err
	}
	var p cachePayload
	if err := json.Unmarshal(plain, &p); err != nil {
		return nil, err
	}
	if p.Accounts == nil {
		p.Accounts = map[string]cacheAccount{}
	}
	return &p, nil
}

// fromCache 复用上次成功解出的 key（仍然逐库校验，库被重新加密会自然失效）。
func fromCache(req Request, v *validator) (map[string][]byte, string, error) {
	p, err := loadCachePayload(req.cacheFilePath())
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return nil, "无缓存（首次运行）", nil
		}
		return nil, "缓存不可读", err
	}
	acc, ok := p.Accounts[req.AccountName]
	if !ok {
		return nil, "该账号暂无缓存", nil
	}
	if acc.IsV4 != req.IsV4 {
		return nil, "缓存与当前微信大版本不符，已作废", nil
	}

	out := map[string][]byte{}
	for rel, h := range acc.Keys {
		k, err := ParseHexKey(h)
		if err != nil {
			continue
		}
		if !v.CheckOne(rel, k) {
			continue
		}
		if req.IsV4 {
			if realRel, _, ok := v.findPage(rel); ok {
				out[realRel] = k
			}
			continue
		}
		out[V3Rel] = k
	}
	return out, fmt.Sprintf("缓存=%d 有效=%d 更新于 %s", len(acc.Keys), len(out), acc.Updated), nil
}

func saveCache(req Request, resolved map[string][]byte) error {
	path := req.cacheFilePath()

	p, err := loadCachePayload(path)
	if err != nil {
		p = &cachePayload{Accounts: map[string]cacheAccount{}}
	}
	if p.Accounts == nil {
		p.Accounts = map[string]cacheAccount{}
	}

	acc := cacheAccount{
		IsV4:    req.IsV4,
		Version: req.Version,
		Updated: time.Now().Format("2006-01-02 15:04:05"),
		Keys:    make(map[string]string, len(resolved)),
	}
	for rel, k := range resolved {
		acc.Keys[rel] = hex.EncodeToString(k)
	}
	p.Accounts[req.AccountName] = acc

	plain, err := json.Marshal(p)
	if err != nil {
		return err
	}
	blob, err := platform.Protect(plain, cacheEntropy)
	if err != nil {
		return err
	}
	out, err := json.MarshalIndent(cacheFile{
		Version: cacheVersion,
		Cipher:  "dpapi",
		Data:    base64.StdEncoding.EncodeToString(blob),
	}, "", "  ")
	if err != nil {
		return err
	}

	if dir := filepath.Dir(path); dir != "" && dir != "." {
		if err := os.MkdirAll(dir, 0o700); err != nil {
			return err
		}
	}
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, out, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}
