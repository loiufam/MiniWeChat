package group

import (
	"context"
	"errors"
	"fmt"
	"time"

	"gorm.io/gorm"

	"miniwechat/server/internal/gateway"
	"miniwechat/server/internal/model"
	"miniwechat/server/internal/modules/conversation"
	"miniwechat/server/internal/modules/message"
)

var (
	ErrGroupNotFound = errors.New("group not found")
	ErrNotMember     = errors.New("not group member")
	ErrNoPermission  = errors.New("no permission")
	ErrOwnerQuit     = errors.New("owner must transfer before quit")
	ErrTargetInvalid = errors.New("target user invalid")
)

const (
	roleMember = int8(0)
	roleAdmin  = int8(1)
	roleOwner  = int8(2)
)

type Service struct {
	db      *gorm.DB
	convSvc *conversation.Service
	msgSvc  *message.Service
	pusher  gateway.Pusher
	online  func(userID uint64) bool
}

func NewService(db *gorm.DB, convSvc *conversation.Service, msgSvc *message.Service, pusher gateway.Pusher, online func(uint64) bool) *Service {
	return &Service{db: db, convSvc: convSvc, msgSvc: msgSvc, pusher: pusher, online: online}
}

// Create 建群：写群 + 群主成员 + 群会话 + 会话成员，推送建群事件
func (s *Service) Create(ctx context.Context, ownerID uint64, req CreateReq) (*GroupDetail, error) {
	// 去重并剔除创建者自身
	memberSet := map[uint64]struct{}{ownerID: {}}
	memberIDs := []uint64{ownerID}
	for _, id := range req.MemberIDs {
		if _, ok := memberSet[id]; ok {
			continue
		}
		// 只允许拉入真实存在的用户
		var cnt int64
		s.db.WithContext(ctx).Model(&model.User{}).Where("id = ? AND status = 1", id).Count(&cnt)
		if cnt == 0 {
			continue
		}
		memberSet[id] = struct{}{}
		memberIDs = append(memberIDs, id)
	}

	var g model.ChatGroup
	err := s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		g = model.ChatGroup{
			Name:        req.Name,
			Avatar:      req.Avatar,
			OwnerID:     ownerID,
			MemberCount: len(memberIDs),
		}
		if err := tx.Create(&g).Error; err != nil {
			return err
		}
		for _, uid := range memberIDs {
			role := roleMember
			if uid == ownerID {
				role = roleOwner
			}
			if err := tx.Create(&model.GroupMember{GroupID: g.ID, UserID: uid, Role: role}).Error; err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		return nil, err
	}

	// 群会话 + 会话成员
	conv, err := s.convSvc.OpenGroup(ctx, g.ID, memberIDs)
	if err != nil {
		return nil, err
	}

	// 推送建群事件给所有成员
	s.broadcast(ctx, g.ID, memberIDs, gateway.EventGroupEvent, map[string]any{
		"groupId":  g.ID,
		"type":     EventTypeCreated,
		"operator": ownerID,
	})
	// 系统消息
	s.sendSystem(ctx, conv.ID, ownerID, fmt.Sprintf("群聊「%s」创建成功", g.Name))

	return s.Detail(ctx, ownerID, g.ID)
}

// List 我加入的群
func (s *Service) List(ctx context.Context, userID uint64) ([]GroupInfo, error) {
	var members []model.GroupMember
	if err := s.db.WithContext(ctx).
		Where("user_id = ?", userID).
		Find(&members).Error; err != nil {
		return nil, err
	}
	out := make([]GroupInfo, 0, len(members))
	for _, m := range members {
		var g model.ChatGroup
		if err := s.db.WithContext(ctx).First(&g, m.GroupID).Error; err != nil || g.Status != 1 {
			continue
		}
		out = append(out, GroupInfo{
			ID:             g.ID,
			Name:           g.Name,
			Avatar:         g.Avatar,
			OwnerID:        g.OwnerID,
			Announcement:   g.Announcement,
			MemberCount:    g.MemberCount,
			ConversationID: s.convSvc.GroupConversationID(ctx, g.ID),
			MyRole:         m.Role,
		})
	}
	return out, nil
}

