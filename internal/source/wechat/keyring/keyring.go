//go:build windows

// Package keyring 负责微信数据库密钥的“多策略提取 + 校验 + 缓存”。
//
// 三条设计原则（与源项目一致，但实现了统一抽象）：
//  1. 唯一成功判据是「数据库第一页 HMAC 校验通过」，不依赖偏移/字符串命中这类软信号；
//  2. 策略按可靠性从高到低串行尝试，任一命中即停止，失败保留诊断记录；
//  3. 取不到 key 必须可诊断（哪一步、多少候选、为什么没过），而不是返回空字符串。
//
// 与源项目的差异：3.x 的 dll-image-scan 与 rawkey-scan 合并为同一套内存扫描器，
// 只按「是否已知 DLL 基址」决定扫描范围；不再有三份并存的取 key 代码。
package keyring

import (
	"encoding/hex"
	"errors"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/chenz/chat-analyze/internal/source/wechat/sqlcipher"
)

// ErrNotFound 所有策略均未解出可用密钥。
var ErrNotFound = errors.New("未能解出任何数据库密钥")

const (
	// KeySize 明文密钥长度：3.x 的 password / 4.x 的 enc_key 都是 32 字节。
	KeySize = sqlcipher.KeySize
	// V3Rel 3.x 全库共用一个密钥，用该键占位。
	V3Rel = "*"
)

// Request 描述一次密钥提取任务。
type Request struct {
	IsV4        bool
	PID         uint32
	AccountName string
	Version     string

	// DBStorage 4.x：<账号>\db_storage 目录。
	DBStorage string
	// AccountDir 3.x：<账号目录>（内含 Msg\Media.db）。
	AccountDir string

	Is64Bits    bool
	DllBaseAddr uintptr
	DllBaseSize uint32

	ManualKeyHex   string
	ManualKeysFile string

	UseCache  bool
	CachePath string

	// OnlyStrategy 只跑指定策略（诊断用）。
	OnlyStrategy string

	Log *log.Logger
}

// Diag 单条策略诊断记录。绝不包含密钥内容。
type Diag struct {
	Strategy string        `json:"strategy"`
	OK       bool          `json:"ok"`
	Keys     int           `json:"keys"`
	Elapsed  time.Duration `json:"elapsed"`
	Note     string        `json:"note"`
}

func (d Diag) String() string {
	state := "miss"
	if d.OK {
		state = "HIT "
	}
	return fmt.Sprintf("%-16s %s keys=%-3d %7.2fs  %s", d.Strategy, state, d.Keys, d.Elapsed.Seconds(), d.Note)
}

// Result 提取结果。
type Result struct {
	Keys   map[string][]byte // rel -> 32 字节 key；3.x 使用 V3Rel
	Source string
	Diag   []Diag
}

// LogResult 输出诊断信息（含 key 数量，绝不输出 key 内容）。
func (r *Result) LogResult(l *log.Logger) {
	if l == nil || r == nil {
		return
	}
	for _, d := range r.Diag {
		l.Println("key:", d.String())
	}
	if r.Source != "" {
		l.Printf("key: 由 %s 解出 %d 个库密钥", r.Source, len(r.Keys))
	}
}

type strategy struct {
	name string
	run  func() (map[string][]byte, string, error)
}

// Resolve 按策略链解出数据库密钥。
func Resolve(req Request) (*Result, error) {
	res := &Result{Keys: map[string][]byte{}}

	v, err := newValidator(req)
	if err != nil {
		return res, err
	}

	var strategies []strategy
	if strings.TrimSpace(req.ManualKeyHex) != "" || strings.TrimSpace(req.ManualKeysFile) != "" {
		strategies = append(strategies, strategy{"manual", func() (map[string][]byte, string, error) {
			return fromManual(req, v)
		}})
	}
	if req.UseCache {
		strategies = append(strategies, strategy{"cache", func() (map[string][]byte, string, error) {
			return fromCache(req, v)
		}})
	}

	if req.IsV4 {
		strategies = append(strategies,
			strategy{"cipher-config", func() (map[string][]byte, string, error) { return fromCipherConfig(req, v) }},
			strategy{"rawkey-scan", func() (map[string][]byte, string, error) { return fromRawScan(req, v) }},
		)
	} else {
		strategies = append(strategies,
			strategy{"dll-image-scan", func() (map[string][]byte, string, error) { return fromDLLImage(req, v) }},
			strategy{"rawkey-scan", func() (map[string][]byte, string, error) { return fromRawScan(req, v) }},
		)
	}

	for _, s := range strategies {
		if req.OnlyStrategy != "" && s.name != req.OnlyStrategy {
			continue
		}
		start := time.Now()
		ks, note, runErr := s.run()
		d := Diag{Strategy: s.name, Keys: len(ks), Elapsed: time.Since(start), Note: note}
		if runErr != nil {
			d.Note = runErr.Error()
		}
		if len(ks) > 0 {
			d.OK = true
			res.Keys = ks
			res.Source = s.name
		}
		res.Diag = append(res.Diag, d)
		if d.OK {
			break
		}
	}

	if len(res.Keys) == 0 {
		return res, ErrNotFound
	}

	if req.UseCache {
		if err := saveCache(req, res.Keys); err != nil && req.Log != nil {
			req.Log.Println("key: 写入密钥缓存失败:", err)
		}
	}
	return res, nil
}

