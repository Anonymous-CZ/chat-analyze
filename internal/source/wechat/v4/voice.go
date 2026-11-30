package v4

import (
	"database/sql"
	"errors"
	"fmt"
	"strconv"
	"strings"

	"github.com/chenz/chat-analyze/internal/model"
)

// 4.x 的语音本体不在文件系统里，而是以 BLOB 存在解密后的
// db_storage/message/media_*.db 的 VoiceInfo 表（部分版本表名/列名略有差异）。
//
// 本文件只负责「消息 → 语音行 → 原始 SILK 字节」的定位，不接触转码；
// 转 MP3 由 media 层完成，保持与 3.x 一致的分层。

// voiceRef 定位一条语音在某个 media 分片中的位置。
//
// 字段刻意保持轻量：语音可达数万条，索引里绝不缓存 voice_data 字节。
type voiceRef struct {
	db      *sql.DB
	table   string
	textCol string // 疑似转写列名，空表示该版本没有
	mode    voiceRefMode

	rowID int64 // mode == refByRowID

	chat     string // chat_name_id 的原始值（用于退化查询）
	localID  int64
	createAt int64

	chatCol   string
	localCol  string
	createCol string
}

type voiceRefMode uint8

const (
	refByRowID voiceRefMode = iota
	refByKeys
)

// VoiceBytes 返回一条语音的原始 SILK 字节与（可选的）微信转写文本。
//
// 关联顺序：svr_id 精确匹配 → 同会话同秒唯一命中 → local_id 兜底。
// 有歧义时宁可返回「未找到」，也不猜一条音频挂到别的消息上。
func (r *Reader) VoiceBytes(m model.Message) ([]byte, string, error) {
	r.voiceOnce.Do(r.buildVoiceIndex)

	ref, ok := r.lookupVoice(m)
	if !ok {
		return nil, "", fmt.Errorf("未找到语音（微信可能未缓存该条语音）")
	}
	return ref.fetch()
}

func (r *Reader) lookupVoice(m model.Message) (voiceRef, bool) {
	// 1) svr_id 是最可靠的键：消息的 server_id 与 VoiceInfo.svr_id 来自同一序列。
	if svr, err := strconv.ParseInt(m.Extra["wechat:serverId"], 10, 64); err == nil && svr > 0 {
		if ref, ok := r.voiceBySvr[svr]; ok {
			return ref, true
		}
	}

	hash := sessionHash(m.SessionID)
	createAt, _ := strconv.ParseInt(m.Extra["wechat:createTime"], 10, 64)
	localID, _ := strconv.ParseInt(m.Extra["wechat:localId"], 10, 64)

	// 2) 同会话同一秒：唯一命中才采信；多条时用 local_id 消歧，仍歧义就放弃。
	if createAt > 0 {
		if list := r.voiceByTime[timeKey(hash, createAt)]; len(list) > 0 {
			if len(list) == 1 {
				return list[0], true
			}
			var hit []voiceRef
			for _, ref := range list {
				if ref.localID == localID {
					hit = append(hit, ref)
				}
			}
			if len(hit) == 1 {
				return hit[0], true
			}
			return voiceRef{}, false
		}
	}

	// 3) 老结构（没有 svr_id / create_time）才回退 local_id 精确匹配。
	if localID > 0 {
		if ref, ok := r.voiceByLocal[localKey(hash, localID)]; ok {
			return ref, true
		}
	}
	return voiceRef{}, false
}

// buildVoiceIndex 扫一遍全部 media 分片，建立三张轻量索引。
//
// 只在第一次用到语音时执行（sync.Once），之后索引只读，可被多个 worker 并发查询。
func (r *Reader) buildVoiceIndex() {
	bySvr := map[int64]voiceRef{}
	byLocal := map[string]voiceRef{}
	byTime := map[string][]voiceRef{}

	for _, shard := range r.mediaShards {
		rows, chatNames := buildVoiceShard(shard.db)
		for _, row := range rows {
			ref := row.ref
			if row.svrID > 0 {
				if _, dup := bySvr[row.svrID]; !dup {
					bySvr[row.svrID] = ref
				}
			}
			// chat_name_id 只在该库的 Name2Id 里能翻译成用户名；翻译不了就只能靠 svr_id。
			name, ok := chatNames[row.chatID]
			if !ok {
				continue
			}
			hash := sessionHash(name)
			lk := localKey(hash, ref.localID)
			if _, dup := byLocal[lk]; !dup {
				byLocal[lk] = ref
			}
			if ref.createAt > 0 {
				tk := timeKey(hash, ref.createAt)
				byTime[tk] = append(byTime[tk], ref)
			}
		}
	}

	r.voiceBySvr = bySvr
	r.voiceByLocal = byLocal
	r.voiceByTime = byTime
}

