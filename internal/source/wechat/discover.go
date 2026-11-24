//go:build windows

// Package wechat 是微信来源适配器：进程发现、密钥提取、解密、解析、导出归档。
//
// 3.x 与 4.x 的差异被收敛在两个实现里：
//
//	platform 发现进程 → 判断 WeChat.exe(3.x) / Weixin.exe(4.x)
//	keyring  取密钥（3.x 单 key，4.x 每库独立 key）
//	sqlcipher 页解密（参数不同，算法同构）
//	v3 / v4  读取已解密数据（表结构不同）
//	本包     统一编排：发现 → 取密钥 → 解密 → 读取 → 归档
package wechat

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/chenz/chat-analyze/internal/model"
	"github.com/chenz/chat-analyze/internal/platform"
	"github.com/chenz/chat-analyze/internal/source"
)

const (
	exeV3 = "WeChat.exe"
	exeV4 = "Weixin.exe"
	// 4.x 账号目录形如 wxid_xxx_95d8，判断用前缀。
	accountPrefix = "wxid_"
)

// Discover 列出本机可导出的微信账号。
//
// 三步：进程 → 打开的文件 → 数据目录。进程不在时退回扫描默认数据根，
// 这样「微信已退出但数据在盘上」也能导出（密钥走缓存或手工导入）。
func (s *Source) Discover(ctx context.Context, o source.DiscoverOptions) ([]model.Account, error) {
	var out []model.Account

	if p, ok := s.findV4Process(); ok {
		acc, err := s.buildV4Account(p)
		if err == nil {
			out = append(out, acc)
		}
	}
	for _, p := range platform.ListProcesses(exeV3) {
		acc, err := s.buildV3Account(p)
		if err == nil {
			out = append(out, acc)
		}
	}

	// 进程不可用时，扫描磁盘上的默认数据根。
	if len(out) == 0 {
		out = append(out, s.scanV4Roots()...)
		out = append(out, s.scanV3Roots()...)
	}

	if strings.TrimSpace(o.ManualPath) != "" {
		if acc, err := s.accountFromPath(o.ManualPath); err == nil {
			out = append(out, acc)
		} else {
			out = append(out, model.Account{
				Source: "wechat", ID: "manual", Available: false,
				Note: "手工路径无效：" + err.Error(),
			})
		}
	}
	return dedupeAccounts(out), nil
}

func dedupeAccounts(list []model.Account) []model.Account {
	seen := map[string]bool{}
	out := make([]model.Account, 0, len(list))
	for _, a := range list {
		if seen[a.Key()] {
			continue
		}
		seen[a.Key()] = true
		out = append(out, a)
	}
	return out
}

