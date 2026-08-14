package message

import (
	"net/http"
	"strconv"

	"github.com/gin-gonic/gin"

	"miniwechat/server/internal/gateway"
	"miniwechat/server/internal/model"
	"miniwechat/server/internal/modules/conversation"
	"miniwechat/server/internal/pkg/errcode"
	"miniwechat/server/internal/pkg/middleware"
	"miniwechat/server/internal/pkg/response"
)

type Handler struct {
	svc     *Service
	convSvc *conversation.Service
	pusher  gateway.Pusher
}

func NewHandler(svc *Service, convSvc *conversation.Service, pusher gateway.Pusher) *Handler {
	return &Handler{svc: svc, convSvc: convSvc, pusher: pusher}
}

// RegisterRoutes 挂载消息与会话路由（需鉴权）
func (h *Handler) RegisterRoutes(rg *gin.RouterGroup) {
	rg.POST("/conversation/single", h.openSingle)
	rg.GET("/conversation/list", h.convList)
	rg.DELETE("/conversation/:id", h.deleteConversation)
	rg.PUT("/conversation/:id/setting", h.updateSetting)
	rg.GET("/message/history", h.history)
	rg.GET("/message/sync", h.sync)
	rg.POST("/message/:id/recall", h.recall)
}

// record 消息输出结构（对齐 packages/shared MessageRecord）
func record(m *model.Message) map[string]any {
	return map[string]any{
		"msgId":          m.ID,
		"conversationId": m.ConversationID,
		"seq":            m.Seq,
		"senderId":       m.SenderID,
		"msgType":        m.MsgType,
		"content":        m.Content,
		"status":         m.Status,
		"createdAt":      m.CreatedAt.Format("2006-01-02 15:04:05"),
	}
}

func RecordOf(m *model.Message) map[string]any { return record(m) }

type openSingleReq struct {
	TargetUserID uint64 `json:"targetUserId" binding:"required"`
}

func (h *Handler) openSingle(c *gin.Context) {
	var req openSingleReq
	if err := c.ShouldBindJSON(&req); err != nil {
		response.FailMsg(c, http.StatusBadRequest, errcode.BadRequest, err.Error())
		return
	}
	conv, err := h.convSvc.OpenSingle(c.Request.Context(), middleware.UserID(c), req.TargetUserID)
	if err != nil {
		response.Fail(c, http.StatusInternalServerError, errcode.Internal)
		return
	}
	response.OK(c, gin.H{"conversationId": conv.ID})
}

func (h *Handler) convList(c *gin.Context) {
	items, err := h.convSvc.List(c.Request.Context(), middleware.UserID(c))
	if err != nil {
		response.Fail(c, http.StatusInternalServerError, errcode.Internal)
		return
	}
	response.OK(c, items)
}

// deleteConversation 删除会话记录（仅影响本人视角：列表隐藏 + 历史不可见）
func (h *Handler) deleteConversation(c *gin.Context) {
	convID, _ := strconv.ParseUint(c.Param("id"), 10, 64)
	if convID == 0 {
		response.Fail(c, http.StatusBadRequest, errcode.BadRequest)
		return
	}
	if err := h.convSvc.Clear(c.Request.Context(), convID, middleware.UserID(c)); err != nil {
		response.Fail(c, http.StatusConflict, errcode.NotConversationMember)
		return
	}
	response.OK(c, nil)
}

type settingReq struct {
	IsTop  *int8 `json:"isTop" binding:"omitempty,min=0,max=1"`
	IsMute *int8 `json:"isMute" binding:"omitempty,min=0,max=1"`
}

func (h *Handler) updateSetting(c *gin.Context) {
	convID, _ := strconv.ParseUint(c.Param("id"), 10, 64)
	var req settingReq
	if err := c.ShouldBindJSON(&req); err != nil {
		response.FailMsg(c, http.StatusBadRequest, errcode.BadRequest, err.Error())
		return
	}
	userID := middleware.UserID(c)
	if !h.convSvc.IsMember(c.Request.Context(), convID, userID) {
		response.Fail(c, http.StatusConflict, errcode.NotConversationMember)
		return
	}
	if err := h.convSvc.UpdateSetting(c.Request.Context(), convID, userID, req.IsTop, req.IsMute); err != nil {
		response.Fail(c, http.StatusInternalServerError, errcode.Internal)
		return
	}
	response.OK(c, nil)
}

func (h *Handler) history(c *gin.Context) {
	convID, _ := strconv.ParseUint(c.Query("conversationId"), 10, 64)
	beforeSeq, _ := strconv.ParseInt(c.Query("beforeSeq"), 10, 64)
	size, _ := strconv.Atoi(c.DefaultQuery("size", "30"))

	userID := middleware.UserID(c)
	if !h.convSvc.IsMember(c.Request.Context(), convID, userID) {
		response.Fail(c, http.StatusConflict, errcode.NotConversationMember)
		return
	}
	// 删除会话记录后，清除游标之前的历史对本人不可见
	minSeq := h.convSvc.ClearedSeq(c.Request.Context(), convID, userID)
	list, err := h.svc.History(c.Request.Context(), convID, beforeSeq, minSeq, size)
	if err != nil {
		response.Fail(c, http.StatusInternalServerError, errcode.Internal)
		return
	}
	out := make([]map[string]any, 0, len(list))
	for i := range list {
		out = append(out, record(&list[i]))
	}
	response.OK(c, out)
}

func (h *Handler) sync(c *gin.Context) {
	convID, _ := strconv.ParseUint(c.Query("conversationId"), 10, 64)
	afterSeq, _ := strconv.ParseInt(c.Query("afterSeq"), 10, 64)

	userID := middleware.UserID(c)
	if !h.convSvc.IsMember(c.Request.Context(), convID, userID) {
		response.Fail(c, http.StatusConflict, errcode.NotConversationMember)
		return
	}
	// 增量同步同样不得越过清除游标
	afterSeq = max(afterSeq, h.convSvc.ClearedSeq(c.Request.Context(), convID, userID))
	list, err := h.svc.Sync(c.Request.Context(), convID, afterSeq)
	if err != nil {
		response.Fail(c, http.StatusInternalServerError, errcode.Internal)
		return
	}
	out := make([]map[string]any, 0, len(list))
	for i := range list {
		out = append(out, record(&list[i]))
	}
	response.OK(c, out)
}

func (h *Handler) recall(c *gin.Context) {
	msgID, _ := strconv.ParseUint(c.Param("id"), 10, 64)
	userID := middleware.UserID(c)
	msg, err := h.svc.Recall(c.Request.Context(), msgID, userID)
	if err != nil {
		response.FailMsg(c, http.StatusBadRequest, errcode.BadRequest, "消息不存在或超出撤回时间")
		return
	}
	// 通知会话内所有成员
	payload := map[string]any{"msgId": msg.ID, "conversationId": msg.ConversationID}
	for _, memberID := range h.convSvc.MemberIDs(c.Request.Context(), msg.ConversationID) {
		h.pusher.SendToUser(memberID, gateway.EventMessageRecalled, payload)
	}
	response.OK(c, nil)
}
