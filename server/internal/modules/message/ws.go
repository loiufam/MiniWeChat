package message

import (
	"context"
	"encoding/json"
	"fmt"
	"time"

	"github.com/redis/go-redis/v9"
	"go.uber.org/zap"

	"miniwechat/server/internal/gateway"
	"miniwechat/server/internal/modules/conversation"
	"miniwechat/server/internal/pkg/errcode"
	"miniwechat/server/internal/pkg/ratelimit"
)

// FriendChecker 好友关系校验（由 friend 模块注入，避免消息模块反向依赖）
type FriendChecker interface {
	IsFriend(ctx context.Context, userID, friendID uint64) bool
}

// WsHandler 消息相关 WS 事件处理（挂到网关钩子）
type WsHandler struct {
	svc     *Service
	convSvc *conversation.Service
	friends FriendChecker
	hub     *gateway.Hub
	rdb     *redis.Client
	lg      *zap.Logger
}

func NewWsHandler(svc *Service, convSvc *conversation.Service, friends FriendChecker, hub *gateway.Hub, rdb *redis.Client, lg *zap.Logger) *WsHandler {
	return &WsHandler{svc: svc, convSvc: convSvc, friends: friends, hub: hub, rdb: rdb, lg: lg}
}

// Bind 注册到 WS 网关
func (w *WsHandler) Bind(server *gateway.Server) {
	server.OnMessageSend = w.onSend
	server.OnMessageRead = w.onRead
}

type sendPayload struct {
	ConversationID uint64 `json:"conversationId"`
	MsgType        int8   `json:"msgType"`
	Content        string `json:"content"`
}

func (w *WsHandler) onSend(c *gateway.Client, data json.RawMessage, reqID string) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	fail := func(code int, msg string) {
		c.Send(gateway.Envelope{
			Event: gateway.EventMessageSendAck,
			ReqID: reqID,
			Ts:    time.Now().UnixMilli(),
			Data:  mustJSON(map[string]any{"reqId": reqID, "code": code, "message": msg}),
		})
	}

	var p sendPayload
	if err := json.Unmarshal(data, &p); err != nil || p.ConversationID == 0 || p.Content == "" {
		fail(errcode.BadRequest, "invalid message payload")
		return
	}

	// 发消息限流：20 条/10s
	allowed, _ := ratelimit.Allow(ctx, w.rdb, ratelimitKey(c.UserID()), 20, 10*time.Second)
	if !allowed {
		fail(errcode.RateLimited, errcode.Msg(errcode.RateLimited))
		return
	}
	if !w.convSvc.IsMember(ctx, p.ConversationID, c.UserID()) {
		fail(errcode.NotConversationMember, errcode.Msg(errcode.NotConversationMember))
		return
	}
	// 单聊必须仍是好友（删除好友后不能互发信息）；群聊不受好友关系约束
	if peer, single := w.convSvc.SinglePeer(ctx, p.ConversationID, c.UserID()); single &&
		w.friends != nil && !w.friends.IsFriend(ctx, c.UserID(), peer) {
		fail(errcode.NotFriend, errcode.Msg(errcode.NotFriend))
		return
	}

	msg, dup, err := w.svc.Send(ctx, SendInput{
		ConversationID: p.ConversationID,
		SenderID:       c.UserID(),
		MsgType:        p.MsgType,
		Content:        p.Content,
		ReqID:          reqID,
	})
	if err != nil {
		fail(errcode.Internal, errcode.Msg(errcode.Internal))
		return
	}

	// 发送方 ACK（幂等命中也回 ACK，保证客户端可结束重试）
	c.Send(gateway.Envelope{
		Event: gateway.EventMessageSendAck,
		ReqID: reqID,
		Ts:    time.Now().UnixMilli(),
		Data: mustJSON(map[string]any{
			"reqId": reqID, "msgId": msg.ID, "conversationId": msg.ConversationID,
			"seq": msg.Seq, "createdAt": msg.CreatedAt.Format("2006-01-02 15:04:05"),
		}),
	})

	// 幂等命中：不产生新推送
	if dup {
		return
	}

	// 推送其他在线成员
	members := w.convSvc.MemberIDs(ctx, p.ConversationID)
	w.lg.Debug("message fanout", zap.Uint64("convId", p.ConversationID), zap.Any("members", members), zap.Uint64("sender", c.UserID()))
	newPayload := map[string]any{
		"msgId": msg.ID, "conversationId": msg.ConversationID, "seq": msg.Seq,
		"senderId": msg.SenderID, "msgType": msg.MsgType, "content": msg.Content,
		"createdAt": msg.CreatedAt.Format("2006-01-02 15:04:05"),
	}
	env := gateway.NewEnvelope(gateway.EventMessageNew, newPayload)
	for _, memberID := range members {
		if memberID == c.UserID() {
			continue
		}
		w.hub.SendToUser(memberID, env)
	}
}

type readPayload struct {
	ConversationID uint64 `json:"conversationId"`
	LastReadSeq    int64  `json:"lastReadSeq"`
}

func (w *WsHandler) onRead(c *gateway.Client, data json.RawMessage) {
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()

	var p readPayload
	if err := json.Unmarshal(data, &p); err != nil || p.ConversationID == 0 {
		return
	}
	seq, err := w.svc.MarkRead(ctx, p.ConversationID, c.UserID(), p.LastReadSeq)
	if err != nil {
		return
	}

	// 已读回执：通知其他成员（M2 单聊即对端）
	env := gateway.NewEnvelope(gateway.EventMessageReadAck, map[string]any{
		"conversationId": p.ConversationID,
		"userId":         c.UserID(),
		"lastReadSeq":    seq,
	})
	for _, memberID := range w.convSvc.MemberIDs(ctx, p.ConversationID) {
		if memberID == c.UserID() {
			continue
		}
		w.hub.SendToUser(memberID, env)
	}
}

func mustJSON(v any) json.RawMessage {
	raw, _ := json.Marshal(v)
	return raw
}

func ratelimitKey(userID uint64) string {
	return fmt.Sprintf("ratelimit:msg:%d", userID)
}
