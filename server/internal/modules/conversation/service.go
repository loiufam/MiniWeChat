package conversation

import (
	"context"
	"errors"

	"gorm.io/gorm"

	"miniwechat/server/internal/model"
)

var ErrNotMember = errors.New("not conversation member")

type Service struct {
	db *gorm.DB
}

func NewService(db *gorm.DB) *Service {
	return &Service{db: db}
}

// OpenSingle 打开/创建单聊会话（user_min/user_max 定序保证唯一）
func (s *Service) OpenSingle(ctx context.Context, userID, targetID uint64) (*model.Conversation, error) {
	minID, maxID := userID, targetID
	if minID > maxID {
		minID, maxID = maxID, minID
	}

	var conv model.Conversation
	err := s.db.WithContext(ctx).
		Where("type = 1 AND user_min = ? AND user_max = ?", minID, maxID).
		First(&conv).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		conv = model.Conversation{Type: model.ConversationTypeSingle, UserMin: &minID, UserMax: &maxID}
		if err := s.db.WithContext(ctx).Create(&conv).Error; err != nil {
			return nil, err
		}
	} else if err != nil {
		return nil, err
	}

	// 幂等确保双方在会话成员表中（用于未读游标与设置）
	for _, uid := range []uint64{userID, targetID} {
		s.ensureMember(ctx, conv.ID, uid)
	}
	return &conv, nil
}

func (s *Service) ensureMember(ctx context.Context, convID, userID uint64) {
	var count int64
	s.db.WithContext(ctx).Model(&model.ConversationMember{}).
		Where("conversation_id = ? AND user_id = ?", convID, userID).
		Count(&count)
	if count == 0 {
		s.db.WithContext(ctx).Create(&model.ConversationMember{
			ConversationID: convID,
			UserID:         userID,
		})
	}
}

// IsMember 校验用户是否在会话中
func (s *Service) IsMember(ctx context.Context, convID, userID uint64) bool {
	var count int64
	s.db.WithContext(ctx).Model(&model.ConversationMember{}).
		Where("conversation_id = ? AND user_id = ?", convID, userID).
		Count(&count)
	return count > 0
}

// MemberIDs 返回会话全部成员 ID（消息扇出用）
func (s *Service) MemberIDs(ctx context.Context, convID uint64) []uint64 {
	var ids []uint64
	s.db.WithContext(ctx).Model(&model.ConversationMember{}).
		Where("conversation_id = ?", convID).
		Pluck("user_id", &ids)
	return ids
}

type ListItem struct {
	ID             uint64  `json:"id"`
	Type           int8    `json:"type"`
	TargetID       uint64  `json:"targetId"`
	Name           string  `json:"name"`
	Avatar         string  `json:"avatar"`
	LastMsgID      *uint64 `json:"lastMsgId"`
	LastMsgContent string  `json:"lastMsgContent"`
	LastMsgAt      *string `json:"lastMsgAt"`
	Unread         int64   `json:"unread"`
	IsTop          int8    `json:"isTop"`
	IsMute         int8    `json:"isMute"`
	LastReadSeq    int64   `json:"lastReadSeq"`
	MaxSeq         int64   `json:"maxSeq"`
}

// List 会话列表：最近消息 + 未读数，按最新消息时间倒序
func (s *Service) List(ctx context.Context, userID uint64) ([]ListItem, error) {
	var members []model.ConversationMember
	if err := s.db.WithContext(ctx).
		Where("user_id = ?", userID).
		Find(&members).Error; err != nil {
		return nil, err
	}

	items := make([]ListItem, 0, len(members))
	for _, m := range members {
		var conv model.Conversation
		if err := s.db.WithContext(ctx).First(&conv, m.ConversationID).Error; err != nil {
			continue
		}

		item := ListItem{
			ID:          conv.ID,
			Type:        conv.Type,
			LastMsgID:   conv.LastMsgID,
			IsTop:       m.IsTop,
			IsMute:      m.IsMute,
			LastReadSeq: m.LastReadSeq,
		}

		// 会话名称与对端信息（M2 仅单聊；群聊 M3 补充）
		if conv.Type == model.ConversationTypeSingle && conv.UserMin != nil && conv.UserMax != nil {
			targetID := *conv.UserMin
			if targetID == userID {
				targetID = *conv.UserMax
			}
			item.TargetID = targetID
			var target model.User
			if err := s.db.WithContext(ctx).First(&target, targetID).Error; err == nil {
				item.Name = target.Nickname
				item.Avatar = target.Avatar
				// 好友备注优先
				var rel model.FriendRelation
				if err := s.db.WithContext(ctx).
					Where("user_id = ? AND friend_id = ? AND status = 1", userID, targetID).
					First(&rel).Error; err == nil && rel.Remark != "" {
					item.Name = rel.Remark
				}
			}
		}

		// 最新消息预览与 seq 上界
		var lastMsg model.Message
		if err := s.db.WithContext(ctx).
			Where("conversation_id = ?", conv.ID).
			Order("seq DESC").Limit(1).
			First(&lastMsg).Error; err == nil {
			item.MaxSeq = lastMsg.Seq
			item.LastMsgContent = preview(lastMsg)
			t := lastMsg.CreatedAt.Format("2006-01-02 15:04:05")
			item.LastMsgAt = &t
		}
		item.Unread = item.MaxSeq - m.LastReadSeq
		if item.Unread < 0 {
			item.Unread = 0
		}
		items = append(items, item)
	}

	// 按最新消息时间倒序（无消息的排最后）
	for i := 0; i < len(items); i++ {
		for j := i + 1; j < len(items); j++ {
			if later(items[j], items[i]) {
				items[i], items[j] = items[j], items[i]
			}
		}
	}
	return items, nil
}

func later(a, b ListItem) bool {
	if a.LastMsgAt == nil {
		return false
	}
	if b.LastMsgAt == nil {
		return true
	}
	return *a.LastMsgAt > *b.LastMsgAt
}

func preview(msg model.Message) string {
	switch msg.MsgType {
	case model.MsgTypeImage:
		return "[图片]"
	case model.MsgTypeFile:
		return "[文件]"
	case model.MsgTypeSystem:
		return "[系统通知]"
	default:
		if len([]rune(msg.Content)) > 30 {
			return string([]rune(msg.Content)[:30]) + "..."
		}
		return msg.Content
	}
}

// UpdateSetting 置顶/免打扰
func (s *Service) UpdateSetting(ctx context.Context, convID, userID uint64, isTop, isMute *int8) error {
	updates := map[string]any{}
	if isTop != nil {
		updates["is_top"] = *isTop
	}
	if isMute != nil {
		updates["is_mute"] = *isMute
	}
	if len(updates) == 0 {
		return nil
	}
	return s.db.WithContext(ctx).Model(&model.ConversationMember{}).
		Where("conversation_id = ? AND user_id = ?", convID, userID).
		Updates(updates).Error
}
