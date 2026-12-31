package dingtalk

import (
	"database/sql"
	"encoding/json"
	"fmt"
	"os"
	"path"
	"strings"
	"sync"
	"time"

	"github.com/chenz/chat-analyze/internal/model"
)

// Reader 读取已解密的钉钉数据库。
type Reader struct {
	db       *sql.DB
	account  string
	selfUID  string
	users    map[string]userRow
	usersMux sync.RWMutex

	tableOnce sync.Once
	tableMap  map[string]string // cid -> tbmsg_NNN
	tableErr  error
}

type userRow struct {
	Nick     string
	RealName string
	AvatarID string
}

// Open 打开解密后的 dingtalk.db。
func Open(dbPath, account, selfUID string) (*Reader, error) {
	if _, err := os.Stat(dbPath); err != nil {
		return nil, err
	}
	db, err := sql.Open("sqlite3", dbPath+"?mode=ro&_busy_timeout=5000")
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(1)
	r := &Reader{db: db, account: account, selfUID: selfUID, users: map[string]userRow{}}
	r.loadUsers()
	return r, nil
}

// Close 释放句柄。
func (r *Reader) Close() error { return r.db.Close() }

func (r *Reader) loadUsers() {
	rows, err := r.db.Query(`select ifnull(uid,''), ifnull(nick,''), ifnull(realName,''), ifnull(iconMediaId,'') from tbuser_profile_v2;`)
	if err != nil {
		return
	}
	defer rows.Close()
	r.usersMux.Lock()
	defer r.usersMux.Unlock()
	for rows.Next() {
		var uid, nick, real, avatar string
		if err := rows.Scan(&uid, &nick, &real, &avatar); err != nil {
			continue
		}
		r.users[uid] = userRow{Nick: nick, RealName: real, AvatarID: avatar}
	}
	// 用户表是尽力而为：迭代出错时保留已加载的部分，昵称缺失会退回 UID 显示。
	if err := rows.Err(); err != nil {
		return
	}
}

func (r *Reader) userName(uid string) string {
	r.usersMux.RLock()
	defer r.usersMux.RUnlock()
	if u, ok := r.users[uid]; ok {
		if u.RealName != "" {
			return u.RealName
		}
		if u.Nick != "" {
			return u.Nick
		}
	}
	return uid
}

// Self 返回本人（钉钉库里没有稳定的「我」，用出现最多的非发送方推断代价太高，
// 因此这里退化为空，由消息的 creatorType 判断是否本人发言）。
func (r *Reader) Self() model.Member {
	return model.Member{ID: r.selfUID, Name: r.account}
}

