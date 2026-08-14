package auth

import (
	"errors"
	"net/http"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/redis/go-redis/v9"

	"miniwechat/server/internal/pkg/errcode"
	"miniwechat/server/internal/pkg/ratelimit"
	"miniwechat/server/internal/pkg/response"
)

type Handler struct {
	svc *Service
	rdb *redis.Client
}

func NewHandler(svc *Service, rdb *redis.Client) *Handler {
	return &Handler{svc: svc, rdb: rdb}
}

// RegisterRoutes 挂载 /auth 路由（无需鉴权）
func (h *Handler) RegisterRoutes(rg *gin.RouterGroup) {
	g := rg.Group("/auth")
	g.POST("/register", h.register)
	g.POST("/login", h.login)
	g.POST("/refresh", h.refresh)
	g.POST("/logout", h.logout)
}

func (h *Handler) register(c *gin.Context) {
	var req RegisterReq
	if err := c.ShouldBindJSON(&req); err != nil {
		response.FailMsg(c, http.StatusBadRequest, errcode.BadRequest, err.Error())
		return
	}
	userID, err := h.svc.Register(c.Request.Context(), req)
	if errors.Is(err, ErrUsernameExists) {
		response.Fail(c, http.StatusConflict, errcode.UsernameExists)
		return
	}
	if errors.Is(err, ErrPhoneExists) {
		response.FailMsg(c, http.StatusConflict, errcode.UsernameExists, "手机号已被注册")
		return
	}
	if err != nil {
		response.Fail(c, http.StatusInternalServerError, errcode.Internal)
		return
	}
	response.OK(c, gin.H{"userId": userID})
}

func (h *Handler) login(c *gin.Context) {
	// 登录限流：10 次/分钟/IP
	allowed, _ := ratelimit.Allow(c.Request.Context(), h.rdb,
		"ratelimit:login:"+c.ClientIP(), 10, time.Minute)
	if !allowed {
		response.Fail(c, http.StatusTooManyRequests, errcode.RateLimited)
		return
	}

	var req LoginReq
	if err := c.ShouldBindJSON(&req); err != nil {
		response.FailMsg(c, http.StatusBadRequest, errcode.BadRequest, err.Error())
		return
	}
	resp, err := h.svc.Login(c.Request.Context(), req, c.ClientIP())
	if errors.Is(err, ErrInvalidCredential) {
		response.FailMsg(c, http.StatusBadRequest, errcode.BadRequest, "用户名或密码错误")
		return
	}
	if errors.Is(err, ErrUserDisabled) {
		response.Fail(c, http.StatusForbidden, errcode.Forbidden)
		return
	}
	if err != nil {
		response.Fail(c, http.StatusInternalServerError, errcode.Internal)
		return
	}
	response.OK(c, resp)
}

func (h *Handler) refresh(c *gin.Context) {
	var req RefreshReq
	if err := c.ShouldBindJSON(&req); err != nil {
		response.FailMsg(c, http.StatusBadRequest, errcode.BadRequest, err.Error())
		return
	}
	resp, err := h.svc.Refresh(c.Request.Context(), req.RefreshToken)
	if errors.Is(err, ErrInvalidRefresh) || errors.Is(err, ErrUserDisabled) {
		response.Fail(c, http.StatusUnauthorized, errcode.Unauthorized)
		return
	}
	if err != nil {
		response.Fail(c, http.StatusInternalServerError, errcode.Internal)
		return
	}
	response.OK(c, resp)
}

func (h *Handler) logout(c *gin.Context) {
	var req LogoutReq
	if err := c.ShouldBindJSON(&req); err != nil {
		response.FailMsg(c, http.StatusBadRequest, errcode.BadRequest, err.Error())
		return
	}
	if err := h.svc.Logout(c.Request.Context(), req.RefreshToken); err != nil {
		response.Fail(c, http.StatusInternalServerError, errcode.Internal)
		return
	}
	response.OK(c, nil)
}
