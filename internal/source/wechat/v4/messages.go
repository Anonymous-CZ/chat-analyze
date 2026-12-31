package v4

import (
	"database/sql"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/klauspost/compress/zstd"
	"google.golang.org/protobuf/encoding/protowire"

	"github.com/chenz/chat-analyze/internal/model"
)

const pageSize = 2000

type rawRow struct {
	localID   int64
	sortSeq   int64
	serverID  int64
	localType int64
	sender    string
	createAt  int64
	content   []byte
	packed    []byte
}

// Messages 流式遍历一个会话的全部消息（按 local_id 升序，分片顺序不保证全局有序）。
//
// 用回调而不是返回切片：单个会话可能有几十万条消息，全部载入内存会 OOM。
func (r *Reader) Messages(sessionID string, fn func(model.Message) error) error {
	table, shards := r.msgTable(sessionID)
	if len(shards) == 0 {
		return nil
	}
	isGroup := strings.HasSuffix(sessionID, "@chatroom")

	for _, shard := range shards {
		var lastID int64
		for {
			rows, err := shard.db.Query(fmt.Sprintf(
				`select ifnull(m.local_id,0), ifnull(m.sort_seq,0), ifnull(m.server_id,0),
				        ifnull(m.local_type,0), ifnull(n.user_name,''), ifnull(m.create_time,0),
				        m.message_content, m.packed_info_data
				 from [%s] m left join Name2Id n on m.real_sender_id = n.rowid
				 where m.local_id > ? order by m.local_id asc limit ?;`, table), lastID, pageSize)
			if err != nil {
				return fmt.Errorf("查询会话 %s 失败: %w", sessionID, err)
			}

			n := 0
			for rows.Next() {
				var rr rawRow
				var content, packed []byte
				if err := rows.Scan(&rr.localID, &rr.sortSeq, &rr.serverID, &rr.localType,
					&rr.sender, &rr.createAt, &content, &packed); err != nil {
					rows.Close()
					return err
				}
				rr.content, rr.packed = content, packed
				n++
				lastID = rr.localID

				msg := r.wrapMessage(table, shard.name, sessionID, isGroup, rr)
				if err := fn(msg); err != nil {
					rows.Close()
					return err
				}
			}
			if err := rows.Err(); err != nil {
				rows.Close()
				return fmt.Errorf("读取会话 %s 消息失败: %w", sessionID, err)
			}
			rows.Close()
			if n < pageSize {
				break
			}
		}
	}
	return nil
}

func (r *Reader) wrapMessage(table, shard, talker string, isGroup bool, rr rawRow) model.Message {
	mainType := int(uint32(rr.localType))
	subType := int(uint32(uint64(rr.localType) >> 32))

	content, err := decodeContent(rr.content)
	if err != nil {
		content = ""
	}
	// 群聊消息正文带 "发送人:\n" 前缀，去掉后才与单聊一致。
	if isGroup {
		if i := strings.Index(content, ":\n"); i > 0 && i < 128 {
			content = content[i+2:]
		}
	}

	senderID := rr.sender
	if senderID == "" {
		senderID = talker
	}
	isSelf := senderID == r.self.ID
	sender := r.userInfo(senderID)
	if isSelf {
		sender = r.self
	}
	// 展示名与微信一致：备注优先，其次昵称。群聊里也能看到「施睿华」而不是「雾凇来信」。
	display := sender.Name
	if sender.Remark != "" {
		display = sender.Remark
	}

	m := model.Message{
		ID:         messageID(table, shard, rr.localID),
		Source:     "wechat",
		Account:    r.account,
		SessionID:  talker,
		Seq:        rr.sortSeq,
		SentAt:     unixTime(rr.createAt),
		SenderID:   senderID,
		SenderName: display,
		IsSelf:     isSelf,
		Kind:       kindOf(mainType, subType),
		Text:       content,
		Extra:      map[string]string{"wechat:localType": strconv.Itoa(mainType)},
	}
	if sender.Remark != "" && sender.Name != "" && sender.Name != sender.Remark {
		m.Extra["wechat:nick"] = sender.Name
	}

	parseContent(&m, rr.packed, r)
	if m.IsSelf {
		m.Extra["wechat:self"] = "1"
	}
	// 只有语音需要关联 media_*.db；其它类型不写，避免给百万级消息平白加字段。
	if m.Kind == model.KindVoice {
		m.Extra["wechat:localId"] = strconv.FormatInt(rr.localID, 10)
		if rr.serverID > 0 {
			m.Extra["wechat:serverId"] = strconv.FormatInt(rr.serverID, 10)
		}
		if rr.createAt > 0 {
			m.Extra["wechat:createTime"] = strconv.FormatInt(rr.createAt, 10)
		}
	}
	return m
}

// messageID 生成 (source, account) 内唯一的消息 ID。
//
// 4.x 把同一条会话的消息按时间拆到 message_0.db / message_1.db 等多个分片，
// local_id 只在单个分片内递增。早期只用 table+local_id，跨分片的相同 local_id
// 会撞成同一条消息：归档里出现重复 id，索引 `insert or replace` 直接吞掉，
// 表现为「明明导出了 N 条，界面上少了三分之一」。
//
// 分片文件名进 ID 后才是真实唯一键；微信把消息迁到新分片时整份归档会被重写，
// 索引也按账号整段重灌，不会留下旧 ID。
func messageID(table, shard string, localID int64) string {
	shard = strings.TrimSuffix(shard, filepath.Ext(shard))
	if shard == "" {
		return fmt.Sprintf("%s-%d", table, localID)
	}
	return fmt.Sprintf("%s-%s-%d", table, shard, localID)
}

