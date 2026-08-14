package group

// CreateReq 建群：群名 + 初始成员（不含创建者，服务端自动加入为群主）
type CreateReq struct {
	Name      string   `json:"name" binding:"required,min=1,max=64"`
	Avatar    string   `json:"avatar" binding:"omitempty,max=255"`
	MemberIDs []uint64 `json:"memberIds" binding:"omitempty"`
}

// UpdateReq 修改群名/头像（群主/管理员）
type UpdateReq struct {
	Name   *string `json:"name" binding:"omitempty,min=1,max=64"`
	Avatar *string `json:"avatar" binding:"omitempty,max=255"`
}

type AnnouncementReq struct {
	Announcement string `json:"announcement" binding:"omitempty,max=512"`
}

type InviteReq struct {
	MemberIDs []uint64 `json:"memberIds" binding:"required,min=1"`
}

type TransferReq struct {
	UserID uint64 `json:"userId" binding:"required"`
}

type AliasReq struct {
	Alias string `json:"alias" binding:"omitempty,max=32"`
}

// MemberInfo 群成员（含资料与角色）
type MemberInfo struct {
	UserID   uint64 `json:"userId"`
	Username string `json:"username"`
	Nickname string `json:"nickname"`
	Avatar   string `json:"avatar"`
	Role     int8   `json:"role"`  // 2群主 1管理员 0成员
	Alias    string `json:"alias"` // 群昵称
	Online   bool   `json:"online"`
}

// GroupInfo 群基础信息（列表用）
type GroupInfo struct {
	ID             uint64 `json:"id"`
	Name           string `json:"name"`
	Avatar         string `json:"avatar"`
	OwnerID        uint64 `json:"ownerId"`
	Announcement   string `json:"announcement"`
	MemberCount    int    `json:"memberCount"`
	ConversationID uint64 `json:"conversationId"`
	MyRole         int8   `json:"myRole"`
}

// GroupDetail 群详情（含成员列表）
type GroupDetail struct {
	GroupInfo
	Members []MemberInfo `json:"members"`
}

// 群事件类型（group.event 的 type 字段）
const (
	EventTypeCreated      = "created"      // 建群/被拉入群
	EventTypeInvited      = "invited"      // 有新成员加入
	EventTypeKicked       = "kicked"       // 有成员被移出
	EventTypeQuit         = "quit"         // 有成员退群
	EventTypeDissolved    = "dissolved"    // 群解散
	EventTypeTransferred  = "transferred"  // 群主转让
	EventTypeAnnouncement = "announcement" // 公告更新
	EventTypeUpdated      = "updated"      // 群名/头像更新
)
