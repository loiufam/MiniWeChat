package user

import (
	"errors"
	"net/http"
	"strconv"

	"github.com/gin-gonic/gin"

	"miniwechat/server/internal/pkg/errcode"
	"miniwechat/server/internal/pkg/middleware"
	"miniwechat/server/internal/pkg/response"
)

type Handler struct {
	svc *Service
}

func NewHandler(svc *Service) *Handler {
	return &Handler{svc: svc}
}

// RegisterRoutes 挂载 /user 路由（需鉴权）
func (h *Handler) RegisterRoutes(rg *gin.RouterGroup) {
	g := rg.Group("/user")
	g.GET("/me", h.me)
	g.PUT("/me", h.updateMe)
	g.PUT("/me/password", h.changePassword)
	g.GET("/search", h.search)
	g.GET("/:id", h.getByID)
}

func (h *Handler) me(c *gin.Context) {
	user, err := h.svc.GetByID(c.Request.Context(), middleware.UserID(c))
	if err != nil {
		response.Fail(c, http.StatusNotFound, errcode.NotFound)
		return
	}
	response.OK(c, ToPublic(user))
}

func (h *Handler) updateMe(c *gin.Context) {
	var req UpdateMeReq
	if err := c.ShouldBindJSON(&req); err != nil {
		response.FailMsg(c, http.StatusBadRequest, errcode.BadRequest, err.Error())
		return
	}
	user, err := h.svc.UpdateMe(c.Request.Context(), middleware.UserID(c), req)
	if errors.Is(err, ErrNothingToUpdate) {
		response.FailMsg(c, http.StatusBadRequest, errcode.BadRequest, "没有需要修改的字段")
		return
	}
	if errors.Is(err, ErrPhoneExists) {
		response.FailMsg(c, http.StatusConflict, errcode.BadRequest, "手机号已被其他账号使用")
		return
	}
	if err != nil {
		response.Fail(c, http.StatusInternalServerError, errcode.Internal)
		return
	}
	response.OK(c, ToPublic(user))
}

func (h *Handler) changePassword(c *gin.Context) {
	var req ChangePasswordReq
	if err := c.ShouldBindJSON(&req); err != nil {
		response.FailMsg(c, http.StatusBadRequest, errcode.BadRequest, err.Error())
		return
	}
	err := h.svc.ChangePassword(c.Request.Context(), middleware.UserID(c), req)
	if errors.Is(err, ErrWrongPassword) {
		response.FailMsg(c, http.StatusBadRequest, errcode.BadRequest, "原密码错误")
		return
	}
	if err != nil {
		response.Fail(c, http.StatusInternalServerError, errcode.Internal)
		return
	}
	response.OK(c, nil)
}

func (h *Handler) search(c *gin.Context) {
	keyword := c.Query("keyword")
	if keyword == "" {
		response.FailMsg(c, http.StatusBadRequest, errcode.BadRequest, "keyword 不能为空")
		return
	}
	users, err := h.svc.Search(c.Request.Context(), keyword)
	if err != nil {
		response.Fail(c, http.StatusInternalServerError, errcode.Internal)
		return
	}
	response.OK(c, users)
}

func (h *Handler) getByID(c *gin.Context) {
	id, err := strconv.ParseUint(c.Param("id"), 10, 64)
	if err != nil {
		response.FailMsg(c, http.StatusBadRequest, errcode.BadRequest, "id 非法")
		return
	}
	user, err := h.svc.GetByID(c.Request.Context(), id)
	if errors.Is(err, ErrUserNotFound) {
		response.Fail(c, http.StatusNotFound, errcode.NotFound)
		return
	}
	if err != nil {
		response.Fail(c, http.StatusInternalServerError, errcode.Internal)
		return
	}
	response.OK(c, ToPublic(user))
}
