//go:build windows

package wechat

import (
	"context"
	"database/sql"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/chenz/chat-analyze/internal/model"
	"github.com/chenz/chat-analyze/internal/source"
)

// VoiceProbeReport 是一次「语音库探针」的结果。
//
// 存在的意义：不同微信小版本的 VoiceInfo 列名、是否保存语音转写差异很大，
// 公开资料互相矛盾。导出前先让用户在自己的真实数据上跑一次，用事实决定
// 后续实现走哪条分支，而不是把猜测写进代码。
type VoiceProbeReport struct {
	Account     string          `json:"account"`
	AppVersion  string          `json:"appVersion,omitempty"`
	MediaDBs    []VoiceDBProbe  `json:"mediaDbs"`
	MessageDBs  []VoiceDBProbe  `json:"messageDbs"`
	TransTables []VoiceTableHit `json:"transTables,omitempty"`
	// Notes 是探针给出的结论（例如「没有发现转写列」），避免用户自己解读列名。
	Notes []string `json:"notes,omitempty"`
}

// VoiceDBProbe 描述一个库文件的探测结果。
type VoiceDBProbe struct {
	Path   string   `json:"path"` // 相对 db_storage 的 POSIX 路径
	Tables []string `json:"tables,omitempty"`
	// VoiceTable 是判定为「语音表」的表名（VoiceInfo 优先，其次含 voice_data 列的表）。
	VoiceTable string   `json:"voiceTable,omitempty"`
	Columns    []string `json:"columns,omitempty"`
	Rows       int64    `json:"rows"`
	// TranscriptColumns 是疑似「语音转文字」的列（名字含 text/trans/content）。
	TranscriptColumns []string           `json:"transcriptColumns,omitempty"`
	Samples           []VoiceSampleProbe `json:"samples,omitempty"`
}

// VoiceSampleProbe 是一条语音行的元数据抽样；只含长度与头部 hex，绝不含音频内容。
type VoiceSampleProbe struct {
	SvrID      string `json:"svrId,omitempty"`
	LocalID    string `json:"localId,omitempty"`
	ChatNameID string `json:"chatNameId,omitempty"`
	CreateTime string `json:"createTime,omitempty"`
	DataIndex  string `json:"dataIndex,omitempty"`
	DataBytes  int64  `json:"dataBytes"`
	HeadHex    string `json:"headHex,omitempty"`
}

// VoiceTableHit 是其他库里名字含 voice/trans/text 的表。
type VoiceTableHit struct {
	Path    string   `json:"path"`
	Table   string   `json:"table"`
	Columns []string `json:"columns"`
}

// ProbeVoice 解密账号数据库并打印语音相关的表结构。
//
// 仅支持 4.x：3.x 的语音在 MediaMSG*.db 的 Media 表，导出时已直接转 MP3，
// 不存在「找不到音频」的问题，探针只用来回答 4.x 的字段不确定性。
func (s *Source) ProbeVoice(ctx context.Context, acc model.Account, p source.ProgressFunc) (*VoiceProbeReport, error) {
	if p == nil {
		p = source.Nop
	}
	if !isV4Dir(acc.DataDir) {
		return nil, fmt.Errorf("语音探针只支持微信 4.x（3.x 语音在导出时已转 MP3）")
	}

	p(model.Progress{Phase: "keys", Message: "正在提取数据库密钥"})
	keys, err := s.resolveKeys(ctx, acc, true)
	if err != nil {
		return nil, err
	}

	p(model.Progress{Phase: "decrypt", Message: "正在解密数据库（与导出一致，可能需要一会儿）"})
	workDir, cleanup, err := s.prepareDecrypted(acc, keys, true, p)
	if err != nil {
		return nil, err
	}
	defer cleanup()

	report := &VoiceProbeReport{Account: acc.ID, AppVersion: acc.Version}
	dbRoot := filepath.Join(workDir, "db_storage")
	if err := collectProbe(ctx, dbRoot, report); err != nil {
		return nil, err
	}
	report.Notes = probeNotes(report)
	return report, nil
}

