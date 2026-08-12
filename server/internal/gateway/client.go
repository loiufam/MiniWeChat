package gateway

import (
	"encoding/json"
	"time"

	"github.com/gorilla/websocket"
	"go.uber.org/zap"
)

const (
	writeWait      = 10 * time.Second
	pongWait       = 90 * time.Second // 读超时：控制帧 pong 或业务心跳都会续期
	pingPeriod     = 45 * time.Second // 控制帧 ping（保底，应用层心跳见协议 heartbeat.ping）
	maxMessageSize = 64 << 10
)

// Client 单条 WS 连接，读写各一个 goroutine
type Client struct {
	id     string
	userID uint64
	conn   *websocket.Conn
	hub    *Hub
	lg     *zap.Logger
	send   chan []byte
}

func NewClient(id string, userID uint64, conn *websocket.Conn, hub *Hub, lg *zap.Logger) *Client {
	return &Client{
		id:     id,
		userID: userID,
		conn:   conn,
		hub:    hub,
		lg:     lg,
		send:   make(chan []byte, 64),
	}
}

func (c *Client) ID() string { return c.id }

func (c *Client) UserID() uint64 { return c.userID }

func (c *Client) ReadPump(dispatch func(*Client, *Envelope)) {
	defer func() {
		c.hub.unregister <- c
		_ = c.conn.Close()
	}()

	c.conn.SetReadLimit(maxMessageSize)
	_ = c.conn.SetReadDeadline(time.Now().Add(pongWait))
	c.conn.SetPongHandler(func(string) error {
		return c.conn.SetReadDeadline(time.Now().Add(pongWait))
	})

	for {
		_, raw, err := c.conn.ReadMessage()
		if err != nil {
			if !websocket.IsCloseError(err, websocket.CloseNormalClosure, websocket.CloseGoingAway) {
				c.lg.Debug("ws read closed", zap.String("connId", c.id), zap.Error(err))
			}
			return
		}

		var env Envelope
		if err := json.Unmarshal(raw, &env); err != nil || env.Event == "" {
			c.sendError(40000, "invalid envelope")
			continue
		}
		_ = c.conn.SetReadDeadline(time.Now().Add(pongWait))
		dispatch(c, &env)
	}
}

func (c *Client) WritePump() {
	ticker := time.NewTicker(pingPeriod)
	defer func() {
		ticker.Stop()
		_ = c.conn.Close()
	}()

	for {
		select {
		case data, ok := <-c.send:
			_ = c.conn.SetWriteDeadline(time.Now().Add(writeWait))
			if !ok {
				_ = c.conn.WriteMessage(websocket.CloseMessage, []byte{})
				return
			}
			if err := c.conn.WriteMessage(websocket.TextMessage, data); err != nil {
				return
			}
		case <-ticker.C:
			_ = c.conn.SetWriteDeadline(time.Now().Add(writeWait))
			if err := c.conn.WriteMessage(websocket.PingMessage, nil); err != nil {
				return
			}
		}
	}
}

// Send 投递事件到写队列（非阻塞；队列满丢弃并告警，由客户端重连/同步兜底）
func (c *Client) Send(env Envelope) {
	data, err := json.Marshal(env)
	if err != nil {
		return
	}
	defer func() { _ = recover() }() // 写队列可能已被 Hub 关闭
	select {
	case c.send <- data:
	default:
		c.lg.Warn("ws send buffer full, drop message", zap.String("connId", c.id), zap.String("event", env.Event))
	}
}

func (c *Client) sendError(code int, message string) {
	c.Send(NewEnvelope(EventError, map[string]any{"code": code, "message": message}))
}
