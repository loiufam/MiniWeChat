package errcode

// 业务错误码（事实源：docs/03-接口与协议设计.md 第 4 节）
const (
	OK                    = 0
	BadRequest            = 40000
	Unauthorized          = 40001
	Forbidden             = 40003
	NotFound              = 40404
	UsernameExists        = 40901
	AlreadyFriend         = 40902
	DuplicateMessage      = 40903
	NotFriend             = 40904
	NotConversationMember = 40905
	RedPacketEmpty        = 40906
	RedPacketGrabbed      = 40907
	RedPacketExpired      = 40908
	RateLimited           = 42901
	Internal              = 50000
)

var messages = map[int]string{
	OK:                    "ok",
	BadRequest:            "请求参数错误",
	Unauthorized:          "未登录或登录已过期",
	Forbidden:             "无权限",
	NotFound:              "资源不存在",
	UsernameExists:        "用户名已存在",
	AlreadyFriend:         "已是好友",
	DuplicateMessage:      "重复消息",
	NotFriend:             "对方不是你的好友",
	NotConversationMember: "你不在该会话中",
	RedPacketEmpty:        "红包已被抢完",
	RedPacketGrabbed:      "你已领取过该红包",
	RedPacketExpired:      "红包已过期",
	RateLimited:           "请求过于频繁，请稍后重试",
	Internal:              "服务器内部错误",
}

func Msg(code int) string {
	if m, ok := messages[code]; ok {
		return m
	}
	return "未知错误"
}
