package index

import (
	"github.com/chenz/chat-analyze/internal/model"
)

// KindMessages 取某类消息（如 sticker），供表情库扫描使用。
//
// 不在这里解析附件内容：索引层只负责按条件取行，
// 怎么理解 attachments 是来源与业务层的事。
func (x *Index) KindMessages(kind string, limit int) ([]model.Message, error) {
	if limit <= 0 || limit > 200000 {
		limit = 200000
	}
	query := `select source, account, id, session_id, seq, sent_at, ifnull(sender_id,''),
	                 ifnull(sender_name,''), is_self, kind, ifnull(text,''), ifnull(voice_text,''),
	                 ifnull(quote_sender,''), ifnull(quote_text,''), ifnull(attachments,''), ifnull(extra,'')
	          from msg where kind = ? order by sent_at desc limit ?;`
	return x.scanMessages(query, kind, limit)
}
