package conversation

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/redis/go-redis/v9"
	"gorm.io/gorm"

	"miniwechat/server/internal/model"
)

var ErrNotMember = errors.New("not conversation member")

// memberCacheTTL 会话成员缓存有效期。
// 成员变更走 invalidateMembers 主动失效，TTL 只是兜底：
// 万一某条变更路径漏了失效调用，脏数据最多存活 5 分钟而非永久。
const memberCacheTTL = 5 * time.Minute

type Service struct {
	db  *gorm.DB
	rdb *redis.Client
}

// NewService rdb 允许为 nil：单元测试与 Redis 不可用时自动退化为直接查库。
func NewService(db *gorm.DB, rdb *redis.Client) *Service {
	return &Service{db: db, rdb: rdb}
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
		s.invalidateMembers(ctx, convID)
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

// Clear 删除会话记录：把本人的清除游标与已读游标一并推进到当前最大 seq。
// 不删成员行/消息行：成员行是扇出与权限的事实源，物理删除会导致对端发消息时本人收不到；
// 清除游标语义下，对端再发消息（seq 超过游标）会话会重新出现在列表，历史消息则不再可见。
func (s *Service) Clear(ctx context.Context, convID, userID uint64) error {
	if !s.IsMember(ctx, convID, userID) {
		return ErrNotMember
	}
	var maxSeq int64
	s.db.WithContext(ctx).Model(&model.Message{}).
		Where("conversation_id = ?", convID).
		Select("COALESCE(MAX(seq), 0)").Scan(&maxSeq)
	return s.db.WithContext(ctx).Model(&model.ConversationMember{}).
		Where("conversation_id = ? AND user_id = ?", convID, userID).
		Updates(map[string]any{"cleared_seq": maxSeq, "last_read_seq": maxSeq}).Error
}

// ClearedSeq 返回本人的清除游标（非成员返回 0）
func (s *Service) ClearedSeq(ctx context.Context, convID, userID uint64) int64 {
	var member model.ConversationMember
	if err := s.db.WithContext(ctx).
		Where("conversation_id = ? AND user_id = ?", convID, userID).
		First(&member).Error; err != nil {
		return 0
	}
	return member.ClearedSeq
}

// SinglePeer 返回单聊会话中的对端用户 ID；群聊或会话不存在返回 false
func (s *Service) SinglePeer(ctx context.Context, convID, userID uint64) (uint64, bool) {
	var conv model.Conversation
	if err := s.db.WithContext(ctx).First(&conv, convID).Error; err != nil {
		return 0, false
	}
	if conv.Type != model.ConversationTypeSingle || conv.UserMin == nil || conv.UserMax == nil {
		return 0, false
	}
	peer := *conv.UserMin
	if peer == userID {
		peer = *conv.UserMax
	}
	return peer, true
}

// OpenGroup 为群创建/获取群会话（group_id 唯一），并确保给定成员都在会话成员表中
func (s *Service) OpenGroup(ctx context.Context, groupID uint64, memberIDs []uint64) (*model.Conversation, error) {
	var conv model.Conversation
	err := s.db.WithContext(ctx).
		Where("type = ? AND group_id = ?", model.ConversationTypeGroup, groupID).
		First(&conv).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		gid := groupID
		conv = model.Conversation{Type: model.ConversationTypeGroup, GroupID: &gid}
		if err := s.db.WithContext(ctx).Create(&conv).Error; err != nil {
			return nil, err
		}
	} else if err != nil {
		return nil, err
	}
	for _, uid := range memberIDs {
		s.ensureMember(ctx, conv.ID, uid)
	}
	return &conv, nil
}

// GroupConversationID 返回群对应的会话 ID（不存在返回 0）
func (s *Service) GroupConversationID(ctx context.Context, groupID uint64) uint64 {
	var conv model.Conversation
	if err := s.db.WithContext(ctx).
		Where("type = ? AND group_id = ?", model.ConversationTypeGroup, groupID).
		First(&conv).Error; err != nil {
		return 0
	}
	return conv.ID
}

// AddMembers 将成员加入群会话（幂等）
func (s *Service) AddMembers(ctx context.Context, convID uint64, userIDs []uint64) {
	for _, uid := range userIDs {
		s.ensureMember(ctx, convID, uid)
	}
}

// RemoveMember 将成员移出群会话
func (s *Service) RemoveMember(ctx context.Context, convID, userID uint64) error {
	err := s.db.WithContext(ctx).
		Where("conversation_id = ? AND user_id = ?", convID, userID).
		Delete(&model.ConversationMember{}).Error
	if err == nil {
		s.invalidateMembers(ctx, convID)
	}
	return err
}

