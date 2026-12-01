// Package sticker 维护「表情图片 → 语义标签」的映射。
//
// 设计要点（沿袭源项目，但结构简化）：
//  1. 映射不能放在索引里 —— 索引随时可删可重建，而人工核对过的标签是成果；
//  2. 以内容 md5 为主键：同一张图出自不同会话也只标一次；
//  3. 状态机 new → ai → reviewed / ignored，AI 结果只是候选，不覆盖人工结论。
package sticker

import (
	"crypto/md5"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	_ "github.com/mattn/go-sqlite3"
)

// 标注状态
const (
	StatusNew      = "new"
	StatusAI       = "ai"
	StatusReviewed = "reviewed"
	StatusIgnored  = "ignored"
)

// Item 是一张表情及其标注。
type Item struct {
	Key    string `json:"key"`
	Ext    string `json:"ext"`
	Bytes  int64  `json:"bytes"`
	Status string `json:"status"`

	Label string   `json:"label"`
	Tags  []string `json:"tags"`

	AILabel string   `json:"aiLabel"`
	AITags  []string `json:"aiTags"`
	AIConf  float64  `json:"aiConf"`
	AIModel string   `json:"aiModel"`
	AIAt    string   `json:"aiAt"`

	// Sources 记录这张图出现过哪些来源（微信/钉钉），便于排查。
	Sources   string `json:"sources"`
	Hits      int    `json:"hits"`
	UpdatedAt string `json:"updatedAt"`

	// 首次出现的位置：联合上下文打标时回查当时的聊天记录。
	SampleSource  string `json:"sampleSource,omitempty"`
	SampleAccount string `json:"sampleAccount,omitempty"`
	SampleSession string `json:"sampleSession,omitempty"`
	SampleAt      int64  `json:"sampleAt,omitempty"` // 毫秒时间戳
}

// Stats 是表情库概览。
type Stats struct {
	Total    int `json:"total"`
	New      int `json:"new"`
	AI       int `json:"ai"`
	Reviewed int `json:"reviewed"`
	Ignored  int `json:"ignored"`
	Hits     int `json:"hits"`
}

// Store 是表情库的持久层。
type Store struct {
	mu     sync.RWMutex
	db     *sql.DB
	dir    string
	imgDir string
}

// Open 打开（或创建）表情库。
func Open(dir string) (*Store, error) {
	if strings.TrimSpace(dir) == "" {
		dir = DefaultDir()
	}
	imgDir := filepath.Join(dir, "stickers")
	if err := os.MkdirAll(imgDir, 0o755); err != nil {
		return nil, fmt.Errorf("创建表情缓存目录失败: %w", err)
	}

	dbPath := filepath.Join(dir, "stickers.db")
	db, err := sql.Open("sqlite3", fmt.Sprintf("file:%s?_busy_timeout=5000&_journal_mode=WAL",
		filepath.ToSlash(dbPath)))
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(1)

	s := &Store{db: db, dir: dir, imgDir: imgDir}
	if err := s.migrate(); err != nil {
		db.Close()
		return nil, err
	}
	return s, nil
}

// DefaultDir 与配置、密钥缓存放在一起。
func DefaultDir() string {
	if d, err := os.UserCacheDir(); err == nil && d != "" {
		return filepath.Join(d, "chat-analyze")
	}
	return "."
}

// ImageDir 返回图片缓存目录。
func (s *Store) ImageDir() string { return s.imgDir }

// Close 关闭数据库。
func (s *Store) Close() error { return s.db.Close() }

