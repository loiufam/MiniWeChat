package friend

import (
	"context"
	"errors"
	"time"

	"gorm.io/gorm"

	"miniwechat/server/internal/gateway"
	"miniwechat/server/internal/model"
	"miniwechat/server/internal/modules/user"
)

var (
	ErrAlreadyFriend    = errors.New("already friend")
	ErrRequestPending   = errors.New("request already pending")
	ErrRequestNotFound  = errors.New("request not found")
	ErrCannotAddSelf    = errors.New("cannot add yourself")
	ErrNotFriend        = errors.New("not friend")
	ErrRequestorInvalid = errors.New("target user invalid")
)

type Service struct {
	db     *gorm.DB
	pusher gateway.Pusher
	online func(userID uint64) bool
}

func NewService(db *gorm.DB, pusher gateway.Pusher, online func(uint64) bool) *Service {
	return &Service{db: db, pusher: pusher, online: online}
}

// IsFriend 双向行任其一存在即为好友（写时两行都插）
func (s *Service) IsFriend(ctx context.Context, userID, friendID uint64) bool {
	var count int64
	s.db.WithContext(ctx).Model(&model.FriendRelation{}).
		Where("user_id = ? AND friend_id = ? AND status = 1", userID, friendID).
		Count(&count)
	return count > 0
}

// SendRequest 发起好友申请
func (s *Service) SendRequest(ctx context.Context, fromID uint64, req SendRequestReq) (*model.FriendRequest, error) {
	if fromID == req.ToUserID {
		return nil, ErrCannotAddSelf
	}
	var target model.User
	if err := s.db.WithContext(ctx).First(&target, req.ToUserID).Error; err != nil {
		return nil, ErrRequestorInvalid
	}
	if s.IsFriend(ctx, fromID, req.ToUserID) {
		return nil, ErrAlreadyFriend
	}

	// 已有待处理申请则直接复用（幂等）
	var existing model.FriendRequest
	err := s.db.WithContext(ctx).
		Where("from_user_id = ? AND to_user_id = ? AND status = 0", fromID, req.ToUserID).
		First(&existing).Error
	if err == nil {
		return &existing, nil
	}

	fr := model.FriendRequest{
		FromUserID: fromID,
		ToUserID:   req.ToUserID,
		Message:    req.Message,
	}
	if err := s.db.WithContext(ctx).Create(&fr).Error; err != nil {
		return nil, err
	}

	// 实时推送给接收方
	var fromUser model.User
	if err := s.db.WithContext(ctx).First(&fromUser, fromID).Error; err == nil {
		s.pusher.SendToUser(req.ToUserID, gateway.EventFriendRequestNew, map[string]any{
			"requestId": fr.ID,
			"fromUser":  user.ToPublic(&fromUser),
			"message":   fr.Message,
		})
	}
	return &fr, nil
}

// ListRequests 申请列表：type=received(我收到的) | sent(我发出的)
func (s *Service) ListRequests(ctx context.Context, userID uint64, reqType string) ([]RequestInfo, error) {
	var list []model.FriendRequest
	q := s.db.WithContext(ctx).Order("id DESC").Limit(50)
	if reqType == "sent" {
		q = q.Where("from_user_id = ?", userID)
	} else {
		q = q.Where("to_user_id = ?", userID)
	}
	if err := q.Find(&list).Error; err != nil {
		return nil, err
	}

	out := make([]RequestInfo, 0, len(list))
	for i := range list {
		var fromUser model.User
		if err := s.db.WithContext(ctx).First(&fromUser, list[i].FromUserID).Error; err != nil {
			continue
		}
		out = append(out, RequestInfo{
			ID:        list[i].ID,
			FromUser:  user.ToPublic(&fromUser),
			ToUserID:  list[i].ToUserID,
			Message:   list[i].Message,
			Status:    list[i].Status,
			CreatedAt: list[i].CreatedAt.Format(time.DateTime),
		})
	}
	return out, nil
}