// validator 以数据库第一页校验作为唯一判据。
type validator struct {
	isV4    bool
	variant sqlcipher.Variant
	pages   map[string][]byte // 4.x: 相对路径 -> page1；3.x: {"*": page1}
	saltIdx map[string]string // salt hex -> 相对路径

	mu       sync.Mutex
	resolved map[string]bool
}

func newValidator(req Request) (*validator, error) {
	v := &validator{isV4: req.IsV4, resolved: map[string]bool{}, saltIdx: map[string]string{}}

	if req.IsV4 {
		v.variant = sqlcipher.V4
		if strings.TrimSpace(req.DBStorage) == "" {
			return nil, errors.New("缺少 4.x db_storage 目录")
		}
		pages, err := LoadV4Pages(req.DBStorage)
		if err != nil {
			return nil, err
		}
		v.pages = pages
		for rel, p := range pages {
			if s := sqlcipher.SaltHex(p); s != "" {
				v.saltIdx[s] = rel
			}
		}
		return v, nil
	}

	v.variant = sqlcipher.V3
	media := filepath.Join(req.AccountDir, "Msg", "Media.db")
	page, err := sqlcipher.LoadPage(media)
	if err != nil {
		return nil, fmt.Errorf("读取 %s 失败（微信 3.x 未登录或数据未回盘）: %w", media, err)
	}
	v.pages = map[string][]byte{V3Rel: page}
	return v, nil
}

// findPage 兼容正反斜杠差异。
func (v *validator) findPage(rel string) (string, []byte, bool) {
	if p, ok := v.pages[rel]; ok {
		return rel, p, true
	}
	norm := filepath.FromSlash(rel)
	if p, ok := v.pages[norm]; ok {
		return norm, p, true
	}
	alt := filepath.ToSlash(norm)
	for k, p := range v.pages {
		if filepath.ToSlash(k) == alt {
			return k, p, true
		}
	}
	return "", nil, false
}

// CheckOne 校验「某个库 + 某个 key」这一确定组合。
func (v *validator) CheckOne(rel string, key []byte) bool {
	if len(key) != KeySize {
		return false
	}
	if v.isV4 {
		realRel, page, ok := v.findPage(rel)
		if !ok || !v.variant.CheckPage1(page, key) {
			return false
		}
		v.mu.Lock()
		v.resolved[realRel] = true
		v.mu.Unlock()
		return true
	}
	if rel != V3Rel && rel != "" {
		return false
	}
	v.mu.Lock()
	done := v.resolved[V3Rel]
	v.mu.Unlock()
	if done {
		return true
	}
	if !v.variant.CheckPage1(v.pages[V3Rel], key) {
		return false
	}
	v.mu.Lock()
	v.resolved[V3Rel] = true
	v.mu.Unlock()
	return true
}

// Match 拿一个候选 key 去试所有「尚未解出」的库，返回被它解开的库。
func (v *validator) Match(key []byte) []string {
	if len(key) != KeySize {
		return nil
	}
	if v.isV4 {
		var hits []string
		for rel, page := range v.pages {
			v.mu.Lock()
			done := v.resolved[rel]
			v.mu.Unlock()
			if done || !v.variant.CheckPage1(page, key) {
				continue
			}
			v.mu.Lock()
			v.resolved[rel] = true
			v.mu.Unlock()
			hits = append(hits, rel)
		}
		return hits
	}

	v.mu.Lock()
	done := v.resolved[V3Rel]
	v.mu.Unlock()
	if done || !v.variant.CheckPage1(v.pages[V3Rel], key) {
		return nil
	}
	v.mu.Lock()
	v.resolved[V3Rel] = true
	v.mu.Unlock()
	return []string{V3Rel}
}