func (s *Store) migrate() error {
	_, err := s.db.Exec(`
create table if not exists sticker (
  key        text primary key,
  ext        text not null,
  bytes      integer not null default 0,
  status     text not null default 'new',
  label      text not null default '',
  tags       text not null default '[]',
  ai_label   text not null default '',
  ai_tags    text not null default '[]',
  ai_conf    real not null default 0,
  ai_model   text not null default '',
  ai_at      text not null default '',
  sources    text not null default '',
  hits       integer not null default 1,
  updated_at text not null
);`)
	if err != nil {
		return err
	}

	// remote_url 让「消息里的 CDN 地址」能反查回本地缓存的表情图：
	// 聊天流里那些只有地址、没有本地文件的图片，就能直接显示成表情库里的那张。
	for _, ddl := range []string{
		`alter table sticker add column remote_url text not null default '';`,
		// 首次出现位置：给「联合上下文」打标回查聊天记录用。
		`alter table sticker add column sample_source text not null default '';`,
		`alter table sticker add column sample_account text not null default '';`,
		`alter table sticker add column sample_session text not null default '';`,
		`alter table sticker add column sample_at integer not null default 0;`,
	} {
		if _, err := s.db.Exec(ddl); err != nil {
			// 列已存在时 SQLite 会报错，忽略即可。
			if !strings.Contains(strings.ToLower(err.Error()), "duplicate column") {
				return err
			}
		}
	}
	if _, err := s.db.Exec(`create index if not exists idx_sticker_url on sticker(remote_url);`); err != nil {
		return err
	}
	return nil
}