// voiceRow 是扫描期使用的中间结构：ref 用于后续取值，svrID/chatID 用于建索引。
type voiceRow struct {
	ref    voiceRef
	svrID  int64
	chatID int64
}

// buildVoiceShard 读取一个 media 分片：确认语音表、列，然后只取定位元数据。
func buildVoiceShard(db *sql.DB) ([]voiceRow, map[int64]string) {
	tables, err := queryTableNames(db)
	if err != nil {
		return nil, nil
	}
	table := findVoiceTable(db, tables)
	if table == "" {
		return nil, nil
	}
	cols, err := queryTableColumns(db, table)
	if err != nil {
		return nil, nil
	}
	colSet := make(map[string]bool, len(cols))
	for _, c := range cols {
		colSet[strings.ToLower(c)] = true
	}
	if !colSet["voice_data"] {
		return nil, nil
	}

	textCol := pickTranscriptColumn(cols)
	svrCol := pickColumn(colSet, "svr_id", "svrid", "msg_svr_id", "server_id")
	rowIDOK := tableHasRowID(db, table)

	// SELECT 的列顺序固定，缺失列用常量补齐，Scan 处无需分支。
	selects := []string{"0", "''", "0", "0", "0"}
	if rowIDOK {
		selects[0] = "rowid"
	}
	chatCol := pickColumn(colSet, "chat_name_id", "chatname_id", "talker_id")
	localCol := pickColumn(colSet, "local_id", "localid")
	createCol := pickColumn(colSet, "create_time", "createtime")
	if chatCol != "" {
		selects[1] = "ifnull(cast(" + quoteIdent(chatCol) + " as text),'')"
	}
	if localCol != "" {
		selects[2] = "ifnull(" + quoteIdent(localCol) + ",0)"
	}
	if createCol != "" {
		selects[3] = "ifnull(" + quoteIdent(createCol) + ",0)"
	}
	if svrCol != "" {
		selects[4] = "ifnull(" + quoteIdent(svrCol) + ",0)"
	}

	rows, err := db.Query(fmt.Sprintf(`select %s from %s;`,
		strings.Join(selects, ","), quoteIdent(table)))
	if err != nil {
		return nil, nil
	}
	var out []voiceRow
	for rows.Next() {
		var (
			rowID    int64
			chat     string
			localID  int64
			createAt int64
			svrID    int64
		)
		if err := rows.Scan(&rowID, &chat, &localID, &createAt, &svrID); err != nil {
			continue
		}
		ref := voiceRef{
			db: db, table: table, textCol: textCol,
			rowID: rowID, chat: chat, localID: localID, createAt: createAt,
			chatCol: chatCol, localCol: localCol, createCol: createCol,
		}
		if !rowIDOK {
			ref.mode = refByKeys
		}
		chatID, _ := strconv.ParseInt(chat, 10, 64)
		out = append(out, voiceRow{ref: ref, svrID: svrID, chatID: chatID})
	}
	rowErr := rows.Err()
	// 必须显式关闭：media 库也是单连接池，Rows 未关就查 Name2Id 会直接死锁。
	//nolint:sqlclosecheck // 下一行的 loadName2Id 需要这条连接，不能 defer 到函数结束
	_ = rows.Close()
	if rowErr != nil {
		return out, nil
	}
	return out, loadName2Id(db)
}

// fetch 按主键取单条 voice_data 与转写文本。
func (ref voiceRef) fetch() ([]byte, string, error) {
	selects := "voice_data"
	if ref.textCol != "" {
		selects += ", " + quoteIdent(ref.textCol)
	}
	where, args := ref.where()
	if where == "" {
		return nil, "", fmt.Errorf("语音行缺少可用于定位的列")
	}

	var data []byte
	var text sql.NullString
	//nolint:gosec // 表名/列名来自库自身且经 quoteIdent 转义，值全部走占位符
	query := fmt.Sprintf(`select %s from %s where %s limit 1;`,
		selects, quoteIdent(ref.table), where)
	var err error
	if ref.textCol != "" {
		err = ref.db.QueryRow(query, args...).Scan(&data, &text)
	} else {
		err = ref.db.QueryRow(query, args...).Scan(&data)
	}
	if err != nil {
		return nil, "", err
	}
	if len(data) == 0 {
		return nil, "", fmt.Errorf("语音内容为空")
	}
	return data, strings.TrimSpace(text.String), nil
}