// Conversations 列出会话。
func (r *Reader) Conversations() ([]model.Session, error) {
	rows, err := r.db.Query(`select cid, ifnull(type,1), ifnull(title,''), ifnull(memberCount,0),
		ifnull(lastModify,0), ifnull(createAt,0), ifnull(extension,'')
		from tbconversation where ifnull(status,1)=1;`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var out []model.Session
	for rows.Next() {
		var cid, title, ext string
		var convType, members, lastModify, createAt int64
		if err := rows.Scan(&cid, &convType, &title, &members, &lastModify, &createAt, &ext); err != nil {
			continue
		}
		if cid == "" {
			continue
		}
		if title == "" {
			title = cid
		}
		st := model.SessionPrivate
		if members > 2 {
			st = model.SessionGroup
		}
		if st == model.SessionPrivate {
			if peer := r.peerUID(cid); peer != "" {
				if name := r.userName(peer); name != "" && name != peer {
					title = name
				}
			}
		}
		ts := lastModify
		if ts == 0 {
			ts = createAt
		}
		out = append(out, model.Session{
			ID:          cid,
			Source:      "dingtalk",
			Account:     r.account,
			Name:        title,
			Type:        st,
			MemberCount: int(members),
			LastAt:      unixMillis(ts),
		})
	}
	return out, rows.Err()
}

func (r *Reader) peerUID(cid string) string {
	parts := strings.Split(cid, ":")
	if len(parts) != 2 {
		return ""
	}
	for _, uid := range parts {
		if uid != "" && uid != r.selfUID {
			return uid
		}
	}
	return ""
}

func (r *Reader) buildTableMap() {
	r.tableMap = map[string]string{}
	for i := 0; i < 128; i++ {
		table := fmt.Sprintf("tbmsg_%03d", i)
		rows, err := r.db.Query(fmt.Sprintf(`select distinct cid from "%s";`, table))
		if err != nil {
			continue
		}
		for rows.Next() {
			var cid string
			if err := rows.Scan(&cid); err == nil && cid != "" {
				if _, ok := r.tableMap[cid]; !ok {
					r.tableMap[cid] = table
				}
			}
		}
		// 单个分表探测失败不影响其它分表：关掉这一份继续。
		// 循环内不能 defer：连接池只有 1 个连接，defer 会把它占到函数结束。
		err = rows.Err()
		//nolint:sqlclosecheck // 循环内不能 defer：连接池只有 1 个连接，defer 会把它占到函数结束
		rows.Close()
		if err != nil {
			continue
		}
	}
}

// Messages 流式遍历一个会话的消息。
func (r *Reader) Messages(cid string, fn func(model.Message) error) error {
	r.tableOnce.Do(r.buildTableMap)
	table, ok := r.tableMap[cid]
	if !ok {
		return nil
	}

	imagePaths := r.imagePathsByMessage(cid)
	imageURLs := r.imageURLsByMessage(cid)
	urlLocal := r.imageURLToLocal(cid)
	rows, err := r.db.Query(fmt.Sprintf(
		`select * from "%s" where cid=? and ifnull(recallStatus,0)=0 order by createdAt asc;`, table), cid)
	if err != nil {
		return err
	}
	defer rows.Close()

	cols, err := rows.Columns()
	if err != nil {
		return err
	}
	for rows.Next() {
		vals := make([]any, len(cols))
		ptrs := make([]any, len(cols))
		for i := range vals {
			ptrs[i] = &vals[i]
		}
		if err := rows.Scan(ptrs...); err != nil {
			return err
		}
		row := make(map[string]any, len(cols))
		for i, c := range cols {
			row[c] = vals[i]
		}
		msg := r.wrapRow(row, imagePaths, imageURLs, urlLocal)
		if err := fn(msg); err != nil {
			return err
		}
	}
	return rows.Err()
}

// imageURLToLocal 建立「远端地址 → 本地文件」的映射。
//
// 引用消息的 Markdown 里带的是被引用图片的 CDN 地址，而那张图通常作为
// 另一条消息存在本地。有了这个映射就能把引用图直接显示出来，而不是让用户
// 对着一个可能已经过期的链接发呆。
func (r *Reader) imageURLToLocal(cid string) map[string]string {
	rows, err := r.db.Query(
		`select ifnull(url,''), ifnull(local_path,'') from im_image_info where cid=?;`, cid)
	if err != nil {
		return nil
	}
	defer rows.Close()

	out := map[string]string{}
	for rows.Next() {
		var u, p string
		if err := rows.Scan(&u, &p); err != nil {
			continue
		}
		u, p = normalizeURL(u), strings.TrimSpace(p)
		if u == "" || p == "" {
			continue
		}
		if _, err := os.Stat(p); err != nil {
			continue
		}
		out[u] = p
	}
	// 映射是尽力而为：迭代中途出错也返回已收集的部分。
	if err := rows.Err(); err != nil {
		return out
	}
	return out
}

// normalizeURL 去掉查询串：同一张图在不同消息里的签名参数可能不一样，
// 只有路径部分是稳定的。
// truncateRunes 按字符截断，引用内容只留摘要，避免一条引用吃掉整个屏幕。
func truncateRunes(s string, n int) string {
	r := []rune(strings.TrimSpace(s))
	if len(r) <= n {
		return string(r)
	}
	return string(r[:n]) + "…"
}

func normalizeURL(u string) string {
	u = strings.TrimSpace(u)
	if i := strings.IndexByte(u, '?'); i >= 0 {
		u = u[:i]
	}
	return u
}

func (r *Reader) wrapRow(row map[string]any, imagePaths map[string][]string, imageURLs map[string]string, urlLocal map[string]string) model.Message {
	mid := asString(row["mid"])
	if mid == "" {
		mid = fmt.Sprintf("%v", row["primaryKey"])
	}
	senderID := asString(row["senderId"])
	creatorType := asInt(row["creatorType"])

	// 自己发的话判定：senderId 就是登录 uid，直接比最可靠。
	//
	// 早期版本用 creatorType == 1，实测这个字段表示「创建者类型」而不是「是否本人」，
	// 结果整库消息全被判成自己发的（群里机器人、别人的消息都跑到右边）。
	// 只有在没探到 uid 时才退回旧判定。
	isSelf := false
	if r.selfUID != "" && senderID != "" {
		isSelf = senderID == r.selfUID
	} else {
		isSelf = creatorType == 1
	}

	m := model.Message{
		ID:         "dt-" + mid,
		Source:     "dingtalk",
		Account:    r.account,
		SessionID:  asString(row["cid"]),
		Seq:        asInt(row["createdAt"]),
		SentAt:     unixMillis(asInt(row["createdAt"])),
		SenderID:   senderID,
		SenderName: r.userName(senderID),
		IsSelf:     isSelf,
		Extra:      map[string]string{},
	}

	contentType := asInt(row["contentType"])
	content := parseContentJSON(asString(row["content"]))
	m.Kind = messageKind(int(contentType), content)
	m.Text = textOf(int(contentType), content)
	if contentType != 0 {
		m.Extra["dingtalk:contentType"] = fmt.Sprint(contentType)
	}

	// 图片本地文件：im_image_info 里同时有 url 与 local_path，本地存在优先。
	// 引用消息也可能是「图片 + 文字」，所以这里一并处理。
	if m.Kind == model.KindImage || m.Kind == model.KindQuote {
		// 正文里的 url 是 CDN 地址：本地缓存缺失时，表情库可以据此补下载。
		remote := firstString(content, "url")
		fileName := firstString(content, "filename", "fileName")
		// 尺寸用来判断是不是表情：钉钉的表情是方形小图，
		// 而普通照片多为长宽不等的矩形。只靠扩展名会漏掉 jpg/png 表情。
		imgW := int(asInt(content["width"]))
		imgH := int(asInt(content["height"]))

		for _, p := range imagePaths[mid] {
			m.Attachments = append(m.Attachments, model.Attachment{
				Type: "image", Path: p, URL: remote, FileName: fileName,
				Width: imgW, Height: imgH,
			})
		}
		if len(imagePaths[mid]) == 0 && remote != "" {
			// 只有远端地址、没有本地文件的消息也要保留，否则表情永远收不进来。
			m.Attachments = append(m.Attachments, model.Attachment{
				Type: "image", URL: remote, FileName: fileName,
				Width: imgW, Height: imgH,
			})
		}
		// 有些图片的 url 不在 content 顶层，而在 im_image_info 里；
		// 补一遍，保证归档里能带上地址供后续下载。
		if remote == "" {
			if u := imageURLs[mid]; u != "" {
				for i := range m.Attachments {
					if m.Attachments[i].URL == "" {
						m.Attachments[i].URL = u
					}
				}
				if len(m.Attachments) == 0 {
					m.Attachments = append(m.Attachments, model.Attachment{Type: "image", URL: u, FileName: fileName})
				}
			}
		}
	}
	if m.Kind == model.KindFile {
		if name := firstString(content, "fileName", "name", "title"); name != "" {
			m.Text = name
		}
	}
	// 引用消息：正文（自己写的那句话）在 desc 里，被引用的内容在 payload 里。
	// 两者是独立的两段，都要保留——只显示正文的话，用户不知道这是在回谁的话。
	if m.Kind == model.KindQuote {
		if sender, text := quoteOf(content); sender != "" || text != "" {
			m.Quote = &model.Quote{Sender: sender, Text: truncateRunes(text, 200)}
		}
	}

	// 富文本引用：正文是一段钉钉风格的 Markdown，直接显示会露出
	// 「> ###### 徐广亮」和整个 CDN 链接。这里拆成 引用人 / 引用图 / 正文。
	if int(contentType) == ctRichText {
		if md := attachmentMarkdown(content); strings.Contains(md, "![") || strings.Contains(md, ">") {
			parsed := ParseQuoteMarkdown(md)
			if parsed.Text != "" {
				m.Text = parsed.Text
			}
			if parsed.Sender != "" {
				m.Quote = &model.Quote{Sender: parsed.Sender, Text: parsed.QuoteText}
				m.Kind = model.KindQuote
			}
			if parsed.ImageURL != "" {
				// 引用图多半就是本地已有的那张（同一会话里别人发过），
				// 能按地址查到本地文件就直接用，查不到才留远端地址。
				att := model.Attachment{Type: "image", URL: parsed.ImageURL}
				if local, ok := urlLocal[normalizeURL(parsed.ImageURL)]; ok {
					att.Path = local
				}
				replaced := false
				for i := range m.Attachments {
					if m.Attachments[i].URL == "" {
						m.Attachments[i].URL = parsed.ImageURL
						if m.Attachments[i].Path == "" && att.Path != "" {
							m.Attachments[i].Path = att.Path
						}
						replaced = true
					}
				}
				if !replaced {
					m.Attachments = append(m.Attachments, att)
				}
			}
		}
	}
	if isSelf {
		m.Extra["dingtalk:self"] = "1"
	}
	return m
}

// imageURLsByMessage 取图片的远端地址，供本地缺失时补下载。
func (r *Reader) imageURLsByMessage(cid string) map[string]string {
	rows, err := r.db.Query(
		`select mid, ifnull(url,'') from im_image_info where cid=?;`, cid)
	if err != nil {
		return nil
	}
	defer rows.Close()
	out := map[string]string{}
	for rows.Next() {
		var mid, u string
		if err := rows.Scan(&mid, &u); err != nil {
			continue
		}
		if mid != "" && u != "" {
			out[mid] = u
		}
	}
	// 映射是尽力而为：迭代中途出错也返回已收集的部分。
	if err := rows.Err(); err != nil {
		return out
	}
	return out
}

func (r *Reader) imagePathsByMessage(cid string) map[string][]string {
	rows, err := r.db.Query(
		`select mid, ifnull(local_path,'') from im_image_info where cid=?;`, cid)
	if err != nil {
		return nil
	}
	defer rows.Close()
	out := map[string][]string{}
	for rows.Next() {
		var mid, p string
		if err := rows.Scan(&mid, &p); err != nil || mid == "" || p == "" {
			continue
		}
		if st, err := os.Stat(p); err != nil || st.IsDir() || st.Size() < 500 {
			continue
		}
		out[mid] = append(out[mid], path.Clean(filepathToSlash(p)))
	}
	// 映射是尽力而为：迭代中途出错也返回已收集的部分。
	if err := rows.Err(); err != nil {
		return out
	}
	return out
}

func filepathToSlash(p string) string { return strings.ReplaceAll(p, "\\", "/") }

func unixMillis(ms int64) time.Time {
	if ms <= 0 {
		return time.Time{}
	}
	// 钉钉存的是毫秒；兼容偶发的秒级值。
	if ms < 1e11 {
		return time.Unix(ms, 0).Local()
	}
	return time.UnixMilli(ms).Local()
}

func asString(v any) string {
	switch t := v.(type) {
	case nil:
		return ""
	case string:
		return t
	case []byte:
		return string(t)
	default:
		return fmt.Sprint(t)
	}
}

func asInt(v any) int64 {
	switch t := v.(type) {
	case nil:
		return 0
	case int64:
		return t
	case int:
		return int64(t)
	case float64:
		return int64(t)
	case []byte:
		var n int64
		fmt.Sscan(string(t), &n)
		return n
	case string:
		var n int64
		fmt.Sscan(t, &n)
		return n
	}
	return 0
}

// parseContentJSON 钉钉消息正文是 JSON；解析失败时把原文当作 text。
func parseContentJSON(raw string) map[string]any {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return map[string]any{}
	}
	var m map[string]any
	if err := json.Unmarshal([]byte(raw), &m); err == nil {
		return m
	}
	return map[string]any{"text": raw}
}

func firstString(m map[string]any, keys ...string) string {
	for _, k := range keys {
		if v, ok := m[k]; ok {
			if s := asString(v); s != "" {
				return s
			}
		}
	}
	return ""
}