func memberCacheKey(convID uint64) string {
	return fmt.Sprintf("conv:members:%d", convID)
}

// invalidateMembers 成员变更后删除缓存。
// 选择「删除」而非「更新」：并发变更下更新可能写回旧快照，删除则最坏只是下次回源。
func (s *Service) invalidateMembers(ctx context.Context, convID uint64) {
	if s.rdb == nil {
		return
	}
	s.rdb.Del(ctx, memberCacheKey(convID))
}

// MemberIDs 返回会话全部成员 ID（消息扇出与红包广播的高频路径）。
//
// 该查询在每条消息扇出时都被调用，是最热的读路径之一，故加 Redis 缓存：
//   - 命中时零 DB 访问；
//   - 缓存不可用/未命中一律回源查库，缓存只做加速，不作为事实源；
//   - 成员变更由 invalidateMembers 主动删除，另有 TTL 兜底。
func (s *Service) MemberIDs(ctx context.Context, convID uint64) []uint64 {
	if ids, ok := s.membersFromCache(ctx, convID); ok {
		return ids
	}
	var ids []uint64
	s.db.WithContext(ctx).Model(&model.ConversationMember{}).
		Where("conversation_id = ?", convID).
		Pluck("user_id", &ids)
	s.cacheMembers(ctx, convID, ids)
	return ids
}

func (s *Service) membersFromCache(ctx context.Context, convID uint64) ([]uint64, bool) {
	if s.rdb == nil {
		return nil, false
	}
	raw, err := s.rdb.Get(ctx, memberCacheKey(convID)).Result()
	if err != nil {
		return nil, false
	}
	if raw == "" {
		return []uint64{}, true
	}
	parts := strings.Split(raw, ",")
	ids := make([]uint64, 0, len(parts))
	for _, p := range parts {
		id, convErr := strconv.ParseUint(p, 10, 64)
		if convErr != nil {
			// 缓存内容异常时视为未命中，回源重建，避免脏数据导致漏推
			return nil, false
		}
		ids = append(ids, id)
	}
	return ids, true
}