// SetSample 记录这张表情第一次出现的位置（会话 + 时间）。
//
// 只写一次：sample_at 非 0 就不再覆盖，保证上下文来自真实首次出现处。
func (s *Store) SetSample(key, source, account, session string, at time.Time) error {
	if session == "" || at.IsZero() {
		return nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	_, err := s.db.Exec(`update sticker set sample_source=?, sample_account=?, sample_session=?, sample_at=?
		where key=? and sample_at=0;`, source, account, session, at.UnixMilli(), key)
	return err
}

// Save 把一张图存进缓存并入库。key 是内容 md5，重复出现只累加 hits。
//
// remoteURL 是该图的 CDN 地址（可为空）：存下来之后，聊天流里只有地址、
// 没有本地文件的图片就能反查到这里，显示成同一张图。
func (s *Store) Save(key, ext string, data []byte, source, remoteURL string) error {
	ext = normalizeExt(ext)
	name := key + ext
	path := filepath.Join(s.imgDir, name)

	if _, err := os.Stat(path); err != nil {
		if err := os.WriteFile(path, data, 0o644); err != nil {
			return err
		}
	}

	s.mu.Lock()
	defer s.mu.Unlock()

	now := time.Now().Format(time.RFC3339)
	_, err := s.db.Exec(`
insert into sticker(key, ext, bytes, sources, hits, remote_url, updated_at)
values(?,?,?,?,1,?,?)
on conflict(key) do update set
  hits = hits + 1,
  updated_at = excluded.updated_at,
  remote_url = case when ifnull(remote_url,'')='' then excluded.remote_url else remote_url end,
  sources = case
    when instr(sources, ?) > 0 then sources
    when sources = '' then ?
    else sources || ',' || ?
  end;`, key, ext, len(data), source, normalizeRemote(remoteURL), now, source, source, source)
	return err
}

// normalizeRemote 去掉签名参数：同一张图在不同消息里的查询串不一样。
func normalizeRemote(u string) string {
	u = strings.TrimSpace(u)
	if i := strings.IndexByte(u, '?'); i >= 0 {
		u = u[:i]
	}
	return u
}

// FindByRemoteURL 用 CDN 地址反查本地缓存的表情。
func (s *Store) FindByRemoteURL(u string) (Item, bool) {
	u = normalizeRemote(u)
	if u == "" {
		return Item{}, false
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	row := s.db.QueryRow(selectCols+` where remote_url = ? limit 1;`, u)
	it, err := scanItem(row)
	if err != nil {
		return Item{}, false
	}
	return it, true
}

// Get 按 key 取一条。
func (s *Store) Get(key string) (Item, bool) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	row := s.db.QueryRow(selectCols+` where key = ?;`, key)
	it, err := scanItem(row)
	if err != nil {
		return Item{}, false
	}
	return it, true
}

// OpenImage 打开缓存里的原图，同时返回扩展名（用于设置 Content-Type）。
func (s *Store) OpenImage(key string) (*os.File, string, int64, error) {
	it, ok := s.Get(key)
	if !ok {
		return nil, "", 0, fmt.Errorf("表情不存在")
	}
	path := filepath.Join(s.imgDir, it.Key+it.Ext)
	f, err := os.Open(path)
	if err != nil {
		return nil, "", 0, err
	}
	st, err := f.Stat()
	if err != nil {
		f.Close()
		return nil, "", 0, err
	}
	return f, it.Ext, st.Size(), nil
}

// List 按状态与引用次数筛选；status 为空 / all 表示全部，min/max 为 0 表示不限。
//
// 引用次数是区分「真表情」和「混进来的照片」最有效的维度：
// 群里反复使用的表情 hits 会明显更高，误收的方形照片通常只出现一次。
func (s *Store) List(status string, minHits, maxHits int, source string, limit int) ([]Item, Stats, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()

	if limit <= 0 || limit > 2000 {
		limit = 500
	}
	query := selectCols
	args := []any{}
	var conds []string
	if status != "" && status != "all" {
		conds = append(conds, `status = ?`)
		args = append(args, status)
	}
	if minHits > 0 {
		conds = append(conds, `hits >= ?`)
		args = append(args, minHits)
	}
	if maxHits > 0 {
		conds = append(conds, `hits <= ?`)
		args = append(args, maxHits)
	}
	if source != "" && source != "all" {
		// sources 是逗号分隔的多来源标记（wechat / dingtalk），用 instr 精确匹配。
		conds = append(conds, `instr(sources, ?) > 0`)
		args = append(args, source)
	}
	if len(conds) > 0 {
		query += ` where ` + strings.Join(conds, ` and `)
	}
	// 排序必须是「打标前后不变」的：以前用 (hits*10 + ai_conf) + updated_at，
	// 打标会同时改 ai_conf 与 updated_at，卡片当场就换位置，用户根本找不到刚标的那张。
	// 引用次数仍是最有效的区分维度，同分按 key 固定顺序，保证刷新、打标都不重排。
	query += ` order by hits desc, key asc limit ?;`
	args = append(args, limit)

	rows, err := s.db.Query(query, args...)
	if err != nil {
		return nil, Stats{}, err
	}
	defer rows.Close()

	out := make([]Item, 0, limit)
	for rows.Next() {
		it, err := scanItem(rows)
		if err != nil {
			return nil, Stats{}, err
		}
		out = append(out, it)
	}
	if err := rows.Err(); err != nil {
		return nil, Stats{}, err
	}

	stats, err := s.statsLocked()
	return out, stats, err
}

func (s *Store) statsLocked() (Stats, error) {
	var st Stats
	// 空表时 sum() 返回 NULL，必须用 ifnull 兜底，否则 Scan 到 int 会报错。
	err := s.db.QueryRow(`select
  count(*),
  ifnull(sum(status='new'),0), ifnull(sum(status='ai'),0),
  ifnull(sum(status='reviewed'),0), ifnull(sum(status='ignored'),0),
  ifnull(sum(hits),0) from sticker;`).
		Scan(&st.Total, &st.New, &st.AI, &st.Reviewed, &st.Ignored, &st.Hits)
	return st, err
}

// Stats 返回概览。
func (s *Store) Stats() (Stats, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.statsLocked()
}

// Update 人工保存标注（status 为空时只更新 label/tags 并置为 reviewed）。
func (s *Store) Update(key, label string, tags []string, status string) error {
	if status == "" {
		status = StatusReviewed
	}
	raw, _ := json.Marshal(tags)
	s.mu.Lock()
	defer s.mu.Unlock()
	_, err := s.db.Exec(`update sticker set label=?, tags=?, status=?, updated_at=? where key=?;`,
		label, string(raw), status, time.Now().Format(time.RFC3339), key)
	return err
}

// Bulk 批量改状态（采纳 / 忽略 / 重置）。
func (s *Store) Bulk(keys []string, action string) (int, error) {
	if len(keys) == 0 {
		return 0, nil
	}
	now := time.Now().Format(time.RFC3339)
	done := 0
	s.mu.Lock()
	defer s.mu.Unlock()

	tx, err := s.db.Begin()
	if err != nil {
		return 0, err
	}
	for _, key := range keys {
		var stmt string
		switch action {
		case "accept": // AI 结果转正
			stmt = `update sticker set label=ai_label, tags=ai_tags, status='reviewed', updated_at=? where key=?;`
		case "ignore":
			stmt = `update sticker set status='ignored', updated_at=? where key=?;`
		case "reset":
			stmt = `update sticker set status='new', label='', tags='[]', updated_at=? where key=?;`
		default:
			_ = tx.Rollback()
			return done, fmt.Errorf("未知操作: %s", action)
		}
		if _, err := tx.Exec(stmt, now, key); err != nil {
			_ = tx.Rollback()
			return done, err
		}
		done++
	}
	return done, tx.Commit()
}

// PendingForAI 取出可以送去打标的条目。
//
// status / minHits 与页面上的筛选一致：AI 只处理当前筛选结果，
// 避免明明只看「高引用」或「未标注」，却把整个库都重新打一遍。
// status 为 all / 空时取 new+ai（人工结论与已忽略的绝不覆盖）。
func (s *Store) PendingForAI(status string, minHits, maxHits int, source string, limit int) ([]Item, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	if limit <= 0 || limit > 500 {
		limit = 60
	}

	var conds []string
	var args []any
	switch status {
	case "", "all":
		conds = append(conds, `status in ('new','ai')`)
	case "new", "ai":
		conds = append(conds, `status = ?`)
		args = append(args, status)
	default:
		// reviewed / ignored 以及未知状态：没有可打标的条目。
		return nil, nil
	}
	if minHits > 0 {
		conds = append(conds, `hits >= ?`)
		args = append(args, minHits)
	}
	if maxHits > 0 {
		conds = append(conds, `hits <= ?`)
		args = append(args, maxHits)
	}
	if source != "" && source != "all" {
		conds = append(conds, `instr(sources, ?) > 0`)
		args = append(args, source)
	}
	args = append(args, limit)

	query := selectCols + ` where ` + strings.Join(conds, ` and `) +
		` order by hits desc, key asc limit ?;`
	rows, err := s.db.Query(query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Item
	for rows.Next() {
		it, err := scanItem(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, it)
	}
	return out, rows.Err()
}

// SaveAI 写入 AI 标注结果，状态置为 ai（仍需人工核对）。
func (s *Store) SaveAI(key, label string, tags []string, conf float64, model string) error {
	raw, _ := json.Marshal(tags)
	now := time.Now().Format(time.RFC3339)
	s.mu.Lock()
	defer s.mu.Unlock()
	_, err := s.db.Exec(`update sticker set ai_label=?, ai_tags=?, ai_conf=?, ai_model=?, ai_at=?,
		status=case when status='new' then 'ai' else status end, updated_at=? where key=?;`,
		label, string(raw), conf, model, now, now, key)
	return err
}

const selectCols = `select key, ext, bytes, status, label, tags,
	ai_label, ai_tags, ai_conf, ai_model, ai_at, sources, hits, updated_at,
	ifnull(sample_source,''), ifnull(sample_account,''), ifnull(sample_session,''), ifnull(sample_at,0)
	from sticker`

func scanItem(sc interface{ Scan(...any) error }) (Item, error) {
	var (
		it      Item
		tagsRaw string
		aiRaw   string
	)
	err := sc.Scan(&it.Key, &it.Ext, &it.Bytes, &it.Status, &it.Label, &tagsRaw,
		&it.AILabel, &aiRaw, &it.AIConf, &it.AIModel, &it.AIAt, &it.Sources, &it.Hits, &it.UpdatedAt,
		&it.SampleSource, &it.SampleAccount, &it.SampleSession, &it.SampleAt)
	if err != nil {
		return Item{}, err
	}
	_ = json.Unmarshal([]byte(tagsRaw), &it.Tags)
	_ = json.Unmarshal([]byte(aiRaw), &it.AITags)
	if it.Tags == nil {
		it.Tags = []string{}
	}
	if it.AITags == nil {
		it.AITags = []string{}
	}
	return it, nil
}

// HashKey 计算内容 md5，作为表情的稳定主键。
func HashKey(data []byte) string {
	sum := md5.Sum(data)
	return hex.EncodeToString(sum[:])
}

func normalizeExt(ext string) string {
	ext = strings.ToLower(strings.TrimSpace(ext))
	if ext == "" {
		return ".png"
	}
	if !strings.HasPrefix(ext, ".") {
		ext = "." + ext
	}
	switch ext {
	case ".png", ".jpg", ".jpeg", ".gif", ".webp", ".bmp":
		return ext
	case ".jfif":
		return ".jpg"
	default:
		return ".png"
	}
}
