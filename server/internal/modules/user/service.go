package user

import (
	"context"
	"errors"

	"golang.org/x/crypto/bcrypt"
	"gorm.io/gorm"

	"miniwechat/server/internal/model"
)

var (
	ErrUserNotFound    = errors.New("user not found")
	ErrWrongPassword   = errors.New("wrong old password")
	ErrNothingToUpdate = errors.New("nothing to update")
	ErrPhoneExists     = errors.New("phone exists")
)

type Service struct {
	db *gorm.DB
}

func NewService(db *gorm.DB) *Service {
	return &Service{db: db}
}

func (s *Service) GetByID(ctx context.Context, id uint64) (*model.User, error) {
	var user model.User
	err := s.db.WithContext(ctx).First(&user, id).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, ErrUserNotFound
	}
	if err != nil {
		return nil, err
	}
	return &user, nil
}

func (s *Service) UpdateMe(ctx context.Context, id uint64, req UpdateMeReq) (*model.User, error) {
	updates := map[string]any{}
	if req.Nickname != nil {
		updates["nickname"] = *req.Nickname
	}
	if req.Avatar != nil {
		updates["avatar"] = *req.Avatar
	}
	if req.Signature != nil {
		updates["signature"] = *req.Signature
	}
	if req.Gender != nil {
		updates["gender"] = *req.Gender
	}
	if req.Phone != nil {
		if *req.Phone == "" {
			updates["phone"] = nil
		} else {
			var pc int64
			if err := s.db.WithContext(ctx).Model(&model.User{}).
				Where("phone = ? AND id <> ?", *req.Phone, id).Count(&pc).Error; err != nil {
				return nil, err
			}
			if pc > 0 {
				return nil, ErrPhoneExists
			}
			updates["phone"] = *req.Phone
		}
	}
	if len(updates) == 0 {
		return nil, ErrNothingToUpdate
	}

	result := s.db.WithContext(ctx).Model(&model.User{}).Where("id = ?", id).Updates(updates)
	if result.Error != nil {
		return nil, result.Error
	}
	return s.GetByID(ctx, id)
}

// ChangePassword 修改密码；成功后删除全部登录会话，强制重新登录
func (s *Service) ChangePassword(ctx context.Context, id uint64, req ChangePasswordReq) error {
	user, err := s.GetByID(ctx, id)
	if err != nil {
		return err
	}
	if bcrypt.CompareHashAndPassword([]byte(user.PasswordHash), []byte(req.OldPassword)) != nil {
		return ErrWrongPassword
	}

	hash, err := bcrypt.GenerateFromPassword([]byte(req.NewPassword), bcrypt.DefaultCost)
	if err != nil {
		return err
	}
	return s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := tx.Model(&model.User{}).Where("id = ?", id).Update("password_hash", string(hash)).Error; err != nil {
			return err
		}
		return tx.Where("user_id = ?", id).Delete(&model.LoginSession{}).Error
	})
}

// Search 按账号/昵称/手机号模糊搜索（加好友场景），上限 20 条
func (s *Service) Search(ctx context.Context, keyword string) ([]PublicUser, error) {
	var users []model.User
	like := "%" + keyword + "%"
	err := s.db.WithContext(ctx).
		Where("status = 1 AND (username LIKE ? OR nickname LIKE ? OR phone LIKE ?)", like, like, like).
		Limit(20).
		Find(&users).Error
	if err != nil {
		return nil, err
	}
	return toPublic(users), nil
}

func ToPublic(u *model.User) PublicUser {
	phone := ""
	if u.Phone != nil {
		phone = *u.Phone
	}
	return PublicUser{
		ID:        u.ID,
		Username:  u.Username,
		Phone:     phone,
		Nickname:  u.Nickname,
		Avatar:    u.Avatar,
		Gender:    u.Gender,
		Signature: u.Signature,
	}
}

func toPublic(users []model.User) []PublicUser {
	out := make([]PublicUser, 0, len(users))
	for i := range users {
		out = append(out, ToPublic(&users[i]))
	}
	return out
}
