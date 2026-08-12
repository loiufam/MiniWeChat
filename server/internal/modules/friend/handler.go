package friend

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

// RegisterRoutes 挂载 /friend 路由（需鉴权）
func (h *Handler) RegisterRoutes(rg *gin.RouterGroup) {
	g := rg.Group("/friend")
	g.GET("/list", h.list)
	g.POST("/request", h.sendRequest)
	g.GET("/request/list", h.requestList)
	g.PUT("/request/:id", h.handleRequest)
	g.PUT("/:friendId/remark", h.setRemark)
	g.DELETE("/:friendId", h.delete)
}

func (h *Handler) list(c *gin.Context) {
	friends, err := h.svc.List(c.Request.Context(), middleware.UserID(c))
	if err != nil {
		response.Fail(c, http.StatusInternalServerError, errcode.Internal)
		return
	}
	response.OK(c, friends)
}

func (h *Handler) sendRequest(c *gin.Context) {
	var req SendRequestReq
	if err := c.ShouldBindJSON(&req); err != nil {
		response.FailMsg(c, http.StatusBadRequest, errcode.BadRequest, err.Error())
		return
	}
	fr, err := h.svc.SendRequest(c.Request.Context(), middleware.UserID(c), req)
	switch {
	case errors.Is(err, ErrAlreadyFriend):
		response.Fail(c, http.StatusConflict, errcode.AlreadyFriend)
	case errors.Is(err, ErrCannotAddSelf):
		response.FailMsg(c, http.StatusBadRequest, errcode.BadRequest, "不能添加自己为好友")
	case errors.Is(err, ErrRequestorInvalid):
		response.Fail(c, http.StatusNotFound, errcode.NotFound)
	case err != nil:
		response.Fail(c, http.StatusInternalServerError, errcode.Internal)
	default:
		response.OK(c, gin.H{"requestId": fr.ID})
	}
}

func (h *Handler) requestList(c *gin.Context) {
	reqType := c.DefaultQuery("type", "received")
	list, err := h.svc.ListRequests(c.Request.Context(), middleware.UserID(c), reqType)
	if err != nil {
		response.Fail(c, http.StatusInternalServerError, errcode.Internal)
		return
	}
	response.OK(c, list)
}

func (h *Handler) handleRequest(c *gin.Context) {
	id, _ := strconv.ParseUint(c.Param("id"), 10, 64)
	var req HandleRequestReq
	if err := c.ShouldBindJSON(&req); err != nil {
		response.FailMsg(c, http.StatusBadRequest, errcode.BadRequest, err.Error())
		return
	}
	err := h.svc.HandleRequest(c.Request.Context(), middleware.UserID(c), id, req.Action)
	if errors.Is(err, ErrRequestNotFound) {
		response.Fail(c, http.StatusNotFound, errcode.NotFound)
		return
	}
	if err != nil {
		response.Fail(c, http.StatusInternalServerError, errcode.Internal)
		return
	}
	response.OK(c, nil)
}

func (h *Handler) setRemark(c *gin.Context) {
	friendID, _ := strconv.ParseUint(c.Param("friendId"), 10, 64)
	var req RemarkReq
	if err := c.ShouldBindJSON(&req); err != nil {
		response.FailMsg(c, http.StatusBadRequest, errcode.BadRequest, err.Error())
		return
	}
	err := h.svc.SetRemark(c.Request.Context(), middleware.UserID(c), friendID, req.Remark)
	if errors.Is(err, ErrNotFriend) {
		response.Fail(c, http.StatusConflict, errcode.NotFriend)
		return
	}
	if err != nil {
		response.Fail(c, http.StatusInternalServerError, errcode.Internal)
		return
	}
	response.OK(c, nil)
}

func (h *Handler) delete(c *gin.Context) {
	friendID, _ := strconv.ParseUint(c.Param("friendId"), 10, 64)
	if err := h.svc.Delete(c.Request.Context(), middleware.UserID(c), friendID); err != nil {
		response.Fail(c, http.StatusInternalServerError, errcode.Internal)
		return
	}
	response.OK(c, nil)
}
