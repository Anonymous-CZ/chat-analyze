package v4

import (
	"crypto/md5"
	"encoding/hex"
	"fmt"
	"strconv"
	"strings"

	"github.com/chenz/chat-analyze/internal/model"
	"github.com/chenz/chat-analyze/internal/source/wechat/wxmsg"
)

func kindOf(mainType, subType int) model.Kind { return wxmsg.KindOf(mainType, subType) }

func kindOfSession(mainType, subType int) model.Kind { return wxmsg.KindOf(mainType, subType) }

// parseContent 解析 4.x 消息的 XML，填充统一字段与附件。
//
// 4.x 附件目录结构：
//
//	msg/attach/<md5(talker)>/<YYYY-MM>/Img/<md5>_W.dat
//	msg/video/<YYYY-MM>/<md5>.mp4
//	msg/file/<YYYY-MM>/<原始文件名>
//
// 这里只产出「相对账号目录的原始路径」，解密与复制交给 media 层，
// 保证本包不依赖任何转码实现。
func parseContent(m *model.Message, packed []byte, r *Reader) {
	content := strings.TrimSpace(m.Text)
	if content == "" || !strings.HasPrefix(content, "<") {
		// 非 XML：文本消息直接用正文，其余类型的正文没有意义。
		if m.Kind != model.KindText && m.Kind != model.KindQuote {
			m.Text = ""
		}
		return
	}

	doc, _ := wxmsg.Parse(content)
	if doc == nil {
		return
	}
	month := ""
	if !m.SentAt.IsZero() {
		month = m.SentAt.Format("2006-01")
	}
	sum := md5.Sum([]byte(m.SessionID))
	talkerMD5 := hex.EncodeToString(sum[:])

	switch m.Kind {
	case model.KindImage:
		m.Text = ""
		imgMD5, _ := parsePackedHashes(packed)
		if imgMD5 == "" {
			imgMD5 = doc.Attribute("/msg/img", "md5")
		}
		if imgMD5 == "" {
			imgMD5 = doc.Attribute("/msg/img", "originsourcemd5")
		}
		if imgMD5 == "" {
			return
		}
		relDir := fmt.Sprintf("msg/attach/%s/%s/Img", talkerMD5, month)
		if f := r.resolveAttach(relDir, imgMD5, "", true); f != "" {
			m.Attachments = append(m.Attachments, model.Attachment{Type: "image", Path: f})
		}
		thumb := r.resolveAttach(relDir, imgMD5+"_h", "", true)
		if thumb == "" {
			thumb = r.resolveAttach(relDir, imgMD5+"_t", "", true)
		}
		if thumb != "" && thumb != firstPath(m.Attachments) {
			m.Attachments = append(m.Attachments, model.Attachment{Type: "thumb", Path: thumb})
		}

	case model.KindVideo:
		m.Text = ""
		_, vmd5 := parsePackedHashes(packed)
		if vmd5 == "" {
			vmd5 = doc.Attribute("/msg/videomsg", "md5")
		}
		if vmd5 == "" {
			vmd5 = doc.Attribute("/msg/videomsg", "newmd5")
		}
		if vmd5 == "" {
			return
		}
		relDir := fmt.Sprintf("msg/video/%s", month)
		if f := r.resolveAttach(relDir, vmd5, ".mp4", true); f != "" {
			m.Attachments = append(m.Attachments, model.Attachment{Type: "video", Path: f})
		}
		if f := r.resolveAttach(relDir, vmd5+"_thumb", "", true); f != "" {
			m.Attachments = append(m.Attachments, model.Attachment{Type: "thumb", Path: f})
		}

	case model.KindSticker:
		m.Text = ""
		emojiMD5 := doc.Attribute("/msg/emoji", "md5")
		if emojiMD5 == "" {
			// 4.x 收到的表情只在 androidmd5 里给出内容哈希。
			emojiMD5 = doc.Attribute("/msg/emoji", "androidmd5")
		}
		if len(emojiMD5) < 2 {
			break
		}

		relDir := fmt.Sprintf("emoticon/%s", emojiMD5[:2])
		if f := r.resolveAttach(relDir, emojiMD5, "", true); f != "" {
			m.Attachments = append(m.Attachments, model.Attachment{Type: "sticker", Path: f})
			break
		}

		// 4.x 表情消息自带密钥与地址：encrypturl 是动图（GIF），externurl 是静帧（wxgf）。
		// 导出层会按 aeskey 解密成明文图；这里先把信息挂在 Extra 上，写完附件再清掉。
		key := doc.Attribute("/msg/emoji", "aeskey")
		url := doc.Attribute("/msg/emoji", "encrypturl")
		if url == "" {
			url = doc.Attribute("/msg/emoji", "externurl")
		}
		if url != "" && len(key) == 32 {
			if m.Extra == nil {
				m.Extra = map[string]string{}
			}
			m.Extra["wechat:stickerUrl"] = url
			m.Extra["wechat:stickerKey"] = key
			m.Extra["wechat:stickerMd5"] = emojiMD5
			break
		}

		if u := r.StickerURL(emojiMD5); u != "" {
			// 没有可用密钥时的兜底：挂 remote/ 占位附件，导出后表情库按 URL 抓明文图。
			//nolint:gosec // 只用来生成稳定的归档占位文件名，不用于安全用途
			sum := md5.Sum([]byte(u))
			m.Attachments = append(m.Attachments, model.Attachment{
				Type:     "sticker",
				Path:     "remote/" + hex.EncodeToString(sum[:8]) + ".url",
				URL:      u,
				FileName: emojiMD5,
			})
		}

	case model.KindVoice:
		// 语音正文是 XML，音频本体在 media_*.db 的 VoiceInfo 里。
		// 必须清空正文：否则这串 XML 会进全文索引和 AI 上下文（界面不渲染它，很难发现）。
		m.Text = ""
		if ms := voiceLengthMs(doc); ms > 0 {
			if m.Extra == nil {
				m.Extra = map[string]string{}
			}
			m.Extra["wechat:voiceMs"] = strconv.Itoa(ms)
		}
		// 微信 4.1+ 把「语音转文字」结果放在 <msg><voicetrans transtext="…"/></msg>，
		// 不是数据库列。只取文本，节点本身不进正文；没转过的语音该属性为空。
		if t := strings.TrimSpace(doc.Attribute("/msg/voicetrans", "transtext")); t != "" {
			m.VoiceText = t
		}

	case model.KindCall:
		m.Text = doc.Val("/voipmsg/VoIPBubbleMsg/msg")

	case model.KindSystem, model.KindRecall:
		if t := sysMsgText(doc); t != "" {
			m.Text = t
		}
		if m.Kind == model.KindRecall {
			m.Text = ""
			if t := sysMsgText(doc); t != "" {
				m.Text = t
			}
		}

	case model.KindLocation:
		label := doc.Attribute("/msg/location", "label")
		poi := doc.Attribute("/msg/location", "poiname")
		m.Text = strings.TrimSpace(strings.Join(nonEmpty(label, poi), " · "))
		m.Extra["wechat:x"] = doc.Attribute("/msg/location", "x")
		m.Extra["wechat:y"] = doc.Attribute("/msg/location", "y")

	case model.KindContact:
		m.Text = doc.Attribute("/msg", "nickname")

	case model.KindText, model.KindQuote, model.KindLink, model.KindFile,
		model.KindTransfer, model.KindRedPacket, model.KindMiniProgram,
		model.KindMusic, model.KindChannel, model.KindForward, model.KindCard:
		parseAppMsg(m, doc, month, r)
	}
}