// Detail 群详情（含成员列表）；调用方须为群成员
func (s *Service) Detail(ctx context.Context, userID, groupID uint64) (*GroupDetail, error) {
	g, myRole, err := s.requireMember(ctx, groupID, userID)
	if err != nil {
		return nil, err
	}

	var gms []model.GroupMember
	if err := s.db.WithContext(ctx).
		Where("group_id = ?", groupID).
		Order("role DESC, joined_at ASC").
		Find(&gms).Error; err != nil {
		return nil, err
	}
	members := make([]MemberInfo, 0, len(gms))
	for _, gm := range gms {
		var u model.User
		if err := s.db.WithContext(ctx).First(&u, gm.UserID).Error; err != nil {
			continue
		}
		members = append(members, MemberInfo{
			UserID:   u.ID,
			Username: u.Username,
			Nickname: u.Nickname,
			Avatar:   u.Avatar,
			Role:     gm.Role,
			Alias:    gm.Alias,
			Online:   s.online(u.ID),
		})
	}

	return &GroupDetail{
		GroupInfo: GroupInfo{
			ID:             g.ID,
			Name:           g.Name,
			Avatar:         g.Avatar,
			OwnerID:        g.OwnerID,
			Announcement:   g.Announcement,
			MemberCount:    g.MemberCount,
			ConversationID: s.convSvc.GroupConversationID(ctx, g.ID),
			MyRole:         myRole,
		},
		Members: members,
	}, nil
}

// Update 修改群名/头像（群主或管理员）
func (s *Service) Update(ctx context.Context, userID, groupID uint64, req UpdateReq) error {
	g, role, err := s.requireMember(ctx, groupID, userID)
	if err != nil {
		return err
	}
	if role < roleAdmin {
		return ErrNoPermission
	}
	updates := map[string]any{}
	if req.Name != nil {
		updates["name"] = *req.Name
	}
	if req.Avatar != nil {
		updates["avatar"] = *req.Avatar
	}
	if len(updates) == 0 {
		return nil
	}
	if err := s.db.WithContext(ctx).Model(&model.ChatGroup{}).Where("id = ?", groupID).Updates(updates).Error; err != nil {
		return err
	}
	s.broadcastGroup(ctx, groupID, gateway.EventGroupEvent, map[string]any{
		"groupId": groupID, "type": EventTypeUpdated, "operator": userID,
	})
	if req.Name != nil && *req.Name != g.Name {
		if convID := s.convSvc.GroupConversationID(ctx, groupID); convID > 0 {
			s.sendSystem(ctx, convID, userID, fmt.Sprintf("群名已改为「%s」", *req.Name))
		}
	}
	return nil
}

// SetAnnouncement 发布公告（群主/管理员）
func (s *Service) SetAnnouncement(ctx context.Context, userID, groupID uint64, text string) error {
	_, role, err := s.requireMember(ctx, groupID, userID)
	if err != nil {
		return err
	}
	if role < roleAdmin {
		return ErrNoPermission
	}
	if err := s.db.WithContext(ctx).Model(&model.ChatGroup{}).
		Where("id = ?", groupID).Update("announcement", text).Error; err != nil {
		return err
	}
	s.broadcastGroup(ctx, groupID, gateway.EventGroupEvent, map[string]any{
		"groupId": groupID, "type": EventTypeAnnouncement, "operator": userID,
	})
	if convID := s.convSvc.GroupConversationID(ctx, groupID); convID > 0 && text != "" {
		s.sendSystem(ctx, convID, userID, "群公告已更新")
	}
	return nil
}

// Invite 邀请入群（任何成员均可邀请）
func (s *Service) Invite(ctx context.Context, userID, groupID uint64, memberIDs []uint64) error {
	g, _, err := s.requireMember(ctx, groupID, userID)
	if err != nil {
		return err
	}

	added := make([]uint64, 0, len(memberIDs))
	err = s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		for _, uid := range memberIDs {
			var cnt int64
			tx.Model(&model.User{}).Where("id = ? AND status = 1", uid).Count(&cnt)
			if cnt == 0 {
				continue
			}
			var exist int64
			tx.Model(&model.GroupMember{}).Where("group_id = ? AND user_id = ?", groupID, uid).Count(&exist)
			if exist > 0 {
				continue
			}
			if err := tx.Create(&model.GroupMember{GroupID: groupID, UserID: uid, Role: roleMember}).Error; err != nil {
				return err
			}
			added = append(added, uid)
		}
		if len(added) > 0 {
			return tx.Model(&model.ChatGroup{}).Where("id = ?", groupID).
				Update("member_count", gorm.Expr("member_count + ?", len(added))).Error
		}
		return nil
	})
	if err != nil || len(added) == 0 {
		return err
	}

	convID := s.convSvc.GroupConversationID(ctx, groupID)
	if convID > 0 {
		s.convSvc.AddMembers(ctx, convID, added)
	}
	// 通知全体（含新成员）
	s.broadcastGroup(ctx, groupID, gateway.EventGroupEvent, map[string]any{
		"groupId": groupID, "type": EventTypeInvited, "operator": userID, "target": added,
	})
	if convID > 0 {
		s.sendSystem(ctx, convID, userID, fmt.Sprintf("%s 邀请 %s 加入了群聊", s.nickname(ctx, userID), s.nicknames(ctx, added)))
	}
	_ = g
	return nil
}