// pending 还差多少个库没解出（用于扫描提前收敛）。
func (v *validator) pending() int {
	v.mu.Lock()
	defer v.mu.Unlock()
	if v.isV4 {
		return len(v.pages) - len(v.resolved)
	}
	if v.resolved[V3Rel] {
		return 0
	}
	return 1
}

func (v *validator) total() int {
	if v.isV4 {
		return len(v.pages)
	}
	return 1
}

// ResolvePage 用 salt 索引把 key 直接对到具体数据库，避免逐库试错。
func (v *validator) saltRel(saltHex string) (string, bool) {
	rel, ok := v.saltIdx[saltHex]
	return rel, ok
}

// fromManual 手工指定的 key / keys.txt。
func fromManual(req Request, v *validator) (map[string][]byte, string, error) {
	out := map[string][]byte{}
	candidates := 0

	if f := strings.TrimSpace(req.ManualKeysFile); f != "" {
		m, err := LoadKeyFile(f)
		if err != nil {
			return nil, "keys 文件解析失败", err
		}
		for rel, k := range m {
			candidates++
			if v.CheckOne(rel, k) {
				if v.isV4 {
					if realRel, _, ok := v.findPage(rel); ok {
						out[realRel] = k
					}
				} else {
					out[V3Rel] = k
				}
				continue
			}
			for _, hit := range v.Match(k) {
				out[hit] = k
			}
		}
	}

	if h := strings.TrimSpace(req.ManualKeyHex); h != "" {
		candidates++
		k, err := ParseHexKey(h)
		if err != nil {
			return out, "手工 key 非法", err
		}
		for _, hit := range v.Match(k) {
			out[hit] = k
		}
	}

	if len(out) == 0 {
		return nil, fmt.Sprintf("提供 %d 个候选，均未通过校验", candidates), nil
	}
	return out, fmt.Sprintf("提供 %d 个候选，命中 %d/%d 个库", candidates, len(out), v.total()), nil
}

// ParseHexKey 解析 32 字节 hex（容忍 0x 前缀、引号、空白）。
func ParseHexKey(s string) ([]byte, error) {
	s = strings.TrimSpace(s)
	s = strings.TrimPrefix(s, "0x")
	s = strings.TrimPrefix(s, "0X")
	s = strings.Trim(s, `"'`)
	b, err := hex.DecodeString(s)
	if err != nil {
		return nil, fmt.Errorf("hex 解析失败: %w", err)
	}
	if len(b) != KeySize {
		return nil, fmt.Errorf("key 长度 %d 字节，需要 %d", len(b), KeySize)
	}
	return b, nil
}

// LoadKeyFile 读取 "相对路径=hex" 形式的密钥映射文件。
func LoadKeyFile(path string) (map[string][]byte, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	out := map[string][]byte{}
	for i, line := range strings.Split(string(raw), "\n") {
		line = strings.TrimSpace(strings.TrimSuffix(line, "\r"))
		if line == "" || strings.HasPrefix(line, "#") || strings.HasPrefix(line, "//") {
			continue
		}
		parts := strings.SplitN(line, "=", 2)
		if len(parts) != 2 {
			return nil, fmt.Errorf("第 %d 行格式错误（需要 相对路径=hex）", i+1)
		}
		rel := strings.TrimSpace(parts[0])
		k, err := ParseHexKey(parts[1])
		if err != nil {
			return nil, fmt.Errorf("第 %d 行 %s: %w", i+1, rel, err)
		}
		out[rel] = k
	}
	if len(out) == 0 {
		return nil, fmt.Errorf("%s 中没有有效条目", path)
	}
	return out, nil
}

// LoadV4Pages 读取 db_storage 下所有 .db 的第一页，返回 相对路径 -> page1。
func LoadV4Pages(root string) (map[string][]byte, error) {
	out := map[string][]byte{}
	walkErr := filepath.Walk(root, func(p string, info os.FileInfo, err error) error {
		if err != nil || info == nil || info.IsDir() {
			return nil
		}
		if !strings.HasSuffix(strings.ToLower(info.Name()), ".db") {
			return nil
		}
		page, err := sqlcipher.LoadPage(p)
		if err != nil {
			return nil
		}
		rel, relErr := filepath.Rel(root, p)
		if relErr != nil {
			return nil
		}
		out[rel] = page
		return nil
	})
	if walkErr != nil {
		return nil, walkErr
	}
	if len(out) == 0 {
		return nil, fmt.Errorf("%s 下未找到 .db 文件（微信未登录或数据未回盘）", root)
	}
	return out, nil
}