// parseAppMsg 处理 type=49 的 appmsg 家族（引用、文件、链接、小程序、转账…）。
func parseAppMsg(m *model.Message, doc *wxmsg.Node, month string, r *Reader) {
	appType, _ := strconv.Atoi(doc.Val("/msg/appmsg/type"))
	if appType != 0 {
		m.Extra["wechat:appType"] = strconv.Itoa(appType)
	}

	title := doc.Val("/msg/appmsg/title")
	des := doc.Val("/msg/appmsg/des")
	url := doc.Val("/msg/appmsg/url")

	switch appType {
	case wxmsg.AppFile:
		name := title
		m.Text = name
		m.Extra["wechat:fileExt"] = doc.Val("/msg/appmsg/appattach/fileext")
		m.Extra["wechat:fileSize"] = doc.Val("/msg/appmsg/appattach/totallen")
		if name != "" {
			rel := fmt.Sprintf("msg/file/%s/%s", month, name)
			m.Attachments = append(m.Attachments, model.Attachment{Type: "file", Path: rel, FileName: name})
		}

	case wxmsg.AppRefer:
		// title 是「自己写的那句话」；被引用的内容是一段独立的 <msg> XML，
		// 必须归一化成纯文本，否则界面会直接显示一串标签。
		m.Text = title
		if m.Text == "" {
			m.Text = des
		}
		m.Quote = &model.Quote{
			Sender: doc.Val("/msg/appmsg/refermsg/displayname"),
			Text:   wxmsg.QuoteText(doc.Val("/msg/appmsg/refermsg/content")),
		}
		if svr, err := strconv.ParseInt(doc.Val("/msg/appmsg/refermsg/svrid"), 10, 64); err == nil && svr > 0 {
			m.Quote.MessageID = fmt.Sprintf("%d", svr)
		}

	case wxmsg.AppLink:
		m.Text = strings.TrimSpace(strings.Join(nonEmpty(title, des), "\n"))
		m.Extra["wechat:url"] = url
		m.Extra["wechat:source"] = doc.Val("/msg/appmsg/sourcedisplayname")

	case wxmsg.AppMiniProgram:
		m.Text = title
		m.Extra["wechat:url"] = url
		m.Extra["wechat:source"] = doc.Val("/msg/appinfo/appname")

	case wxmsg.AppTransfer:
		m.Text = doc.Val("/msg/appmsg/wcpayinfo/feedesc")
		m.Extra["wechat:memo"] = doc.Val("/msg/appmsg/wcpayinfo/pay_memo")

	case wxmsg.AppRedPacket:
		m.Text = title

	case wxmsg.AppMusic:
		m.Text = strings.TrimSpace(strings.Join(nonEmpty(title, des), "\n"))

	case wxmsg.AppChannels, wxmsg.AppLive:
		m.Text = strings.TrimSpace(strings.Join(nonEmpty(
			doc.Val("/msg/appmsg/finderFeed/nickname"),
			doc.Val("/msg/appmsg/finderFeed/desc"),
		), " · "))
		m.Extra["wechat:url"] = doc.Val("/msg/appmsg/finderFeed/mediaList/media/thumbUrl")

	case wxmsg.AppForward:
		m.Text = title
		if m.Text == "" {
			m.Text = "[聊天记录]"
		}

	default:
		// 其他 appmsg（群公告、接龙、视频号直播等）统一摊平为可读文本，
		// 绝不把 XML 原文丢给前端或 AI。
		if title != "" {
			m.Text = title
		} else if des != "" {
			m.Text = des
		} else {
			m.Text = doc.InnerText()
		}
	}
}

