package wxmsg

import "github.com/chenz/chat-analyze/internal/model"

// 微信消息主类型（local_type 低 32 位）。
const (
	TypeText          = 1
	TypePicture       = 3
	TypeVoice         = 34
	TypeFriendRequest = 37
	TypeCard          = 42
	TypeVideo         = 43
	TypeEmoji         = 47
	TypeLocation      = 48
	TypeMisc          = 49
	TypeVoip          = 50
	TypeSystem        = 10000
	TypeRecall        = 10002
)

// 微信 appmsg 子类型（type=49 时的 appmsg/type）。
const (
	AppText          = 1
	AppMusic         = 3
	AppLink          = 5
	AppFile          = 6
	AppForward       = 19
	AppMiniProgram   = 33
	AppMiniProgram2  = 36
	AppRefer         = 57
	AppLive          = 63
	AppChannels      = 51
	AppTransfer      = 2000
	AppRedPacket     = 2001
	AppGroupAnnounce = 87
)

// KindOf 把微信主类型 + 子类型映射为统一 Kind。
//
// 这是唯一的映射点：3.x 与 4.x 共用，前端与索引不再各自维护类型表。
func KindOf(localType, subType int) model.Kind {
	switch localType {
	case TypeText:
		return model.KindText
	case TypePicture:
		return model.KindImage
	case TypeVoice:
		return model.KindVoice
	case TypeVideo:
		return model.KindVideo
	case TypeEmoji:
		return model.KindSticker
	case TypeLocation:
		return model.KindLocation
	case TypeCard:
		return model.KindContact
	case TypeVoip:
		return model.KindCall
	case TypeFriendRequest:
		return model.KindSystem
	case TypeRecall:
		return model.KindRecall
	case TypeSystem:
		return model.KindSystem
	case TypeMisc:
		return KindOfApp(subType)
	}
	return model.KindOther
}

// KindOfApp 映射 appmsg 子类型。
func KindOfApp(appType int) model.Kind {
	switch appType {
	case AppText, AppGroupAnnounce:
		return model.KindText
	case AppLink:
		return model.KindLink
	case AppFile:
		return model.KindFile
	case AppRefer:
		return model.KindQuote
	case AppForward:
		return model.KindForward
	case AppMiniProgram, AppMiniProgram2:
		return model.KindMiniProgram
	case AppMusic:
		return model.KindMusic
	case AppChannels, AppLive:
		return model.KindChannel
	case AppTransfer:
		return model.KindTransfer
	case AppRedPacket:
		return model.KindRedPacket
	}
	if appType != 0 {
		return model.KindCard
	}
	return model.KindOther
}