func (s *Source) findV4Process() (platform.Process, bool) {
	for _, p := range platform.ListProcesses(exeV4) {
		for _, f := range p.OpenFiles {
			if strings.Contains(strings.ToLower(f), `\db_storage\`) {
				return p, true
			}
		}
		// 进程在但没抓到句柄：只要账号目录存在就仍可尝试。
		if p.Version != "" {
			return p, true
		}
	}
	return platform.Process{}, false
}

func (s *Source) buildV4Account(p platform.Process) (model.Account, error) {
	dbStorage, account := locateV4Storage(p)
	if dbStorage == "" {
		dbStorage, account = locateV4StorageByDefault()
	}
	if dbStorage == "" {
		return model.Account{}, fmt.Errorf("未找到 4.x 数据目录（可能未登录）")
	}
	acc := model.Account{
		Source:      "wechat",
		ID:          account,
		DisplayName: account,
		DataDir:     filepath.Dir(dbStorage),
		ProcessID:   p.PID,
		Version:     p.Version,
		Detected:    time.Now(),
		Available:   true,
	}
	if v := platform.FileVersion(filepath.Join(filepath.Dir(dbStorage), "..")); v != "" {
		acc.Version = v
	}
	if m, ok := platform.FindModule(p.PID, "Weixin.dll"); ok && m.Version != "" {
		acc.Version = m.Version
	}
	return acc, nil
}

func locateV4Storage(p platform.Process) (dbStorage, account string) {
	for _, f := range p.OpenFiles {
		lower := strings.ToLower(f)
		idx := strings.Index(lower, `\db_storage\`)
		if idx < 0 {
			continue
		}
		dbStorage = f[:idx+len(`\db_storage`)]
		if st, err := os.Stat(dbStorage); err != nil || !st.IsDir() {
			continue
		}
		return dbStorage, filepath.Base(filepath.Dir(dbStorage))
	}
	return "", ""
}

func locateV4StorageByDefault() (dbStorage, account string) {
	for _, root := range platform.DefaultV4Roots() {
		entries, err := os.ReadDir(root)
		if err != nil {
			continue
		}
		for _, e := range entries {
			if !e.IsDir() || !strings.HasPrefix(e.Name(), accountPrefix) {
				continue
			}
			ds := filepath.Join(root, e.Name(), "db_storage")
			if st, err := os.Stat(ds); err == nil && st.IsDir() {
				return ds, e.Name()
			}
		}
	}
	return "", ""
}

func (s *Source) scanV4Roots() []model.Account {
	var out []model.Account
	for _, root := range platform.DefaultV4Roots() {
		entries, err := os.ReadDir(root)
		if err != nil {
			continue
		}
		for _, e := range entries {
			if !e.IsDir() || !strings.HasPrefix(e.Name(), accountPrefix) {
				continue
			}
			if st, err := os.Stat(filepath.Join(root, e.Name(), "db_storage")); err != nil || !st.IsDir() {
				continue
			}
			out = append(out, model.Account{
				Source: "wechat", ID: e.Name(), DisplayName: e.Name(),
				DataDir: filepath.Join(root, e.Name()), Available: true,
				Note: "微信未运行，密钥将尝试从缓存读取",
			})
		}
	}
	return out
}

func (s *Source) buildV3Account(p platform.Process) (model.Account, error) {
	var accountDir string
	for _, f := range p.OpenFiles {
		if !strings.HasSuffix(strings.ToLower(f), `\msg\media.db`) {
			continue
		}
		accountDir = filepath.Dir(filepath.Dir(f))
		break
	}
	if accountDir == "" {
		return model.Account{}, fmt.Errorf("未找到 3.x 数据目录（可能未登录）")
	}
	m, _ := platform.FindModule(p.PID, "WeChatWin.dll")
	return model.Account{
		Source:      "wechat",
		ID:          filepath.Base(accountDir),
		DisplayName: filepath.Base(accountDir),
		DataDir:     accountDir,
		ProcessID:   p.PID,
		Version:     m.Version,
		Detected:    time.Now(),
		Available:   true,
	}, nil
}

func (s *Source) scanV3Roots() []model.Account {
	var out []model.Account
	if home, err := os.UserHomeDir(); err == nil {
		base := filepath.Join(home, "Documents", "WeChat Files")
		if entries, e := os.ReadDir(base); e == nil {
			for _, en := range entries {
				if !en.IsDir() || !strings.HasPrefix(en.Name(), accountPrefix) {
					continue
				}
				dir := filepath.Join(base, en.Name())
				if st, err := os.Stat(filepath.Join(dir, "Msg")); err != nil || !st.IsDir() {
					continue
				}
				out = append(out, model.Account{
					Source: "wechat", ID: en.Name(), DisplayName: en.Name(),
					DataDir: dir, Available: true,
					Note: "微信未运行，密钥将尝试从缓存读取",
				})
			}
		}
	}
	return out
}

func (s *Source) accountFromPath(p string) (model.Account, error) {
	st, err := os.Stat(p)
	if err != nil || !st.IsDir() {
		return model.Account{}, fmt.Errorf("目录不存在: %s", p)
	}
	clean := filepath.Clean(p)
	if _, err := os.Stat(filepath.Join(clean, "db_storage")); err == nil {
		return model.Account{
			Source: "wechat", ID: filepath.Base(clean), DisplayName: filepath.Base(clean),
			DataDir: clean, Available: true,
		}, nil
	}
	if _, err := os.Stat(filepath.Join(clean, "Msg")); err == nil {
		return model.Account{
			Source: "wechat", ID: filepath.Base(clean), DisplayName: filepath.Base(clean),
			DataDir: clean, Available: true,
		}, nil
	}
	return model.Account{}, fmt.Errorf("既不是 4.x 也不是 3.x 账号目录")
}