// sysMsgText 把 sysmsg XML 转成可读文本。
//
//	撤回：  sysmsg[type=revokemsg]      -> revokemsg/content
//	入群等：sysmsg[type=sysmsgtemplate] -> template 里的 $xxx$ 用 link_list 实际内容替换
func sysMsgText(doc *wxmsg.Node) string {
	root := doc.Find("/sysmsg")
	if root == nil {
		root = doc
	}
	switch root.Attr("type") {
	case "revokemsg":
		if v := root.Val("/revokemsg/content"); v != "" {
			return v
		}
		return ""
	case "sysmsgtemplate":
		tmpl := root.Find("/sysmsgtemplate/content_template/template")
		if tmpl == nil {
			return root.InnerText()
		}
		result := tmpl.TextValue()
		linkList := root.Find("/sysmsgtemplate/content_template/link_list")
		if linkList == nil {
			return strings.TrimSpace(result)
		}
		for _, link := range linkList.Select("link") {
			name := link.Attr("name")
			if name == "" {
				continue
			}
			// 「撤销」这类可点击操作在纯文本里没有意义，直接去掉。
			if link.Attr("type") == "link_revoke" {
				result = strings.ReplaceAll(result, "$"+name+"$", "")
				continue
			}
			var vals []string
			sep := "、"
			if e := link.Find("/separator"); e != nil && e.TextValue() != "" {
				sep = e.TextValue()
			}
			if ml := link.Find("/memberlist"); ml != nil {
				for _, mem := range ml.Select("member") {
					nick := mem.Val("/nickname")
					if nick == "" {
						nick = mem.Val("/username")
					}
					if nick != "" {
						vals = append(vals, nick)
					}
				}
			}
			if t := link.Val("/title"); t != "" {
				vals = append(vals, t)
			}
			if len(vals) > 0 {
				result = strings.ReplaceAll(result, "$"+name+"$", strings.Join(vals, sep))
			}
		}
		return strings.TrimSpace(result)
	}
	return root.InnerText()
}

// voiceLengthMs 从 voicemsg 节点取语音时长（毫秒）。
//
// 不同版本分别用 length / voicelength / playlength，值都是毫秒；
// 取不到返回 0，交给前端只显示播放器。
func voiceLengthMs(doc *wxmsg.Node) int {
	for _, attr := range []string{"length", "voicelength", "playlength"} {
		raw := strings.TrimSpace(doc.Attribute("/msg/voicemsg", attr))
		if raw == "" {
			continue
		}
		if n, err := strconv.Atoi(raw); err == nil && n > 0 {
			return n
		}
	}
	return 0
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

func firstPath(list []model.Attachment) string {
	if len(list) == 0 {
		return ""
	}
	return list[0].Path
}
