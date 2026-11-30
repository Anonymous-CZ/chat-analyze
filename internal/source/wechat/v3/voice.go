package v3

import (
	"database/sql"
	"fmt"
	"strconv"

	"github.com/chenz/chat-analyze/internal/model"
)

// VoiceBytes 实现导出层的语音契约（见 wechat.voiceProvider）。
//
// 3.x 的本地库里没有「语音转文字」结果，转写恒为空；音频仍按 svrId 取。
func (r *Reader) VoiceBytes(m model.Message) ([]byte, string, error) {
	svr, err := strconv.ParseInt(m.Extra["wechat:svrId"], 10, 64)
	if err != nil || svr <= 0 {
		return nil, "", fmt.Errorf("语音消息缺少 svrId")
	}
	buf, err := r.VoiceData(svr)
	if err != nil {
		return nil, "", err
	}
	return buf, "", nil
}

// VoiceData 返回某条语音的原始 silk 字节。
//
// 3.x 把语音存在 MediaMSG*.db 的 Media 表里：Key 是文件标识，Reserved0 是 MsgSvrID。
// 表里没有索引，因此第一次调用时全量扫一遍建立 svrId -> (db, key) 的映射，
// 之后按 key 精确取。语音条数通常在万级，一次扫描可接受。
func (r *Reader) VoiceData(msgSvrID int64) ([]byte, error) {
	r.voiceOnce.Do(r.buildVoiceIndex)

	r.voiceMu.Lock()
	ref, ok := r.voiceIdx[msgSvrID]
	r.voiceMu.Unlock()
	if !ok {
		return nil, fmt.Errorf("未找到语音 %d（微信可能未缓存该条语音）", msgSvrID)
	}

	var buf []byte
	if err := ref.db.QueryRow(`select Buf from Media where Key=?;`, ref.key).Scan(&buf); err != nil {
		return nil, err
	}
	if len(buf) == 0 {
		return nil, fmt.Errorf("语音 %d 内容为空", msgSvrID)
	}
	return buf, nil
}

func (r *Reader) buildVoiceIndex() {
	r.voiceMu.Lock()
	r.voiceIdx = map[int64]voiceRef{}
	r.voiceMu.Unlock()

	for _, db := range r.media {
		rows, err := db.Query(`select Key, Reserved0 from Media;`)
		if err != nil {
			continue
		}
		for rows.Next() {
			var key string
			var svrID sql.NullInt64
			if err := rows.Scan(&key, &svrID); err != nil || !svrID.Valid {
				continue
			}
			r.voiceMu.Lock()
			if _, dup := r.voiceIdx[svrID.Int64]; !dup {
				r.voiceIdx[svrID.Int64] = voiceRef{db: db, key: key}
			}
			r.voiceMu.Unlock()
		}
		// 循环内不能 defer：单连接池下 defer 会把连接占到函数结束。
		err = rows.Err()
		//nolint:sqlclosecheck // 循环内不能 defer：连接池只有 1 个连接，defer 会把它占到函数结束
		rows.Close()
		if err != nil {
			continue
		}
	}
}
