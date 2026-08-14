package model

import "time"

// 模型定义对齐 docs/02-数据库设计.md（GORM SingularTable：结构体名 → 单数表名）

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
	// ClearedSeq 删除会话记录的清除游标：seq ≤ 该值的消息对本人不可见，
	// 会话从列表隐藏；对端发新消息（seq 超过游标）后会话重新出现。
	ClearedSeq int64     `gorm:"not null;default:0"`
	JoinedAt   time.Time `gorm:"not null;autoCreateTime"`
}

const (
	MsgTypeText   int8 = 1
	MsgTypeImage  int8 = 2
	MsgTypeFile   int8 = 3
	MsgTypeSystem int8 = 4
	MsgTypeEmoji  int8 = 5
	// MsgTypeRedPacket 为 6：5 已被表情消息占用（packages/shared MsgType.Emoji）
	MsgTypeRedPacket int8 = 6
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
	// 不写 type:datetime(3)：该类型为 MySQL 专有，会导致 sqlite 等方言回读时
	// 报 "unsupported Scan, storing driver.Value type string into type *time.Time"，
	// 时间字段静默变成零值（曾使会话列表排序全错）。
	// autoCreateTime:milli 已保证毫秒精度，列类型交由 GORM 按方言决定。
	CreatedAt time.Time `gorm:"not null;autoCreateTime:milli"`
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

// 红包状态
const (
	RedPacketStatusActive   int8 = 1 // 可抢
	RedPacketStatusFinished int8 = 2 // 已抢完
	RedPacketStatusExpired  int8 = 3 // 已过期退款
)

// RedPacket 红包主表
// 金额统一用 BIGINT 存「分」：浮点存在精度丢失（0.1+0.2 != 0.3），金额场景禁用浮点。
type RedPacket struct {
	ID             uint64    `gorm:"primaryKey;autoIncrement"`
	ConversationID uint64    `gorm:"not null;index:idx_conv"`
	SenderID       uint64    `gorm:"not null"`
	MessageID      *uint64   // 关联的红包消息
	TotalAmount    int64     `gorm:"not null"`                                    // 总金额(分)
	TotalCount     int       `gorm:"not null"`                                    // 总个数
	RemainAmount   int64     `gorm:"not null"`                                    // 剩余金额(分)
	RemainCount    int       `gorm:"not null"`                                    // 剩余个数
	Blessing       string    `gorm:"size:64;not null;default:'恭喜发财，大吉大利'"`
	Status         int8      `gorm:"not null;default:1;index:idx_status_expired,priority:1"`
	ExpiredAt      time.Time `gorm:"not null;index:idx_status_expired,priority:2"`
	// 不写 type:datetime(3)：该类型为 MySQL 专有，会导致 sqlite 回读失败。
	// autoCreateTime:milli 已保证毫秒精度，具体列类型交由 GORM 按方言决定。
	CreatedAt time.Time `gorm:"not null;autoCreateTime:milli"`
}

// RedPacketRecord 领取记录
// uk_packet_user 是防重复领取的最终防线：Redis 判重之外的数据库兜底，
// 即使 Redis 失效也不可能出现同一用户领两次。
type RedPacketRecord struct {
	ID          uint64    `gorm:"primaryKey;autoIncrement"`
	RedPacketID uint64    `gorm:"not null;uniqueIndex:uk_packet_user,priority:1;index:idx_packet_amount,priority:1"`
	UserID      uint64    `gorm:"not null;uniqueIndex:uk_packet_user,priority:2"`
	Amount      int64     `gorm:"not null;index:idx_packet_amount,priority:2"` // 领取金额(分)
	IsLuckiest  int8      `gorm:"not null;default:0"`
	CreatedAt   time.Time `gorm:"not null;autoCreateTime:milli"`
}