// HandleRequest 处理申请（仅接收方可操作）
func (s *Service) HandleRequest(ctx context.Context, userID, requestID uint64, action string) error {
	var fr model.FriendRequest
	err := s.db.WithContext(ctx).First(&fr, requestID).Error
	if errors.Is(err, gorm.ErrRecordNotFound) || fr.ToUserID != userID {
		return ErrRequestNotFound
	}
	if err != nil {
		return err
	}
	if fr.Status != 0 {
		return ErrRequestNotFound
	}

	now := time.Now()
	if action == "reject" {
		return s.db.WithContext(ctx).Model(&fr).
			Updates(map[string]any{"status": 2, "handled_at": now}).Error
	}

	// 同意：事务内写双向好友关系
	err = s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := tx.Model(&fr).Updates(map[string]any{"status": 1, "handled_at": now}).Error; err != nil {
			return err
		}
		relations := []model.FriendRelation{
			{UserID: fr.FromUserID, FriendID: fr.ToUserID},
			{UserID: fr.ToUserID, FriendID: fr.FromUserID},
		}
		for _, r := range relations {
			// 曾被删除则复活，否则新建
			result := tx.Model(&model.FriendRelation{}).
				Where("user_id = ? AND friend_id = ?", r.UserID, r.FriendID).
				Update("status", 1)
			if result.Error != nil {
				return result.Error
			}
			if result.RowsAffected == 0 {
				if err := tx.Create(&r).Error; err != nil {
					return err
				}
			}
		}
		return nil
	})
	if err != nil {
		return err
	}

	// 通知发起方：申请被同意
	info, err := s.buildFriendInfo(ctx, fr.FromUserID, fr.ToUserID)
	if err == nil {
		s.pusher.SendToUser(fr.FromUserID, gateway.EventFriendRequestAgreed, map[string]any{
			"friendUser": info,
		})
	}
	return nil
}

// List 好友列表（含在线状态）
func (s *Service) List(ctx context.Context, userID uint64) ([]FriendInfo, error) {
	var relations []model.FriendRelation
	if err := s.db.WithContext(ctx).
		Where("user_id = ? AND status = 1", userID).
		Find(&relations).Error; err != nil {
		return nil, err
	}

	out := make([]FriendInfo, 0, len(relations))
	for _, r := range relations {
		info, err := s.buildFriendInfo(ctx, userID, r.FriendID)
		if err != nil {
			continue
		}
		out = append(out, *info)
	}
	return out, nil
}

func (s *Service) buildFriendInfo(ctx context.Context, ownerID, friendID uint64) (*FriendInfo, error) {
	var u model.User
	if err := s.db.WithContext(ctx).First(&u, friendID).Error; err != nil {
		return nil, err
	}
	var remark string
	var rel model.FriendRelation
	if err := s.db.WithContext(ctx).
		Where("user_id = ? AND friend_id = ?", ownerID, friendID).
		First(&rel).Error; err == nil {
		remark = rel.Remark
	}
	return &FriendInfo{
		UserID:    u.ID,
		Username:  u.Username,
		Nickname:  u.Nickname,
		Avatar:    u.Avatar,
		Signature: u.Signature,
		Remark:    remark,
		Online:    s.online(friendID),
	}, nil
}

// SetRemark 设置好友备注
func (s *Service) SetRemark(ctx context.Context, userID, friendID uint64, remark string) error {
	result := s.db.WithContext(ctx).Model(&model.FriendRelation{}).
		Where("user_id = ? AND friend_id = ? AND status = 1", userID, friendID).
		Update("remark", remark)
	if result.Error != nil {
		return result.Error
	}
	if result.RowsAffected == 0 {
		return ErrNotFriend
	}
	return nil
}

// Delete 删除好友（双向软删），并通知对方
func (s *Service) Delete(ctx context.Context, userID, friendID uint64) error {
	result := s.db.WithContext(ctx).Model(&model.FriendRelation{}).
		Where("(user_id = ? AND friend_id = ?) OR (user_id = ? AND friend_id = ?)",
			userID, friendID, friendID, userID).
		Update("status", 0)
	if result.Error != nil {
		return result.Error
	}
	s.pusher.SendToUser(friendID, gateway.EventFriendDeleted, map[string]any{"userId": userID})
	return nil
}