func (s *Service) cacheMembers(ctx context.Context, convID uint64, ids []uint64) {
	if s.rdb == nil {
		return
	}
	parts := make([]string, 0, len(ids))
	for _, id := range ids {
		parts = append(parts, strconv.FormatUint(id, 10))
	}
	s.rdb.Set(ctx, memberCacheKey(convID), strings.Join(parts, ","), memberCacheTTL)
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

// List 会话列表：最近消息 + 未读数，按最新消息时间倒序。
//
// 首屏接口，原实现对每个会话分别查会话/对端用户/好友备注/最后一条消息，
// N 个会话产生约 4N 次查询。现改为「一次成员表 → 批量取会话 → 批量取用户与群
// → 批量取好友备注 → 批量取每会话最大 seq 的消息」共约 6 次固定查询，
// 与会话数无关。
func (s *Service) List(ctx context.Context, userID uint64) ([]ListItem, error) {
	var members []model.ConversationMember
	if err := s.db.WithContext(ctx).
		Where("user_id = ?", userID).
		Find(&members).Error; err != nil {
		return nil, err
	}
	if len(members) == 0 {
		return []ListItem{}, nil
	}

	convIDs := make([]uint64, 0, len(members))
	for _, m := range members {
		convIDs = append(convIDs, m.ConversationID)
	}

	// 1) 批量取会话
	var convs []model.Conversation
	if err := s.db.WithContext(ctx).Where("id IN ?", convIDs).Find(&convs).Error; err != nil {
		return nil, err
	}
	convMap := make(map[uint64]model.Conversation, len(convs))
	for _, c := range convs {
		convMap[c.ID] = c
	}

	// 2) 收集需要批量补齐的对端用户 ID 与群 ID
	targetUserIDs := make([]uint64, 0, len(convs))
	groupIDs := make([]uint64, 0, len(convs))
	peerOf := make(map[uint64]uint64, len(convs)) // convID -> 对端 userID
	for _, c := range convs {
		switch {
		case c.Type == model.ConversationTypeSingle && c.UserMin != nil && c.UserMax != nil:
			peer := *c.UserMin
			if peer == userID {
				peer = *c.UserMax
			}
			peerOf[c.ID] = peer
			targetUserIDs = append(targetUserIDs, peer)
		case c.Type == model.ConversationTypeGroup && c.GroupID != nil:
			groupIDs = append(groupIDs, *c.GroupID)
		}
	}

	userMap := make(map[uint64]model.User, len(targetUserIDs))
	remarkMap := make(map[uint64]string, len(targetUserIDs))
	if len(targetUserIDs) > 0 {
		var users []model.User
		if err := s.db.WithContext(ctx).Where("id IN ?", targetUserIDs).Find(&users).Error; err != nil {
			return nil, err
		}
		for _, u := range users {
			userMap[u.ID] = u
		}

		var rels []model.FriendRelation
		if err := s.db.WithContext(ctx).
			Where("user_id = ? AND friend_id IN ? AND status = 1", userID, targetUserIDs).
			Find(&rels).Error; err != nil {
			return nil, err
		}
		for _, r := range rels {
			if r.Remark != "" {
				remarkMap[r.FriendID] = r.Remark
			}
		}
	}

	groupMap := make(map[uint64]model.ChatGroup, len(groupIDs))
	if len(groupIDs) > 0 {
		var groups []model.ChatGroup
		if err := s.db.WithContext(ctx).Where("id IN ?", groupIDs).Find(&groups).Error; err != nil {
			return nil, err
		}
		for _, g := range groups {
			groupMap[g.ID] = g
		}
	}

	lastMsgMap := s.lastMessages(ctx, convIDs)

	items := make([]ListItem, 0, len(members))
	for _, m := range members {
		conv, ok := convMap[m.ConversationID]
		if !ok {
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

		// 会话名称与对端信息（单聊取对端资料且好友备注优先，群聊取群名/头像）
		if peer, isSingle := peerOf[conv.ID]; isSingle {
			item.TargetID = peer
			if u, found := userMap[peer]; found {
				item.Name = u.Nickname
				item.Avatar = u.Avatar
			}
			if remark, found := remarkMap[peer]; found {
				item.Name = remark
			}
		} else if conv.Type == model.ConversationTypeGroup && conv.GroupID != nil {
			item.TargetID = *conv.GroupID
			if g, found := groupMap[*conv.GroupID]; found {
				item.Name = g.Name
				item.Avatar = g.Avatar
			}
		}

		if last, found := lastMsgMap[conv.ID]; found {
			item.MaxSeq = last.Seq
			item.LastMsgContent = preview(last)
			t := last.CreatedAt.Format("2006-01-02 15:04:05")
			item.LastMsgAt = &t
		}
		// 已删除会话记录（清除游标覆盖全部消息）的会话不再出现在列表；
		// 空会话游标为 0，不受此过滤影响
		if m.ClearedSeq > 0 && item.MaxSeq <= m.ClearedSeq {
			continue
		}
		readSeq := max(m.LastReadSeq, m.ClearedSeq)
		item.Unread = item.MaxSeq - readSeq
		if item.Unread < 0 {
			item.Unread = 0
		}
		items = append(items, item)
	}

	// 按最新消息时间倒序（无消息的排最后）；原冒泡排序为 O(n²)
	sort.Slice(items, func(i, j int) bool { return later(items[i], items[j]) })
	return items, nil
}

// lastMessages 一次查询取回多个会话各自 seq 最大的那条消息。
//
// 先用 GROUP BY 取每个会话的 max(seq)，再用 (conversation_id, seq) 组合条件回表；
// uk_conv_seq 唯一索引保证每个会话至多命中一条，不会有歧义。
func (s *Service) lastMessages(ctx context.Context, convIDs []uint64) map[uint64]model.Message {
	result := make(map[uint64]model.Message, len(convIDs))
	if len(convIDs) == 0 {
		return result
	}

	type maxRow struct {
		ConversationID uint64
		MaxSeq         int64
	}
	var rows []maxRow
	if err := s.db.WithContext(ctx).Model(&model.Message{}).
		Select("conversation_id, MAX(seq) AS max_seq").
		Where("conversation_id IN ?", convIDs).
		Group("conversation_id").
		Scan(&rows).Error; err != nil || len(rows) == 0 {
		return result
	}

	q := s.db.WithContext(ctx).Model(&model.Message{})
	cond := s.db.Session(&gorm.Session{NewDB: true})
	for i, r := range rows {
		if i == 0 {
			cond = cond.Where("conversation_id = ? AND seq = ?", r.ConversationID, r.MaxSeq)
			continue
		}
		cond = cond.Or("conversation_id = ? AND seq = ?", r.ConversationID, r.MaxSeq)
	}

	var msgs []model.Message
	if err := q.Where(cond).Find(&msgs).Error; err != nil {
		return result
	}
	for _, msg := range msgs {
		result[msg.ConversationID] = msg
	}
	return result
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
	case model.MsgTypeRedPacket:
		return "[红包]"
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
