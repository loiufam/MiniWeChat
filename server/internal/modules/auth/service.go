package auth

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"time"

	"github.com/redis/go-redis/v9"
	"golang.org/x/crypto/bcrypt"
	"gorm.io/gorm"

	"miniwechat/server/internal/config"
	"miniwechat/server/internal/model"
	jwtpkg "miniwechat/server/internal/pkg/jwt"
)

var (
	ErrUsernameExists    = errors.New("username exists")
	ErrPhoneExists       = errors.New("phone exists")
	ErrInvalidCredential = errors.New("invalid credential")
	ErrInvalidRefresh    = errors.New("invalid refresh token")
	ErrUserDisabled      = errors.New("user disabled")
)

type Service struct {
	db     *gorm.DB
	rdb    *redis.Client
	jwtCfg config.JWTConfig
}

func NewService(db *gorm.DB, rdb *redis.Client, jwtCfg config.JWTConfig) *Service {
	return &Service{db: db, rdb: rdb, jwtCfg: jwtCfg}
}

func (s *Service) accessTTL() time.Duration {
	return time.Duration(s.jwtCfg.AccessExpireMinutes) * time.Minute
}

func (s *Service) refreshTTL() time.Duration {
	return time.Duration(s.jwtCfg.RefreshExpireDays) * 24 * time.Hour
}

// Register 注册：用户名唯一（可选手机号唯一） + bcrypt 存密码
func (s *Service) Register(ctx context.Context, req RegisterReq) (uint64, error) {
	var count int64
	if err := s.db.WithContext(ctx).Model(&model.User{}).Where("username = ?", req.Username).Count(&count).Error; err != nil {
		return 0, err
	}
	if count > 0 {
		return 0, ErrUsernameExists
	}

	var phone *string
	if req.Phone != "" {
		var pc int64
		if err := s.db.WithContext(ctx).Model(&model.User{}).Where("phone = ?", req.Phone).Count(&pc).Error; err != nil {
			return 0, err
		}
		if pc > 0 {
			return 0, ErrPhoneExists
		}
		p := req.Phone
		phone = &p
	}

	hash, err := bcrypt.GenerateFromPassword([]byte(req.Password), bcrypt.DefaultCost)
	if err != nil {
		return 0, err
	}

	user := model.User{
		Username:     req.Username,
		Phone:        phone,
		Nickname:     req.Nickname,
		PasswordHash: string(hash),
	}
	if err := s.db.WithContext(ctx).Create(&user).Error; err != nil {
		return 0, err
	}
	return user.ID, nil
}

// Login 登录：账号或手机号 + 密码，签发 access/refresh，写登录会话
func (s *Service) Login(ctx context.Context, req LoginReq, ip string) (*TokenResp, error) {
	var user model.User
	err := s.db.WithContext(ctx).
		Where("username = ? OR phone = ?", req.Username, req.Username).
		First(&user).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, ErrInvalidCredential
	}
	if err != nil {
		return nil, err
	}
	if user.Status != 1 {
		return nil, ErrUserDisabled
	}
	if bcrypt.CompareHashAndPassword([]byte(user.PasswordHash), []byte(req.Password)) != nil {
		return nil, ErrInvalidCredential
	}

	device := req.Device
	if device == "" {
		device = "pc"
	}
	return s.issueTokens(ctx, &user, device, ip)
}

// Refresh 刷新令牌：校验会话后旋转（旧 refresh 作废，签发新令牌对）
func (s *Service) Refresh(ctx context.Context, refreshToken string) (*TokenResp, error) {
	hash := hashToken(refreshToken)

	var session model.LoginSession
	err := s.db.WithContext(ctx).
		Where("refresh_token_hash = ? AND expired_at > ?", hash, time.Now()).
		First(&session).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, ErrInvalidRefresh
	}
	if err != nil {
		return nil, err
	}

	var user model.User
	if err := s.db.WithContext(ctx).First(&user, session.UserID).Error; err != nil {
		return nil, err
	}
	if user.Status != 1 {
		return nil, ErrUserDisabled
	}

	// 旋转：删除旧会话
	s.dropSession(ctx, &session)

	return s.issueTokens(ctx, &user, session.Device, session.IP)
}

// Logout 退出：删除会话与 Redis 状态
func (s *Service) Logout(ctx context.Context, refreshToken string) error {
	hash := hashToken(refreshToken)
	var session model.LoginSession
	err := s.db.WithContext(ctx).Where("refresh_token_hash = ?", hash).First(&session).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil // 幂等：已退出视为成功
	}
	if err != nil {
		return err
	}
	s.dropSession(ctx, &session)
	return nil
}

// issueTokens 签发令牌对并持久化会话
func (s *Service) issueTokens(ctx context.Context, user *model.User, device, ip string) (*TokenResp, error) {
	accessToken, err := jwtpkg.GenerateAccessToken(s.jwtCfg.Secret, user.ID, s.accessTTL())
	if err != nil {
		return nil, err
	}

	refreshToken, err := randomToken()
	if err != nil {
		return nil, err
	}
	hash := hashToken(refreshToken)

	session := model.LoginSession{
		UserID:           user.ID,
		Device:           device,
		RefreshTokenHash: hash,
		IP:               ip,
		ExpiredAt:        time.Now().Add(s.refreshTTL()),
	}
	if err := s.db.WithContext(ctx).Create(&session).Error; err != nil {
		return nil, err
	}

	redisKey := refreshKey(user.ID, device)
	if err := s.rdb.Set(ctx, redisKey, hash, s.refreshTTL()).Err(); err != nil {
		return nil, err
	}

	return &TokenResp{
		AccessToken:  accessToken,
		RefreshToken: refreshToken,
		ExpiresIn:    int64(s.accessTTL().Seconds()),
		UserInfo: UserInfo{
			ID:        user.ID,
			Username:  user.Username,
			Phone:     phoneStr(user.Phone),
			Nickname:  user.Nickname,
			Avatar:    user.Avatar,
			Gender:    user.Gender,
			Signature: user.Signature,
		},
	}, nil
}

func phoneStr(p *string) string {
	if p == nil {
		return ""
	}
	return *p
}

func (s *Service) dropSession(ctx context.Context, session *model.LoginSession) {
	_ = s.db.WithContext(ctx).Delete(session).Error
	_ = s.rdb.Del(ctx, refreshKey(session.UserID, session.Device)).Err()
}

func refreshKey(userID uint64, device string) string {
	return fmt.Sprintf("auth:refresh:%d:%s", userID, device)
}

func hashToken(token string) string {
	sum := sha256.Sum256([]byte(token))
	return hex.EncodeToString(sum[:])
}

func randomToken() (string, error) {
	buf := make([]byte, 32)
	if _, err := rand.Read(buf); err != nil {
		return "", err
	}
	return hex.EncodeToString(buf), nil
}