// RemoveMember 移出成员（群主/管理员，且不能移出比自己权限高或相等的人）
func (s *Service) RemoveMember(ctx context.Context, userID, groupID, targetID uint64) error {
	_, role, err := s.requireMember(ctx, groupID, userID)
	if err != nil {
		return err
	}
	if role < roleAdmin {
		return ErrNoPermission
	}
	var target model.GroupMember
	if err := s.db.WithContext(ctx).
		Where("group_id = ? AND user_id = ?", groupID, targetID).
		First(&target).Error; err != nil {
		return ErrTargetInvalid
	}
	if target.Role >= role {
		return ErrNoPermission
	}

	if err := s.removeMemberTx(ctx, groupID, targetID); err != nil {
		return err
	}

	convID := s.convSvc.GroupConversationID(ctx, groupID)
	if convID > 0 {
		_ = s.convSvc.RemoveMember(ctx, convID, targetID)
	}
	// 通知全体 + 被移出者
	payload := map[string]any{
		"groupId": groupID, "type": EventTypeKicked, "operator": userID, "target": targetID,
	}
	s.broadcastGroup(ctx, groupID, gateway.EventGroupEvent, payload)
	s.pusher.SendToUser(targetID, gateway.EventGroupEvent, payload)
	if convID > 0 {
		s.sendSystem(ctx, convID, userID, fmt.Sprintf("%s 被移出群聊", s.nickname(ctx, targetID)))
	}
	return nil
}

// Quit 退群（群主需先转让）
func (s *Service) Quit(ctx context.Context, userID, groupID uint64) error {
	_, role, err := s.requireMember(ctx, groupID, userID)
	if err != nil {
		return err
	}
	if role == roleOwner {
		return ErrOwnerQuit
	}
	if err := s.removeMemberTx(ctx, groupID, userID); err != nil {
		return err
	}
	convID := s.convSvc.GroupConversationID(ctx, groupID)
	if convID > 0 {
		_ = s.convSvc.RemoveMember(ctx, convID, userID)
	}
	s.broadcastGroup(ctx, groupID, gateway.EventGroupEvent, map[string]any{
		"groupId": groupID, "type": EventTypeQuit, "operator": userID,
	})
	if convID > 0 {
		s.sendSystem(ctx, convID, userID, fmt.Sprintf("%s 退出了群聊", s.nickname(ctx, userID)))
	}
	return nil
}

// Transfer 转让群主（仅群主）
func (s *Service) Transfer(ctx context.Context, userID, groupID, targetID uint64) error {
	_, role, err := s.requireMember(ctx, groupID, userID)
	if err != nil {
		return err
	}
	if role != roleOwner {
		return ErrNoPermission
	}
	var target model.GroupMember
	if err := s.db.WithContext(ctx).
		Where("group_id = ? AND user_id = ?", groupID, targetID).
		First(&target).Error; err != nil {
		return ErrTargetInvalid
	}

	err = s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := tx.Model(&model.GroupMember{}).
			Where("group_id = ? AND user_id = ?", groupID, userID).
			Update("role", roleMember).Error; err != nil {
			return err
		}
		if err := tx.Model(&model.GroupMember{}).
			Where("group_id = ? AND user_id = ?", groupID, targetID).
			Update("role", roleOwner).Error; err != nil {
			return err
		}
		return tx.Model(&model.ChatGroup{}).Where("id = ?", groupID).Update("owner_id", targetID).Error
	})
	if err != nil {
		return err
	}
	s.broadcastGroup(ctx, groupID, gateway.EventGroupEvent, map[string]any{
		"groupId": groupID, "type": EventTypeTransferred, "operator": userID, "target": targetID,
	})
	if convID := s.convSvc.GroupConversationID(ctx, groupID); convID > 0 {
		s.sendSystem(ctx, convID, userID, fmt.Sprintf("群主已转让给 %s", s.nickname(ctx, targetID)))
	}
	return nil
}

