package model

import "time"

// 模型定义对齐 docs/03-数据库设计.md（GORM SingularTable：结构体名 → 单数表名）

type User struct {
	ID           uint64    `gorm:"primaryKey;autoIncrement"`
	Username     string    `gorm:"size:32;not null;uniqueIndex:uk_username"`
	Phone        *string   `gorm:"size:20;uniqueIndex:uk_phone"`
	Nickname     string    `gorm:"size:32;not null"`
	Avatar       string    `gorm:"size:255;not null;default:''"`
	PasswordHash string    `gorm:"size:100;not null"`
	Gender       int8      `gorm:"not null;default:0"` // 0未知 1男 2女
	Signature    string    `gorm:"size:128;not null;default:''"`
	Status       int8      `gorm:"not null;default:1"` // 1正常 0禁用
	CreatedAt    time.Time `gorm:"not null"`
	UpdatedAt    time.Time `gorm:"not null"`
}

type FriendRequest struct {
	ID         uint64     `gorm:"primaryKey;autoIncrement"`
	FromUserID uint64     `gorm:"not null;uniqueIndex:uk_from_to,priority:1"`
	ToUserID   uint64     `gorm:"not null;uniqueIndex:uk_from_to,priority:2;index:idx_to_status,priority:1"`
	Message    string     `gorm:"size:128;not null;default:''"`
	Status     int8       `gorm:"not null;default:0;index:idx_to_status,priority:2"` // 0待处理 1已同意 2已拒绝
	HandledAt  *time.Time
	CreatedAt  time.Time `gorm:"not null"`
}

type FriendRelation struct {
	ID        uint64    `gorm:"primaryKey;autoIncrement"`
	UserID    uint64    `gorm:"not null;uniqueIndex:uk_user_friend,priority:1"`
	FriendID  uint64    `gorm:"not null;uniqueIndex:uk_user_friend,priority:2;index:idx_friend"`
	Remark    string    `gorm:"size:32;not null;default:''"`
	Status    int8      `gorm:"not null;default:1"` // 1正常 0已删除
	CreatedAt time.Time `gorm:"not null"`
}

type ChatGroup struct {
	ID           uint64    `gorm:"primaryKey;autoIncrement"`
	Name         string    `gorm:"size:64;not null"`
	Avatar       string    `gorm:"size:255;not null;default:''"`
	OwnerID      uint64    `gorm:"not null;index:idx_owner"`
	Announcement string    `gorm:"size:512;not null;default:''"`
	MemberCount  int       `gorm:"not null;default:0"`
	Status       int8      `gorm:"not null;default:1"` // 1正常 0已解散
	CreatedAt    time.Time `gorm:"not null"`
	UpdatedAt    time.Time `gorm:"not null"`
}

type GroupMember struct {
	ID       uint64    `gorm:"primaryKey;autoIncrement"`
	GroupID  uint64    `gorm:"not null;uniqueIndex:uk_group_user,priority:1"`
	UserID   uint64    `gorm:"not null;uniqueIndex:uk_group_user,priority:2"`
	Role     int8      `gorm:"not null;default:0"` // 2群主 1管理员 0成员
	Alias    string    `gorm:"size:32;not null;default:''"`
	JoinedAt time.Time `gorm:"not null;autoCreateTime"`
}

const (
	ConversationTypeSingle int8 = 1
	ConversationTypeGroup  int8 = 2
)

type Conversation struct {
	ID        uint64     `gorm:"primaryKey;autoIncrement"`
	Type      int8       `gorm:"not null;uniqueIndex:uk_single,priority:1"` // 1单聊 2群聊
	UserMin   *uint64    `gorm:"uniqueIndex:uk_single,priority:2"`
	UserMax   *uint64    `gorm:"uniqueIndex:uk_single,priority:3"`
	GroupID   *uint64    `gorm:"uniqueIndex:uk_group"`
	LastMsgID *uint64
	LastMsgAt *time.Time
	CreatedAt time.Time `gorm:"not null"`
}

type ConversationMember struct {
	ID             uint64    `gorm:"primaryKey;autoIncrement"`
	ConversationID uint64    `gorm:"not null;uniqueIndex:uk_conv_user,priority:1"`
	UserID         uint64    `gorm:"not null;uniqueIndex:uk_conv_user,priority:2;index:idx_user"`
	LastReadSeq    int64     `gorm:"not null;default:0"`
	IsTop          int8      `gorm:"not null;default:0"`
	IsMute         int8      `gorm:"not null;default:0"`
	JoinedAt       time.Time `gorm:"not null;autoCreateTime"`
}

const (
	MsgTypeText   int8 = 1
	MsgTypeImage  int8 = 2
	MsgTypeFile   int8 = 3
	MsgTypeSystem int8 = 4
)

type Message struct {
	ID             uint64    `gorm:"primaryKey;autoIncrement;index:idx_conv_id,priority:2"`
	ConversationID uint64    `gorm:"not null;uniqueIndex:uk_conv_seq,priority:1;index:idx_conv_id,priority:1"`
	Seq            int64     `gorm:"not null;uniqueIndex:uk_conv_seq,priority:2"`
	SenderID       uint64    `gorm:"not null;uniqueIndex:uk_sender_req,priority:1"`
	MsgType        int8      `gorm:"not null;default:1"`
	Content        string    `gorm:"type:text"`
	ReqID          string    `gorm:"column:req_id;size:64;not null;default:'';uniqueIndex:uk_sender_req,priority:2"`
	Status         int8      `gorm:"not null;default:1"` // 1正常 0已撤回
	CreatedAt      time.Time `gorm:"type:datetime(3);not null;autoCreateTime:milli"`
}

type LoginSession struct {
	ID               uint64    `gorm:"primaryKey;autoIncrement"`
	UserID           uint64    `gorm:"not null;index:idx_user"`
	Device           string    `gorm:"size:16;not null;default:'pc'"`
	RefreshTokenHash string    `gorm:"size:128;not null"`
	IP               string    `gorm:"column:ip;size:45;not null;default:''"`
	ExpiredAt        time.Time `gorm:"not null"`
	CreatedAt        time.Time `gorm:"not null"`
}
