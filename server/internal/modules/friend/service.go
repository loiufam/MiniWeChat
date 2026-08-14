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

	// uk_from_to 唯一索引决定同方向申请至多一行，必须按「任意状态」查询复用：
	//   - 待处理 → 直接复用（幂等，不重复推送）
	//   - 已同意/已拒绝的历史行 → 重置为待处理（复活），否则重新申请会撞唯一索引（Error 1062）；
	//     删除好友时申请行已被 Delete 清除，走到这里说明是被拒行或该改动前的遗留行
	var existing model.FriendRequest
	err := s.db.WithContext(ctx).
		Where("from_user_id = ? AND to_user_id = ?", fromID, req.ToUserID).
		First(&existing).Error
	switch {
	case err == nil && existing.Status == 0:
		return &existing, nil
	case err == nil:
		if err := s.db.WithContext(ctx).Model(&existing).Updates(map[string]any{
			"status":     0,
			"message":    req.Message,
			"handled_at": nil,
			"created_at": time.Now(),
		}).Error; err != nil {
			return nil, err
		}
		existing.Status = 0
		existing.Message = req.Message
		s.pushRequest(ctx, &existing)
		return &existing, nil
	case !errors.Is(err, gorm.ErrRecordNotFound):
		return nil, err
	}

	fr := model.FriendRequest{
		FromUserID: fromID,
		ToUserID:   req.ToUserID,
		Message:    req.Message,
	}
	if err := s.db.WithContext(ctx).Create(&fr).Error; err != nil {
		return nil, err
	}
	s.pushRequest(ctx, &fr)
	return &fr, nil
}

// pushRequest 实时推送申请给接收方
func (s *Service) pushRequest(ctx context.Context, fr *model.FriendRequest) {
	var fromUser model.User
	if err := s.db.WithContext(ctx).First(&fromUser, fr.FromUserID).Error; err != nil {
		return
	}
	s.pusher.SendToUser(fr.ToUserID, gateway.EventFriendRequestNew, map[string]any{
		"requestId": fr.ID,
		"fromUser":  user.ToPublic(&fromUser),
		"message":   fr.Message,
	})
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
		info := RequestInfo{
			ID:        list[i].ID,
			FromUser:  user.ToPublic(&fromUser),
			ToUserID:  list[i].ToUserID,
			Message:   list[i].Message,
			Status:    list[i].Status,
			CreatedAt: list[i].CreatedAt.Format(time.DateTime),
		}
		if reqType == "sent" {
			// 我发出的：补充接收方资料，前端展示「向谁申请」及处理结果
			var toUser model.User
			if err := s.db.WithContext(ctx).First(&toUser, list[i].ToUserID).Error; err == nil {
				pu := user.ToPublic(&toUser)
				info.ToUser = &pu
			}
		}
		out = append(out, info)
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
	phone := ""
	if u.Phone != nil {
		phone = *u.Phone
	}
	return &FriendInfo{
		UserID:    u.ID,
		Username:  u.Username,
		Phone:     phone,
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

// Delete 删除好友：事务内双向软删好友关系 + 物理清除双方之间的申请记录。
// 申请记录随好友关系一并清理，否则被删方的「新的朋友」列表会残留「已同意」的失效记录；
// 清除后重新申请会写入全新行，不撞 uk_from_to 唯一索引
// （SendRequest 的复活逻辑兜底处理被拒行与本次改动前的遗留行）。
func (s *Service) Delete(ctx context.Context, userID, friendID uint64) error {
	err := s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		result := tx.Model(&model.FriendRelation{}).
			Where("(user_id = ? AND friend_id = ?) OR (user_id = ? AND friend_id = ?)",
				userID, friendID, friendID, userID).
			Update("status", 0)
		if result.Error != nil {
			return result.Error
		}
		return tx.Where("(from_user_id = ? AND to_user_id = ?) OR (from_user_id = ? AND to_user_id = ?)",
			userID, friendID, friendID, userID).
			Delete(&model.FriendRequest{}).Error
	})
	if err != nil {
		return err
	}
	s.pusher.SendToUser(friendID, gateway.EventFriendDeleted, map[string]any{"userId": userID})
	return nil
}

