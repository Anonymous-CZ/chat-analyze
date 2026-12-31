package v3

import (
	"crypto/md5"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"fmt"
	"path/filepath"
	"strings"
	"time"

	"github.com/chenz/chat-analyze/internal/model"
	"github.com/chenz/chat-analyze/internal/source/wechat/wxmsg"
)

const pageSize = 2000

// Messages 流式遍历一个会话的全部消息（按 localId 升序，跨库顺序不保证全局有序）。
func (r *Reader) Messages(sessionID string, fn func(model.Message) error) error {
	query := `select rowid, localId, ifnull(MsgSvrID,0), ifnull(Type,0), ifnull(SubType,0), ifnull(IsSender,0),
	                 ifnull(CreateTime,0), ifnull(Sequence,0), ifnull(StrTalker,''),
	                 ifnull(StrContent,''), ifnull(BytesExtra,'')
	          from MSG where StrTalker=? and (localId,rowid)>(?,?) order by localId,rowid limit ?;`

	// BytesExtra 是 BLOB，用 []byte 承接；不同版本可能缺失该列，失败时退化为不带该列。
	planB := `select rowid, localId, ifnull(MsgSvrID,0), ifnull(Type,0), ifnull(SubType,0), ifnull(IsSender,0),
	                 ifnull(CreateTime,0), ifnull(Sequence,0), ifnull(StrTalker,''), ifnull(StrContent,'')
	          from MSG where StrTalker=? and (localId,rowid)>(?,?) order by localId,rowid limit ?;`

	// 服务端 ID 在同一会话内跨库稳定。无服务端 ID 时，结合本地行标识与原始内容区分分片碰撞。
	seen := map[string]struct{}{}
	for _, db := range r.msg {
		lastID, lastRow := int64(-1), int64(-1)
		useB := false
		for {
			var rows *sql.Rows
			var err error
			if useB {
				rows, err = db.Query(planB, sessionID, lastID, lastRow, pageSize)
			} else {
				rows, err = db.Query(query, sessionID, lastID, lastRow, pageSize)
			}
			if err != nil {
				if !useB && strings.Contains(err.Error(), "no such column: BytesExtra") {
					useB = true
					continue
				}
				return fmt.Errorf("查询分片 %s 失败: %w", db.name, err)
			}

			n := 0
			for rows.Next() {
				var rowID, localID, serverID, seq, createAt int64
				var msgType, subType, isSender int
				var talker, content string
				var rawExtra []byte

				var scanErr error
				if useB {
					scanErr = rows.Scan(&rowID, &localID, &serverID, &msgType, &subType, &isSender,
						&createAt, &seq, &talker, &content)
				} else {
					scanErr = rows.Scan(&rowID, &localID, &serverID, &msgType, &subType, &isSender,
						&createAt, &seq, &talker, &content, &rawExtra)
				}
				if scanErr != nil {
					rows.Close()
					return fmt.Errorf("解析分片 %s 失败: %w", db.name, scanErr)
				}
				n++
				lastID, lastRow = localID, rowID
				id := fmt.Sprintf("msg3-s-%d", serverID)
				if serverID <= 0 {
					digest := sha256.Sum256([]byte(fmt.Sprintf("%q/%d/%d/%d/%d/%d/%d/%d/%q/%x", talker, localID, serverID, createAt, seq, msgType, subType, isSender, content, rawExtra)))
					id = fmt.Sprintf("msg3-l-%x", digest[:16])
				}
				if _, dup := seen[id]; dup {
					continue
				}
				seen[id] = struct{}{}

				msg := r.wrapMessage(sessionID, id, serverID, msgType, subType, isSender,
					createAt, seq, content, rawExtra)
				if err := fn(msg); err != nil {
					rows.Close()
					return err
				}
			}
			if err := rows.Err(); err != nil {
				rows.Close()
				return fmt.Errorf("读取分片 %s 消息失败: %w", db.name, err)
			}
			rows.Close()
			if n < pageSize {
				break
			}
		}
	}
	return nil
}

func (r *Reader) wrapMessage(talker, id string, serverID int64, msgType, subType, isSender int,
	createAt, seq int64, content string, rawExtra []byte) model.Message {

	isGroup := strings.HasSuffix(talker, "@chatroom")
	// 群聊正文带 "发送人:\n" 前缀。
	if isGroup {
		if i := strings.Index(content, ":\n"); i > 0 && i < 128 {
			content = content[i+2:]
		}
	}

	senderID := talker
	if isGroup || isSender == 1 {
		if id := bytesExtraSender(rawExtra); id != "" {
			senderID = id
		}
	}
	if isSender == 1 {
		senderID = r.self.ID
	}
	info := r.userInfo(senderID)
	if senderID == r.self.ID {
		info = r.self
	}
	// 展示名与微信一致：备注优先，其次昵称。
	display := info.Name
	if info.Remark != "" {
		display = info.Remark
	}

	m := model.Message{
		ID:         id,
		Source:     "wechat",
		Account:    r.account,
		SessionID:  talker,
		Seq:        seq,
		SentAt:     unixTime(createAt),
		SenderID:   senderID,
		SenderName: display,
		IsSelf:     isSender == 1,
		Kind:       wxmsg.KindOf(msgType, subType),
		Text:       content,
		Extra:      map[string]string{"wechat:type": fmt.Sprint(msgType)},
	}
	if info.Remark != "" && info.Name != "" && info.Name != info.Remark {
		m.Extra["wechat:nick"] = info.Name
	}
	if serverID > 0 {
		m.Extra["wechat:svrId"] = fmt.Sprint(serverID)
	}

	parseContent(&m, subType, rawExtra, r)
	return m
}