// Dissolve 解散群（仅群主）
func (s *Service) Dissolve(ctx context.Context, userID, groupID uint64) error {
	_, role, err := s.requireMember(ctx, groupID, userID)
	if err != nil {
		return err
	}
	if role != roleOwner {
		return ErrNoPermission
	}
	members := s.memberIDs(ctx, groupID)
	convID := s.convSvc.GroupConversationID(ctx, groupID)

	err = s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := tx.Model(&model.ChatGroup{}).Where("id = ?", groupID).Update("status", 0).Error; err != nil {
			return err
		}
		if err := tx.Where("group_id = ?", groupID).Delete(&model.GroupMember{}).Error; err != nil {
			return err
		}
		if convID > 0 {
			return tx.Where("conversation_id = ?", convID).Delete(&model.ConversationMember{}).Error
		}
		return nil
	})
	if err != nil {
		return err
	}
	payload := map[string]any{"groupId": groupID, "type": EventTypeDissolved, "operator": userID}
	for _, uid := range members {
		s.pusher.SendToUser(uid, gateway.EventGroupEvent, payload)
	}
	return nil
}

// SetAlias 修改我的群昵称
func (s *Service) SetAlias(ctx context.Context, userID, groupID uint64, alias string) error {
	_, _, err := s.requireMember(ctx, groupID, userID)
	if err != nil {
		return err
	}
	return s.db.WithContext(ctx).Model(&model.GroupMember{}).
		Where("group_id = ? AND user_id = ?", groupID, userID).
		Update("alias", alias).Error
}

// ---------- 内部辅助 ----------

// requireMember 返回群（正常状态）与调用者角色，非成员/群不存在返回错误
func (s *Service) requireMember(ctx context.Context, groupID, userID uint64) (*model.ChatGroup, int8, error) {
	var g model.ChatGroup
	if err := s.db.WithContext(ctx).First(&g, groupID).Error; err != nil || g.Status != 1 {
		return nil, 0, ErrGroupNotFound
	}
	var gm model.GroupMember
	if err := s.db.WithContext(ctx).
		Where("group_id = ? AND user_id = ?", groupID, userID).
		First(&gm).Error; err != nil {
		return nil, 0, ErrNotMember
	}
	return &g, gm.Role, nil
}

// removeMemberTx 删除成员并递减成员数
func (s *Service) removeMemberTx(ctx context.Context, groupID, userID uint64) error {
	return s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := tx.Where("group_id = ? AND user_id = ?", groupID, userID).
			Delete(&model.GroupMember{}).Error; err != nil {
			return err
		}
		return tx.Model(&model.ChatGroup{}).Where("id = ? AND member_count > 0", groupID).
			Update("member_count", gorm.Expr("member_count - 1")).Error
	})
}

func (s *Service) memberIDs(ctx context.Context, groupID uint64) []uint64 {
	var ids []uint64
	s.db.WithContext(ctx).Model(&model.GroupMember{}).
		Where("group_id = ?", groupID).Pluck("user_id", &ids)
	return ids
}

// broadcastGroup 向群当前全体成员推送事件
func (s *Service) broadcastGroup(ctx context.Context, groupID uint64, event string, data any) {
	for _, uid := range s.memberIDs(ctx, groupID) {
		s.pusher.SendToUser(uid, event, data)
	}
}

// broadcast 向指定成员集合推送事件
func (s *Service) broadcast(_ context.Context, _ uint64, memberIDs []uint64, event string, data any) {
	for _, uid := range memberIDs {
		s.pusher.SendToUser(uid, event, data)
	}
}

// sendSystem 在群会话内落一条系统消息并推送给在线成员
func (s *Service) sendSystem(ctx context.Context, convID, operatorID uint64, text string) {
	msg, _, err := s.msgSvc.Send(ctx, message.SendInput{
		ConversationID: convID,
		SenderID:       operatorID,
		MsgType:        model.MsgTypeSystem,
		Content:        text,
		ReqID:          fmt.Sprintf("sys-%d-%d", convID, time.Now().UnixNano()),
	})
	if err != nil {
		return
	}
	payload := map[string]any{
		"msgId": msg.ID, "conversationId": msg.ConversationID, "seq": msg.Seq,
		"senderId": msg.SenderID, "msgType": msg.MsgType, "content": msg.Content,
		"createdAt": msg.CreatedAt.Format("2006-01-02 15:04:05"),
	}
	for _, uid := range s.convSvc.MemberIDs(ctx, convID) {
		s.pusher.SendToUser(uid, gateway.EventMessageNew, payload)
	}
}

func (s *Service) nickname(ctx context.Context, userID uint64) string {
	var u model.User
	if err := s.db.WithContext(ctx).First(&u, userID).Error; err != nil {
		return "某用户"
	}
	return u.Nickname
}

func (s *Service) nicknames(ctx context.Context, ids []uint64) string {
	names := ""
	for i, id := range ids {
		if i > 0 {
			names += "、"
		}
		names += s.nickname(ctx, id)
	}
	return names
}
