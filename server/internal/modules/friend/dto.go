package friend

import (
	"miniwechat/server/internal/modules/user"
)

type SendRequestReq struct {
	ToUserID uint64 `json:"toUserId" binding:"required"`
	Message  string `json:"message" binding:"omitempty,max=128"`
}

type HandleRequestReq struct {
	Action string `json:"action" binding:"required,oneof=accept reject"`
}

type RemarkReq struct {
	Remark string `json:"remark" binding:"omitempty,max=32"`
}

type FriendInfo struct {
	UserID    uint64 `json:"userId"`
	Username  string `json:"username"`
	Phone     string `json:"phone"`
	Nickname  string `json:"nickname"`
	Avatar    string `json:"avatar"`
	Signature string `json:"signature"`
	Remark    string `json:"remark"`
	Online    bool   `json:"online"`
}

type RequestInfo struct {
	ID        uint64           `json:"id"`
	FromUser  user.PublicUser  `json:"fromUser"`
	ToUserID  uint64           `json:"toUserId"`
	ToUser    *user.PublicUser `json:"toUser,omitempty"` // 仅 type=sent 返回：接收方资料
	Message   string           `json:"message"`
	Status    int8             `json:"status"` // 0待处理 1已同意 2已拒绝
	CreatedAt string           `json:"createdAt"`
}