func unixTime(sec int64) time.Time {
	if sec <= 0 {
		return time.Time{}
	}
	return time.Unix(sec, 0).Local()
}

func kindOfSession(msgType, subType int) model.Kind { return wxmsg.KindOf(msgType, subType) }

func talkerMD5(talker string) string {
	sum := md5.Sum([]byte(talker))
	return hex.EncodeToString(sum[:])
}

// parseContent 解析 3.x 消息内容并定位附件。
//
// 3.x 的图片/视频/文件原文件分散在 FileStorage 下，文件名通常是内容 md5，
// 因此先用 XML 里的 md5 精确匹配，匹配不到再退回 BytesExtra 给出的路径。
func parseContent(m *model.Message, subType int, rawExtra []byte, r *Reader) {
	month := ""
	if !m.SentAt.IsZero() {
		month = m.SentAt.Format("2006-01")
	}
	content := strings.TrimSpace(m.Text)

	var doc *wxmsg.Node
	if strings.HasPrefix(content, "<") {
		doc, _ = wxmsg.Parse(content)
	}
	if doc == nil {
		if m.Kind == model.KindVoice {
			if svr := m.Extra["wechat:svrId"]; svr != "" {
				m.Text = ""
			}
		}
		return
	}

	switch m.Kind {
	case model.KindImage:
		md5v := doc.Attribute("/msg/img", "md5")
		if md5v == "" {
			md5v = doc.Attribute("/msg/img", "originsourcemd5")
		}
		m.Text = ""
		dirs := []string{
			filepath.ToSlash(filepath.Join("FileStorage", "MsgAttach", talkerMD5(m.SessionID), "Image", month)),
			filepath.ToSlash(filepath.Join("FileStorage", "Image", month)),
			filepath.ToSlash(filepath.Join("FileStorage", "Image")),
		}
		if f := r.findByPrefix(dirs, md5v); f != "" {
			m.Attachments = append(m.Attachments, model.Attachment{Type: "image", Path: f})
		} else if p := bytesExtraPath(rawExtra); p != "" {
			m.Attachments = append(m.Attachments, model.Attachment{Type: "image", Path: p})
		}

	case model.KindVideo:
		md5v := doc.Attribute("/msg/videomsg", "md5")
		m.Text = ""
		dirs := []string{
			filepath.ToSlash(filepath.Join("FileStorage", "Video", month)),
			filepath.ToSlash(filepath.Join("FileStorage", "Video")),
		}
		if f := r.findByPrefix(dirs, md5v); f != "" {
			m.Attachments = append(m.Attachments, model.Attachment{Type: "video", Path: f})
		}

	case model.KindVoice:
		m.Text = ""
		// 语音原始 silk 存在 MediaMSG*.db，导出层按 svrId 取字节转 MP3。

	case model.KindSticker:
		// 3.x 表情多为 CDN 资源，本地命中率低；保留占位符交给前端展示。
		m.Text = ""

	case model.KindFile:
		name := doc.Attribute("/msg/appmsg", "title")
		if name == "" {
			name = doc.Val("/msg/appmsg/title")
		}
		m.Text = name
		if p := bytesExtraPath(rawExtra); p != "" && strings.Contains(p, "FileStorage") {
			m.Attachments = append(m.Attachments, model.Attachment{Type: "file", Path: p, FileName: name})
		}

	case model.KindText, model.KindQuote, model.KindLink, model.KindTransfer,
		model.KindRedPacket, model.KindMiniProgram, model.KindMusic,
		model.KindChannel, model.KindForward, model.KindCard:
		parseAppMsg(m, doc)

	case model.KindSystem, model.KindRecall:
		if m.Kind == model.KindRecall {
			m.Text = ""
		}
	}

	_ = subType
}

func parseAppMsg(m *model.Message, doc *wxmsg.Node) {
	appType := doc.Val("/msg/appmsg/type")
	if appType != "" {
		m.Extra["wechat:appType"] = appType
	}
	title := doc.Val("/msg/appmsg/title")
	des := doc.Val("/msg/appmsg/des")
	url := doc.Val("/msg/appmsg/url")

	switch m.Kind {
	case model.KindLink:
		m.Text = strings.TrimSpace(strings.Join(nonEmpty(title, des), "\n"))
		m.Extra["wechat:url"] = url
	case model.KindQuote:
		// 同 4.x：refermsg/content 通常是 XML，不能原样展示。
		m.Text = title
		if m.Text == "" {
			m.Text = des
		}
		m.Quote = &model.Quote{
			Sender: doc.Val("/msg/appmsg/refermsg/displayname"),
			Text:   wxmsg.QuoteText(doc.Val("/msg/appmsg/refermsg/content")),
		}
	case model.KindTransfer:
		m.Text = doc.Val("/msg/appmsg/wcpayinfo/feedesc")
	default:
		if title != "" {
			m.Text = title
		} else if des != "" {
			m.Text = des
		} else {
			m.Text = doc.InnerText()
		}
	}
	if url != "" {
		m.Extra["wechat:url"] = url
	}
}

// findByPrefix 在候选目录里找以 prefix 开头的文件，返回相对账号目录的路径。
func (r *Reader) findByPrefix(dirs []string, prefix string) string {
	if prefix == "" {
		return ""
	}
	lp := strings.ToLower(prefix)
	for _, dir := range dirs {
		for _, name := range r.listDir(dir) {
			if strings.HasPrefix(strings.ToLower(name), lp) {
				return filepath.ToSlash(filepath.Join(dir, name))
			}
		}
	}
	return ""
}

func nonEmpty(vals ...string) []string {
	out := make([]string, 0, len(vals))
	for _, v := range vals {
		if s := strings.TrimSpace(v); s != "" {
			out = append(out, s)
		}
	}
	return out
}
