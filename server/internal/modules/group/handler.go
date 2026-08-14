package group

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

// RegisterRoutes 挂载 /group 路由（需鉴权）
func (h *Handler) RegisterRoutes(rg *gin.RouterGroup) {
	g := rg.Group("/group")
	g.POST("", h.create)
	g.GET("/list", h.list)
	g.GET("/:id", h.detail)
	g.PUT("/:id", h.update)
	g.PUT("/:id/announcement", h.announcement)
	g.POST("/:id/invite", h.invite)
	g.DELETE("/:id/member/:userId", h.removeMember)
	g.POST("/:id/quit", h.quit)
	g.POST("/:id/transfer", h.transfer)
	g.DELETE("/:id", h.dissolve)
	g.PUT("/:id/alias", h.alias)
}

func groupID(c *gin.Context) uint64 {
	id, _ := strconv.ParseUint(c.Param("id"), 10, 64)
	return id
}

// mapErr 将业务错误映射为 HTTP 响应，返回是否已处理
func mapErr(c *gin.Context, err error) bool {
	switch {
	case err == nil:
		return false
	case errors.Is(err, ErrGroupNotFound):
		response.Fail(c, http.StatusNotFound, errcode.NotFound)
	case errors.Is(err, ErrNotMember):
		response.Fail(c, http.StatusConflict, errcode.NotConversationMember)
	case errors.Is(err, ErrNoPermission):
		response.Fail(c, http.StatusForbidden, errcode.Forbidden)
	case errors.Is(err, ErrOwnerQuit):
		response.FailMsg(c, http.StatusBadRequest, errcode.BadRequest, "群主需先转让群主再退群")
	case errors.Is(err, ErrTargetInvalid):
		response.FailMsg(c, http.StatusBadRequest, errcode.BadRequest, "目标成员无效")
	default:
		response.Fail(c, http.StatusInternalServerError, errcode.Internal)
	}
	return true
}

func (h *Handler) create(c *gin.Context) {
	var req CreateReq
	if err := c.ShouldBindJSON(&req); err != nil {
		response.FailMsg(c, http.StatusBadRequest, errcode.BadRequest, err.Error())
		return
	}
	detail, err := h.svc.Create(c.Request.Context(), middleware.UserID(c), req)
	if mapErr(c, err) {
		return
	}
	response.OK(c, detail)
}

func (h *Handler) list(c *gin.Context) {
	items, err := h.svc.List(c.Request.Context(), middleware.UserID(c))
	if mapErr(c, err) {
		return
	}
	response.OK(c, items)
}

func (h *Handler) detail(c *gin.Context) {
	detail, err := h.svc.Detail(c.Request.Context(), middleware.UserID(c), groupID(c))
	if mapErr(c, err) {
		return
	}
	response.OK(c, detail)
}

func (h *Handler) update(c *gin.Context) {
	var req UpdateReq
	if err := c.ShouldBindJSON(&req); err != nil {
		response.FailMsg(c, http.StatusBadRequest, errcode.BadRequest, err.Error())
		return
	}
	if mapErr(c, h.svc.Update(c.Request.Context(), middleware.UserID(c), groupID(c), req)) {
		return
	}
	response.OK(c, nil)
}

func (h *Handler) announcement(c *gin.Context) {
	var req AnnouncementReq
	if err := c.ShouldBindJSON(&req); err != nil {
		response.FailMsg(c, http.StatusBadRequest, errcode.BadRequest, err.Error())
		return
	}
	if mapErr(c, h.svc.SetAnnouncement(c.Request.Context(), middleware.UserID(c), groupID(c), req.Announcement)) {
		return
	}
	response.OK(c, nil)
}

func (h *Handler) invite(c *gin.Context) {
	var req InviteReq
	if err := c.ShouldBindJSON(&req); err != nil {
		response.FailMsg(c, http.StatusBadRequest, errcode.BadRequest, err.Error())
		return
	}
	if mapErr(c, h.svc.Invite(c.Request.Context(), middleware.UserID(c), groupID(c), req.MemberIDs)) {
		return
	}
	response.OK(c, nil)
}

func (h *Handler) removeMember(c *gin.Context) {
	targetID, _ := strconv.ParseUint(c.Param("userId"), 10, 64)
	if mapErr(c, h.svc.RemoveMember(c.Request.Context(), middleware.UserID(c), groupID(c), targetID)) {
		return
	}
	response.OK(c, nil)
}

func (h *Handler) quit(c *gin.Context) {
	if mapErr(c, h.svc.Quit(c.Request.Context(), middleware.UserID(c), groupID(c))) {
		return
	}
	response.OK(c, nil)
}

func (h *Handler) transfer(c *gin.Context) {
	var req TransferReq
	if err := c.ShouldBindJSON(&req); err != nil {
		response.FailMsg(c, http.StatusBadRequest, errcode.BadRequest, err.Error())
		return
	}
	if mapErr(c, h.svc.Transfer(c.Request.Context(), middleware.UserID(c), groupID(c), req.UserID)) {
		return
	}
	response.OK(c, nil)
}

func (h *Handler) dissolve(c *gin.Context) {
	if mapErr(c, h.svc.Dissolve(c.Request.Context(), middleware.UserID(c), groupID(c))) {
		return
	}
	response.OK(c, nil)
}

func (h *Handler) alias(c *gin.Context) {
	var req AliasReq
	if err := c.ShouldBindJSON(&req); err != nil {
		response.FailMsg(c, http.StatusBadRequest, errcode.BadRequest, err.Error())
		return
	}
	if mapErr(c, h.svc.SetAlias(c.Request.Context(), middleware.UserID(c), groupID(c), req.Alias)) {
		return
	}
	response.OK(c, nil)
}
