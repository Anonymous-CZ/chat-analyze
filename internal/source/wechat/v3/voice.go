package v3

import (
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
// 表里没有索引，因此打开分片时建立 svrId -> (db, key) 的映射，
// 之后按 key 精确取。语音条数通常在万级，一次扫描可接受。
func (r *Reader) VoiceData(msgSvrID int64) ([]byte, error) {

	ref, ok := r.voiceIdx[msgSvrID]
	if !ok {
		return nil, fmt.Errorf("未找到语音 %d（微信可能未缓存该条语音）", msgSvrID)
	}

	var buf []byte
	if err := ref.db.QueryRow(`select Buf from Media where Key=? and Reserved0=? and length(Buf)>0;`, ref.key, msgSvrID).Scan(&buf); err != nil {
		return nil, err
	}
	if len(buf) == 0 {
		return nil, fmt.Errorf("语音 %d 内容为空", msgSvrID)
	}
	return buf, nil
}

func (r *Reader) buildVoiceIndex() error {
	r.voiceIdx = map[int64]voiceRef{}
	for _, db := range r.media {
		if err := r.indexMedia(db); err != nil {
			return fmt.Errorf("读取语音分片 %s 失败: %w", db.name, err)
		}
	}
	return nil
}

func (r *Reader) indexMedia(db shard) error {
	rows, err := db.Query(`select Key,Reserved0 from Media where length(Buf)>0 and Reserved0 is not null and Key is not null`)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var key string
		var id int64
		if err := rows.Scan(&key, &id); err != nil {
			return err
		}
		if id > 0 {
			if _, ok := r.voiceIdx[id]; !ok {
				r.voiceIdx[id] = voiceRef{db: db.DB, key: key}
			}
		}
	}
	return rows.Err()
}