// where 生成单行定位条件；优先 rowid，退化为业务键。
func (ref voiceRef) where() (string, []any) {
	if ref.mode == refByRowID {
		return "rowid=?", []any{ref.rowID}
	}
	var conds []string
	var args []any
	if ref.chatCol != "" {
		conds = append(conds, "ifnull(cast("+quoteIdent(ref.chatCol)+" as text),'')=?")
		args = append(args, ref.chat)
	}
	if ref.localCol != "" {
		conds = append(conds, "ifnull("+quoteIdent(ref.localCol)+",0)=?")
		args = append(args, ref.localID)
	}
	if ref.createCol != "" {
		conds = append(conds, "ifnull("+quoteIdent(ref.createCol)+",0)=?")
		args = append(args, ref.createAt)
	}
	if len(conds) == 0 {
		return "", nil
	}
	return strings.Join(conds, " and "), args
}

// queryTableNames 返回库内表名。
func queryTableNames(db *sql.DB) ([]string, error) {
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
	return out, rows.Err()
}

// queryTableColumns 返回表的列名；PRAGMA 不能用参数占位，表名来自库自身并做转义。
func queryTableColumns(db *sql.DB, table string) ([]string, error) {
	rows, err := db.Query(fmt.Sprintf(`pragma table_info(%s);`, quoteIdent(table)))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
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

// findVoiceTable 优先按 VoiceInfo 认表，其次找含 voice_data 列的表。
func findVoiceTable(db *sql.DB, tables []string) string {
	for _, t := range tables {
		if strings.EqualFold(t, "VoiceInfo") {
			return t
		}
	}
	for _, t := range tables {
		cols, err := queryTableColumns(db, t)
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

// loadName2Id 读取该分片的 chat_name_id → 用户名映射（缺表时返回空）。
func loadName2Id(db *sql.DB) map[int64]string {
	out := map[int64]string{}
	rows, err := db.Query(`select rowid, ifnull(user_name,'') from Name2Id;`)
	if err != nil {
		return out
	}
	defer rows.Close()
	for rows.Next() {
		var id int64
		var name string
		if err := rows.Scan(&id, &name); err != nil {
			continue
		}
		if name != "" {
			out[id] = name
		}
	}
	if err := rows.Err(); err != nil {
		return out
	}
	return out
}

// tableHasRowID 判断表是否支持 rowid（WITHOUT ROWID 表会报错）。
func tableHasRowID(db *sql.DB, table string) bool {
	var id int64
	err := db.QueryRow(fmt.Sprintf(`select rowid from %s limit 1;`, quoteIdent(table))).Scan(&id)
	if err != nil {
		// 空表也支持 rowid：区分「没有行」与「没有 rowid」。
		return errors.Is(err, sql.ErrNoRows)
	}
	return true
}

// pickColumn 在列集合里按候选顺序找第一个存在的列（大小写不敏感）。
func pickColumn(cols map[string]bool, names ...string) string {
	for _, n := range names {
		if cols[n] {
			return n
		}
	}
	return ""
}

// pickTranscriptColumn 找疑似「微信转文字」结果的列。
//
// 已知 4.x 大多没有这一列；一旦某个版本存了，按候选名优先取，
// 未知命中也接受，但绝不把 voice_data 当文本。
func pickTranscriptColumn(cols []string) string {
	candidates := []string{"voice_text", "voice_trans_text", "trans_text", "transcript", "text"}
	lower := make(map[string]string, len(cols))
	for _, c := range cols {
		lower[strings.ToLower(c)] = c
	}
	for _, c := range candidates {
		if actual, ok := lower[c]; ok && !strings.EqualFold(actual, "voice_data") {
			return actual
		}
	}
	for _, c := range cols {
		lc := strings.ToLower(c)
		if lc == "voice_data" {
			continue
		}
		if strings.Contains(lc, "trans") || strings.Contains(lc, "text") {
			return c
		}
	}
	return ""
}

func localKey(chatHash string, localID int64) string {
	return chatHash + "|" + strconv.FormatInt(localID, 10)
}

func timeKey(chatHash string, createAt int64) string {
	return chatHash + "|" + strconv.FormatInt(createAt, 10)
}

// quoteIdent 转义 SQLite 标识符（表名/列名来自库自身，仍按规矩转义）。
func quoteIdent(s string) string {
	return `"` + strings.ReplaceAll(s, `"`, `""`) + `"`
}