// openProbeDB 只读打开一个已解密的库；与 v4 包保持一致的单连接池设置。
func openProbeDB(path string) (*sql.DB, error) {
	db, err := sql.Open("sqlite3", path+"?mode=ro&_busy_timeout=5000")
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(1)
	return db, nil
}

func collectProbe(ctx context.Context, dbRoot string, report *VoiceProbeReport) error {
	return filepath.Walk(dbRoot, func(path string, info os.FileInfo, err error) error {
		if err != nil || info == nil || info.IsDir() {
			return nil
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		if !strings.HasSuffix(strings.ToLower(info.Name()), ".db") {
			return nil
		}
		rel, relErr := filepath.Rel(dbRoot, path)
		if relErr != nil {
			return nil
		}
		rel = filepath.ToSlash(rel)

		db, openErr := openProbeDB(path)
		if openErr != nil {
			return nil
		}
		defer db.Close()

		tables, tblErr := listTables(db)
		if tblErr != nil {
			return nil
		}
		base := strings.ToLower(filepath.Base(rel))
		switch {
		case strings.HasPrefix(base, "media"):
			report.MediaDBs = append(report.MediaDBs, probeVoiceDB(db, rel, tables))
		case strings.HasPrefix(base, "message_"):
			report.MessageDBs = append(report.MessageDBs, probeMessageDB(db, rel, tables))
		default:
			report.TransTables = append(report.TransTables, probeTransTables(db, rel, tables)...)
		}
		return nil
	})
}

// probeVoiceDB 检查一个 media 分片：找出语音表、列、行数与 3 条抽样。
func probeVoiceDB(db *sql.DB, rel string, tables []string) VoiceDBProbe {
	out := VoiceDBProbe{Path: rel, Tables: tables}

	table := findVoiceTable(db, tables)
	if table == "" {
		return out
	}
	out.VoiceTable = table
	cols, err := tableColumns(db, table)
	if err != nil {
		return out
	}
	out.Columns = cols
	out.TranscriptColumns = transcriptColumns(cols)

	if err := db.QueryRow(fmt.Sprintf(`select count(*) from %s;`, quoteIdent(table))).Scan(&out.Rows); err != nil {
		out.Rows = 0
	}
	out.Samples = probeVoiceSamples(db, table, cols, 3)
	return out
}

// probeMessageDB 检查消息分片里是否留有「转写/展示内容」这类附加列。
func probeMessageDB(db *sql.DB, rel string, tables []string) VoiceDBProbe {
	out := VoiceDBProbe{Path: rel, Tables: tables}

	// 只检查消息表；每个联系人一张 Msg_<md5>，列结构相同，扫到 200 张足够下结论。
	checked := 0
	seen := map[string]bool{}
	for _, t := range tables {
		if !strings.HasPrefix(strings.ToLower(t), "msg_") {
			continue
		}
		if checked >= 200 {
			break
		}
		checked++
		cols, err := tableColumns(db, t)
		if err != nil {
			continue
		}
		for _, c := range transcriptColumns(cols) {
			if !seen[c] {
				seen[c] = true
				out.TranscriptColumns = append(out.TranscriptColumns, c)
			}
		}
	}
	sort.Strings(out.TranscriptColumns)
	return out
}

// probeTransTables 找出其他库里疑似保存转写文本的表（如手机端的 VoiceTransText）。
func probeTransTables(db *sql.DB, rel string, tables []string) []VoiceTableHit {
	var out []VoiceTableHit
	for _, t := range tables {
		lt := strings.ToLower(t)
		if !strings.Contains(lt, "voice") && !strings.Contains(lt, "trans") && !strings.Contains(lt, "tts") {
			continue
		}
		cols, err := tableColumns(db, t)
		if err != nil {
			continue
		}
		out = append(out, VoiceTableHit{Path: rel, Table: t, Columns: cols})
	}
	return out
}

// findVoiceTable 优先按表名 VoiceInfo 认，其次找含 voice_data 列的表。
func findVoiceTable(db *sql.DB, tables []string) string {
	for _, t := range tables {
		if strings.EqualFold(t, "VoiceInfo") {
			return t
		}
	}
	for _, t := range tables {
		cols, err := tableColumns(db, t)
		if err != nil {
			continue
		}
		for _, c := range cols {
			if strings.EqualFold(c, "voice_data") {
				return t
			}
		}
	}
	return ""
}

// probeVoiceSamples 取若干行的元数据，voice_data 只读长度与前 4 字节 hex。
func probeVoiceSamples(db *sql.DB, table string, cols []string, limit int) []VoiceSampleProbe {
	present := make(map[string]bool, len(cols))
	for _, c := range cols {
		present[strings.ToLower(c)] = true
	}
	// 列名映射：结果字段 ← 候选列名（大小写不敏感，按首个命中取）。
	fields := []struct {
		want  string
		names []string
	}{
		{"svrId", []string{"svr_id", "svrid", "msg_svr_id"}},
		{"localId", []string{"local_id", "localid"}},
		{"chatNameId", []string{"chat_name_id", "chatname_id", "talker_id"}},
		{"createTime", []string{"create_time", "createtime"}},
		{"dataIndex", []string{"data_index", "dataindex"}},
	}
	picked := make([]string, len(fields)) // 实际列名；空表示该库没有此列
	for i, f := range fields {
		for _, n := range f.names {
			if present[n] {
				picked[i] = n
				break
			}
		}
	}
	if !present["voice_data"] {
		return nil
	}

	selects := make([]string, 0, len(fields)+2)
	for _, col := range picked {
		if col == "" {
			selects = append(selects, "''")
			continue
		}
		selects = append(selects, "ifnull(cast("+quoteIdent(col)+" as text),'')")
	}
	selects = append(selects,
		"ifnull(length(voice_data),0)",
		"ifnull(hex(substr(voice_data,1,4)),'')",
	)

	rows, err := db.Query(fmt.Sprintf(
		`select %s from %s limit %d;`, strings.Join(selects, ","), quoteIdent(table), limit))
	if err != nil {
		return nil
	}
	defer rows.Close()

	var out []VoiceSampleProbe
	for rows.Next() {
		var vars [5]string
		var size int64
		var head string
		if err := rows.Scan(&vars[0], &vars[1], &vars[2], &vars[3], &vars[4], &size, &head); err != nil {
			continue
		}
		out = append(out, VoiceSampleProbe{
			SvrID: vars[0], LocalID: vars[1], ChatNameID: vars[2],
			CreateTime: vars[3], DataIndex: vars[4], DataBytes: size, HeadHex: head,
		})
	}
	if err := rows.Err(); err != nil {
		return out
	}
	return out
}

// listTables 返回库内全部表名（已排序，保证多次运行输出一致）。
func listTables(db *sql.DB) ([]string, error) {
	rows, err := db.Query(`select name from sqlite_master where type='table' and name not like 'sqlite_%';`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var out []string
	for rows.Next() {
		var name string
		if err := rows.Scan(&name); err == nil && name != "" {
			out = append(out, name)
		}
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	sort.Strings(out)
	return out, nil
}

// tableColumns 返回表的所有列名（PRAGMA 不能在 caller 里复用 rows，故独立成函数）。
func tableColumns(db *sql.DB, table string) ([]string, error) {
	rows, err := db.Query(fmt.Sprintf(`pragma table_info(%s);`, quoteIdent(table)))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	cols, scanErr := scanColumnNames(rows)
	if scanErr != nil {
		return nil, scanErr
	}
	if len(cols) == 0 {
		return nil, fmt.Errorf("表 %s 没有列", table)
	}
	return cols, nil
}

func scanColumnNames(rows *sql.Rows) ([]string, error) {
	var out []string
	for rows.Next() {
		var (
			cid     int
			name    string
			ctype   string
			notnull int
			dflt    sql.NullString
			pk      int
		)
		if err := rows.Scan(&cid, &name, &ctype, &notnull, &dflt, &pk); err != nil {
			return nil, err
		}
		out = append(out, name)
	}
	return out, rows.Err()
}

// transcriptColumns 从列名里挑出疑似「语音转文字」的列。
//
// 名字含 text/trans/content 的列都算候选；voice_data、create_time 这类
// 明显是音频或时间的列排除在外。真正的结论由探针输出交给用户确认。
func transcriptColumns(cols []string) []string {
	var out []string
	for _, c := range cols {
		lc := strings.ToLower(c)
		if lc == "voice_data" {
			continue
		}
		if strings.Contains(lc, "text") || strings.Contains(lc, "trans") || strings.Contains(lc, "content") {
			out = append(out, c)
		}
	}
	return out
}

// probeNotes 把探测结果翻译成人能读的结论。
func probeNotes(r *VoiceProbeReport) []string {
	var notes []string
	if len(r.MediaDBs) == 0 {
		notes = append(notes, "没有找到 message/media_*.db：该版本可能没有本地语音库，或语音只在手机端。")
		return notes
	}

	var hasVoice bool
	var sampleBytes int64
	var headHex string
	for _, db := range r.MediaDBs {
		if db.VoiceTable != "" {
			hasVoice = true
			if len(db.Samples) > 0 {
				sampleBytes = db.Samples[0].DataBytes
				headHex = db.Samples[0].HeadHex
			}
			if len(db.TranscriptColumns) > 0 {
				notes = append(notes,
					fmt.Sprintf("%s 的 %s 里有疑似转写列：%s。导出会原样带上这些文本。",
						db.Path, db.VoiceTable, strings.Join(db.TranscriptColumns, ", ")))
			}
		}
	}
	if !hasVoice {
		notes = append(notes, "media 库里没有 VoiceInfo（或含 voice_data 列的表）：4.x 语音可能不在这个位置。")
		return notes
	}
	if sampleBytes > 0 {
		notes = append(notes, fmt.Sprintf("抽样语音长度 %d 字节，前 4 字节 hex=%s（正常应为 02… 或 53494c4b）。",
			sampleBytes, headHex))
	}

	// 消息分片里若有转写列，说明「语音转文字」可能随消息一起落库。
	transCols := map[string]bool{}
	for _, db := range r.MessageDBs {
		for _, c := range db.TranscriptColumns {
			transCols[c] = true
		}
	}
	if len(transCols) > 0 {
		names := make([]string, 0, len(transCols))
		for c := range transCols {
			names = append(names, c)
		}
		sort.Strings(names)
		notes = append(notes, "消息表里存在疑似转写列："+strings.Join(names, ", ")+
			"（需要看实际有没有数据，导出时只在非空时携带）。")
	} else {
		notes = append(notes, "消息表里没有 text/trans/content 类附加列：PC 端大概率不保存微信的「语音转文字」结果。")
	}

	if len(r.TransTables) > 0 {
		var names []string
		for _, t := range r.TransTables {
			names = append(names, t.Path+" / "+t.Table)
		}
		notes = append(notes, "其他库里发现语音/转写表："+strings.Join(names, "；")+"。")
	} else {
		notes = append(notes, "其他库里没有 VoiceTransText 之类的转写表。")
	}
	return notes
}

// quoteIdent 转义 SQLite 标识符（表名/列名来自库自身，仍按规矩转义）。
func quoteIdent(s string) string {
	return `"` + strings.ReplaceAll(s, `"`, `""`) + `"`
}