var (
	zstdOnce sync.Once
	zstdDec  *zstd.Decoder
)

// DecodeContent 解出消息正文（zstd 压缩或明文），供诊断探针复用。
//
// 正常导出走 decodeContent；这里只是让探针能看到真实 XML，
// 否则压缩字节会被误读成一堆随机标签名。
func DecodeContent(b []byte) (string, error) { return decodeContent(b) }

func decodeContent(b []byte) (string, error) {
	if len(b) == 0 {
		return "", nil
	}
	// zstd 魔数 28 b5 2f fd：4.x 对大文本做压缩存储。
	if len(b) >= 4 && b[0] == 0x28 && b[1] == 0xb5 && b[2] == 0x2f && b[3] == 0xfd {
		zstdOnce.Do(func() {
			zstdDec, _ = zstd.NewReader(nil, zstd.WithDecoderConcurrency(1))
		})
		if zstdDec == nil {
			return "", fmt.Errorf("zstd 解码器不可用")
		}
		out, err := zstdDec.DecodeAll(b, nil)
		if err != nil {
			return "", err
		}
		return string(out), nil
	}
	return string(b), nil
}

func unixTime(sec int64) time.Time {
	if sec <= 0 {
		return time.Time{}
	}
	return time.Unix(sec, 0).Local()
}

// parsePackedHashes 从 packed_info_data 提取图片/视频的真实文件 md5。
//
//	PackedInfo{ 1:type 2:version 3:image(ImageHash{4:md5}) 4:video(VideoHash{8:md5}) }
func parsePackedHashes(b []byte) (imgMD5, videoMD5 string) {
	if len(b) == 0 {
		return "", ""
	}
	for len(b) > 0 {
		num, typ, n := protowire.ConsumeTag(b)
		if n < 0 {
			return
		}
		b = b[n:]
		if typ == protowire.BytesType && (num == 3 || num == 4) {
			sub, m := protowire.ConsumeBytes(b)
			if m < 0 {
				return
			}
			b = b[m:]
			want := protowire.Number(4)
			if num == 4 {
				want = 8
			}
			if v := packedSubField(sub, want); v != "" {
				if num == 3 {
					imgMD5 = v
				} else {
					videoMD5 = v
				}
			}
			continue
		}
		m := protowire.ConsumeFieldValue(num, typ, b)
		if m < 0 {
			return
		}
		b = b[m:]
	}
	return
}

func packedSubField(b []byte, want protowire.Number) string {
	for len(b) > 0 {
		num, typ, n := protowire.ConsumeTag(b)
		if n < 0 {
			return ""
		}
		b = b[n:]
		if num == want && typ == protowire.BytesType {
			s, m := protowire.ConsumeString(b)
			if m < 0 {
				return ""
			}
			return s
		}
		m := protowire.ConsumeFieldValue(num, typ, b)
		if m < 0 {
			return ""
		}
		b = b[m:]
	}
	return ""
}

// resolveAttach 在附件目录里按前缀/后缀匹配实际文件，返回相对 root 的路径。
//
// skipThumb 为 true 时排除 _t(缩略图) / _h(中图)，用于定位原图。
func (r *Reader) resolveAttach(relDir, prefix, suffix string, skipThumb bool) string {
	abs := filepath.Join(r.root, relDir)
	names, ok := r.listDir(relDir)
	if !ok {
		entries, err := os.ReadDir(abs)
		if err == nil {
			names = make([]string, 0, len(entries))
			for _, e := range entries {
				if !e.IsDir() {
					names = append(names, e.Name())
				}
			}
			sort.Strings(names)
		}
		r.attachMu.Lock()
		r.attachCache[relDir] = names
		r.attachMu.Unlock()
	}

	lp := strings.ToLower(prefix)
	ls := strings.ToLower(suffix)
	fallback := ""
	for _, n := range names {
		ln := strings.ToLower(n)
		if !strings.HasPrefix(ln, lp) {
			continue
		}
		if ls != "" && !strings.HasSuffix(ln, ls) {
			continue
		}
		rest := ln[len(lp):]
		isThumb := strings.HasPrefix(rest, "_t") || strings.HasPrefix(rest, "_h")
		if skipThumb && isThumb {
			if fallback == "" {
				fallback = n
			}
			continue
		}
		if !skipThumb && rest != "" && !isThumb {
			if fallback == "" {
				fallback = n
			}
			continue
		}
		return filepath.ToSlash(filepath.Join(relDir, n))
	}
	if fallback != "" {
		return filepath.ToSlash(filepath.Join(relDir, fallback))
	}
	return ""
}

func (r *Reader) listDir(relDir string) ([]string, bool) {
	r.attachMu.RLock()
	defer r.attachMu.RUnlock()
	names, ok := r.attachCache[relDir]
	return names, ok
}

var _ = sql.ErrNoRows
