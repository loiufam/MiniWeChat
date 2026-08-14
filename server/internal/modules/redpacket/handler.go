package redpacket

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strconv"
	"time"

	"github.com/gin-gonic/gin"

	"miniwechat/server/internal/model"
	"miniwechat/server/internal/modules/conversation"
	"miniwechat/server/internal/modules/message"
	"miniwechat/server/internal/pkg/errcode"
	"miniwechat/server/internal/pkg/middleware"
	"miniwechat/server/internal/pkg/response"
)

// Pusher WS 推送能力（由 router 适配 Hub 注入）
type Pusher interface {
	SendToUser(userID uint64, event string, data any)
}

// FriendChecker 好友关系校验（由 friend 模块注入）
type FriendChecker interface {
	IsFriend(ctx context.Context, userID, friendID uint64) bool
}

type Handler struct {
	svc     *Service
	convSvc *conversation.Service
	msgSvc  *message.Service
	friends FriendChecker
	pusher  Pusher
}

func NewHandler(svc *Service, convSvc *conversation.Service, msgSvc *message.Service, friends FriendChecker, pusher Pusher) *Handler {
	return &Handler{svc: svc, convSvc: convSvc, msgSvc: msgSvc, friends: friends, pusher: pusher}
}

func (h *Handler) RegisterRoutes(rg *gin.RouterGroup) {
	g := rg.Group("/redpacket")
	g.POST("", h.create)
	g.POST("/:id/grab", h.grab)
	g.GET("/:id", h.detail)
}

type createReq struct {
	ConversationID uint64 `json:"conversationId" binding:"required"`
	TotalAmount    int64  `json:"totalAmount" binding:"required"` // 单位：分
	TotalCount     int    `json:"totalCount" binding:"required"`
	Blessing       string `json:"blessing"`
}

// create 发红包：同时落一条 msgType=6 的红包消息，复用消息链路获得 seq 保序与离线同步
func (h *Handler) create(c *gin.Context) {
	userID := middleware.UserID(c)
	var req createReq
	if err := c.ShouldBindJSON(&req); err != nil {
		response.FailMsg(c, http.StatusBadRequest, errcode.BadRequest, "参数错误")
		return
	}

	ctx, cancel := context.WithTimeout(c.Request.Context(), 5*time.Second)
	defer cancel()

	if !h.convSvc.IsMember(ctx, req.ConversationID, userID) {
		response.Fail(c, http.StatusForbidden, errcode.NotConversationMember)
		return
	}
	// 单聊发红包同样要求好友关系（删除好友后不能互发）
	if peer, single := h.convSvc.SinglePeer(ctx, req.ConversationID, userID); single &&
		h.friends != nil && !h.friends.IsFriend(ctx, userID, peer) {
		response.Fail(c, http.StatusConflict, errcode.NotFriend)
		return
	}

	rp, _, err := h.svc.Create(ctx, CreateInput{
		ConversationID: req.ConversationID,
		SenderID:       userID,
		TotalAmount:    req.TotalAmount,
		TotalCount:     req.TotalCount,
		Blessing:       req.Blessing,
	})
	if errors.Is(err, ErrInvalidParam) {
		response.FailMsg(c, http.StatusBadRequest, errcode.BadRequest,
			"金额需 ≥ 份数（每份至少1分），份数 1~1000")
		return
	}
	if err != nil {
		response.Fail(c, http.StatusInternalServerError, errcode.Internal)
		return
	}

	// 红包消息：content 为 JSON，数据库无需变更（content 不做强结构化的收益）
	content, _ := json.Marshal(map[string]any{
		"redPacketId": rp.ID,
		"blessing":    rp.Blessing,
	})
	msg, _, err := h.msgSvc.Send(ctx, message.SendInput{
		ConversationID: req.ConversationID,
		SenderID:       userID,
		MsgType:        model.MsgTypeRedPacket,
		Content:        string(content),
		ReqID:          "rp-" + strconv.FormatUint(rp.ID, 10),
	})
	if err == nil {
		h.svc.bindMessage(ctx, rp.ID, msg.ID)
		// 推送红包消息给其他成员
		for _, memberID := range h.convSvc.MemberIDs(ctx, req.ConversationID) {
			if memberID == userID {
				continue
			}
			h.pusher.SendToUser(memberID, "message.new", map[string]any{
				"msgId": msg.ID, "conversationId": msg.ConversationID, "seq": msg.Seq,
				"senderId": msg.SenderID, "msgType": msg.MsgType, "content": msg.Content,
				"createdAt": msg.CreatedAt.Format("2006-01-02 15:04:05"),
			})
		}
	}

	resp := gin.H{"redPacketId": rp.ID}
	if msg != nil {
		resp["messageId"] = msg.ID
	}
	response.OK(c, resp)
}

// grab 抢红包（核心高并发接口）
func (h *Handler) grab(c *gin.Context) {
	userID := middleware.UserID(c)
	packetID, err := strconv.ParseUint(c.Param("id"), 10, 64)
	if err != nil || packetID == 0 {
		response.FailMsg(c, http.StatusBadRequest, errcode.BadRequest, "红包ID非法")
		return
	}

	ctx, cancel := context.WithTimeout(c.Request.Context(), 5*time.Second)
	defer cancel()

	res, err := h.svc.Grab(ctx, packetID, userID)
	switch {
	case errors.Is(err, ErrNotFound):
		response.Fail(c, http.StatusNotFound, errcode.NotFound)
		return
	case errors.Is(err, ErrEmpty):
		response.Fail(c, http.StatusOK, errcode.RedPacketEmpty)
		return
	case errors.Is(err, ErrAlreadyGrab):
		response.Fail(c, http.StatusOK, errcode.RedPacketGrabbed)
		return
	case errors.Is(err, ErrExpired):
		response.Fail(c, http.StatusOK, errcode.RedPacketExpired)
		return
	case err != nil:
		response.Fail(c, http.StatusInternalServerError, errcode.Internal)
		return
	}

	response.OK(c, gin.H{
		"amount":      res.Amount,
		"remainCount": res.RemainCount,
		"isFinished":  res.IsFinished,
	})

	// 异步广播，不阻塞抢红包响应
	go h.broadcast(packetID, userID, res)
}

// broadcast 会话内广播「有人抢到红包」，用于实时更新已领进度
func (h *Handler) broadcast(packetID, userID uint64, res *GrabResult) {
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()

	rp, err := h.svc.get(ctx, packetID)
	if err != nil {
		return
	}
	data := map[string]any{
		"redPacketId": packetID,
		"userId":      userID,
		"remainCount": res.RemainCount,
		"isFinished":  res.IsFinished,
	}
	for _, memberID := range h.convSvc.MemberIDs(ctx, rp.ConversationID) {
		h.pusher.SendToUser(memberID, "redpacket.grabbed", data)
	}
}

func (h *Handler) detail(c *gin.Context) {
	userID := middleware.UserID(c)
	packetID, err := strconv.ParseUint(c.Param("id"), 10, 64)
	if err != nil || packetID == 0 {
		response.FailMsg(c, http.StatusBadRequest, errcode.BadRequest, "红包ID非法")
		return
	}

	ctx, cancel := context.WithTimeout(c.Request.Context(), 3*time.Second)
	defer cancel()

	d, err := h.svc.Detail(ctx, packetID, userID)
	if errors.Is(err, ErrNotFound) {
		response.Fail(c, http.StatusNotFound, errcode.NotFound)
		return
	}
	if err != nil {
		response.Fail(c, http.StatusInternalServerError, errcode.Internal)
		return
	}
	response.OK(c, d)
}
