package dingtalk

import (
	"encoding/base64"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
)

// Info 是一次钉钉数据目录探测的结果。
type Info struct {
	DataDir  string // 形如 ...\DingTalk\1234567890_v3
	UID      string // 密钥推导用的数字 uid（不等于目录名）
	Version  int    // 2 或 3
	Salt     string // V3 salt（十六进制字符串）
	DBPath   string // 加密库路径
	NickName string
	// Note 记录不可用原因，直接展示给用户。
	Note string
}

var digitsRe = regexp.MustCompile(`\d{9,10}`)

// Discover 扫描本机钉钉数据目录。
//
// 查找顺序与源项目一致：环境变量优先，其次 %APPDATA% / %LOCALAPPDATA% / 用户目录，
// 在候选 base 下找 *_v2 / *_v3 目录，按「最近修改」排序，取最新的一个。
func Discover() (Info, error) {
	if dir := strings.TrimSpace(os.Getenv("DINGTALK_DATA_DIR")); dir != "" {
		return buildInfo(dir)
	}

	var bases []string
	if v := os.Getenv("APPDATA"); v != "" {
		bases = append(bases, filepath.Join(v, "DingTalk"))
	}
	if v := os.Getenv("LOCALAPPDATA"); v != "" {
		bases = append(bases, filepath.Join(v, "DingTalk"))
	}
	if v := os.Getenv("USERPROFILE"); v != "" {
		bases = append(bases, filepath.Join(v, "Documents", "DingTalk"))
	}

	type cand struct {
		dir   string
		mtime int64
		ver   int
	}
	var cands []cand
	for _, base := range bases {
		entries, err := os.ReadDir(base)
		if err != nil {
			continue
		}
		for _, e := range entries {
			if !e.IsDir() {
				continue
			}
			name := e.Name()
			if !strings.Contains(name, "_v2") && !strings.Contains(name, "_v3") {
				continue
			}
			dir := filepath.Join(base, name)
			if _, err := os.Stat(filepath.Join(dir, "DBFiles", "dingtalk.db")); err != nil {
				continue
			}
			ver := 2
			if strings.Contains(name, "_v3") {
				ver = 3
			}
			var mtime int64
			if st, err := os.Stat(filepath.Join(dir, "DBFiles", "dingtalk.db")); err == nil {
				mtime = st.ModTime().Unix()
			}
			cands = append(cands, cand{dir: dir, mtime: mtime, ver: ver})
		}
	}
	if len(cands) == 0 {
		return Info{}, fmt.Errorf("未找到钉钉数据目录（请先登录 PC 钉钉；或用 DINGTALK_DATA_DIR 指定）")
	}
	// 按最近使用排序：当前登录的账号最新。
	sort.Slice(cands, func(i, j int) bool {
		if cands[i].mtime != cands[j].mtime {
			return cands[i].mtime > cands[j].mtime
		}
		return cands[i].ver > cands[j].ver
	})
	return buildInfo(cands[0].dir)
}

func buildInfo(dir string) (Info, error) {
	dbPath := filepath.Join(dir, "DBFiles", "dingtalk.db")
	if _, err := os.Stat(dbPath); err != nil {
		return Info{}, fmt.Errorf("%s 下没有 DBFiles/dingtalk.db", dir)
	}
	info := Info{
		DataDir: dir,
		Version: 2,
		DBPath:  dbPath,
	}
	if strings.Contains(filepath.Base(dir), "_v3") {
		info.Version = 3
	}

	if info.Version == 3 {
		salt, err := readV3Salt(dir)
		if err != nil {
			info.Note = err.Error()
		}
		info.Salt = salt
	}

	uid := strings.TrimSpace(os.Getenv("DINGTALK_UID"))
	if uid == "" {
		uid = detectUID(dir, info)
	}
	info.UID = uid
	if uid == "" {
		info.Note = "无法确定数字 UID；请设置环境变量 DINGTALK_UID（9-10 位数字）"
	}
	return info, nil
}

// readV3Salt 读取 <dir>/user_config：base64 编码的 JSON，内含 salt 字段。
func readV3Salt(dir string) (string, error) {
	path := filepath.Join(dir, "user_config")
	raw, err := os.ReadFile(path)
	if err != nil {
		return "", fmt.Errorf("缺少 user_config，无法推导 V3 密钥")
	}
	decoded, err := base64.StdEncoding.DecodeString(strings.TrimSpace(string(raw)))
	if err != nil {
		return "", fmt.Errorf("user_config 不是有效的 base64")
	}
	var cfg struct {
		Salt string `json:"salt"`
	}
	if err := json.Unmarshal(decoded, &cfg); err != nil {
		return "", fmt.Errorf("user_config 解析失败")
	}
	if cfg.Salt == "" {
		return "", fmt.Errorf("user_config 里没有 salt 字段")
	}
	return cfg.Salt, nil
}

// detectUID 找用于密钥推导的数字 uid。
//
// 目录名里的数字不一定正确（V3 的 uid 与目录名无关），所以每个候选都要
// 通过「第一页解密后是否为 SQLite 头」的校验才会被采纳。
func detectUID(dir string, info Info) string {
	var candidates []string

	// 目录名里的 9-10 位数字（V2 常见）。
	for _, m := range digitsRe.FindAllString(filepath.Base(dir), -1) {
		candidates = append(candidates, m)
	}
	// user_config 里可能带 uid。
	if raw, err := os.ReadFile(filepath.Join(dir, "user_config")); err == nil {
		if decoded, err := base64.StdEncoding.DecodeString(strings.TrimSpace(string(raw))); err == nil {
			for _, key := range []string{"uid", "userId", "uin"} {
				var probe map[string]any
				if json.Unmarshal(decoded, &probe) != nil {
					continue
				}
				if v, ok := probe[key]; ok {
					s := fmt.Sprint(v)
					if f, err := strconv.ParseFloat(s, 64); err == nil {
						s = strconv.FormatInt(int64(f), 10)
					}
					candidates = append(candidates, s)
				}
			}
		}
	}

	seen := map[string]bool{}
	for _, uid := range candidates {
		if uid == "" || seen[uid] {
			continue
		}
		seen[uid] = true
		key, err := Key(uid, info.Version, info.Salt)
		if err != nil {
			continue
		}
		if VerifyKey(key, info.DBPath) {
			return uid
		}
	}
	return ""
}

// ResolveKey 探测并返回可用的密钥。
func ResolveKey(info Info) ([]byte, error) {
	if info.UID == "" {
		return nil, fmt.Errorf("缺少数字 UID，无法推导密钥")
	}
	key, err := Key(info.UID, info.Version, info.Salt)
	if err != nil {
		return nil, err
	}
	if !VerifyKey(key, info.DBPath) {
		return nil, fmt.Errorf("密钥校验失败：uid 或 salt 不正确（V%d）", info.Version)
	}
	return key, nil
}
