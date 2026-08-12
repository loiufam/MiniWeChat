package gateway

import (
	"encoding/json"
	"time"
)

// 事件名（事实源：docs/04-接口与协议设计.md；与 packages/shared/src/protocol.ts 同构，修改需同步两侧）
const (
	// 客户端 → 服务端
	EventHeartbeatPing = "heartbeat.ping"
	EventMessageSend   = "message.send"
	EventMessageRead   = "message.read"
	EventTyping        = "typing"

	// 服务端 → 客户端
	EventConnected           = "connected"
	EventHeartbeatPong       = "heartbeat.pong"
	EventMessageSendAck      = "message.sendAck"
	EventMessageNew          = "message.new"
	EventMessageReadAck      = "message.readAck"
	EventMessageRecalled     = "message.recalled"
	EventFriendRequestNew    = "friend.request.new"
	EventFriendRequestAgreed = "friend.request.agreed"
	EventFriendDeleted       = "friend.deleted"
	EventGroupEvent          = "group.event"
	EventError               = "error"
)

// Envelope 事件信封（双向统一）
type Envelope struct {
	Event string          `json:"event"`
	ReqID string          `json:"reqId,omitempty"`
	Ts    int64           `json:"ts"`
	Data  json.RawMessage `json:"data,omitempty"`
}

func NewEnvelope(event string, data any) Envelope {
	env := Envelope{Event: event, Ts: time.Now().UnixMilli()}
	if data != nil {
		if raw, err := json.Marshal(data); err == nil {
			env.Data = raw
		}
	}
	return env
}
