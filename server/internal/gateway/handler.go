package gateway

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"github.com/gorilla/websocket"
	"github.com/redis/go-redis/v9"
	"go.uber.org/zap"
	"gorm.io/gorm"

	"miniwechat/server/internal/model"
	"miniwechat/server/internal/modules/user"
	"miniwechat/server/internal/pkg/errcode"
	jwtpkg "miniwechat/server/internal/pkg/jwt"
	"miniwechat/server/internal/pkg/response"
)

const onlineTTL = 60 * time.Second // 在线状态 TTL，应用层心跳(30s)续期

var upgrader = websocket.Upgrader{
	ReadBufferSize:  4096,
	WriteBufferSize: 4096,
	CheckOrigin:     func(r *http.Request) bool { return true }, // 开发期放开；生产按域名白名单校验
}

// MessagePusher 消息模块需要的最小推送能力（Hub 已实现 SendToUser）
type MessagePusher interface {
	SendToUser(userID uint64, env Envelope)
}

// Server WS 网关：连接鉴权、在线状态、事件路由
type Server struct {
	hub       *Hub
	lg        *zap.Logger
	db        *gorm.DB
	rdb       *redis.Client
	jwtSecret string
	serverID  string

	// OnMessageSend 消息发送事件钩子（M2 由消息模块注册）
	OnMessageSend func(c *Client, data json.RawMessage, reqID string)
	// OnMessageRead 已读上报钩子
	OnMessageRead func(c *Client, data json.RawMessage)
}

func NewServer(hub *Hub, lg *zap.Logger, db *gorm.DB, rdb *redis.Client, jwtSecret string) *Server {
	hostname, _ := os.Hostname()
	s := &Server{hub: hub, lg: lg, db: db, rdb: rdb, jwtSecret: jwtSecret, serverID: hostname}
	hub.OnUnregister = s.clearOnline
	return s
}

// HandleWS WS 接入点：GET /ws?token=<AccessToken>
func (s *Server) HandleWS(c *gin.Context) {
	token := c.Query("token")
	claims, err := jwtpkg.ParseAccessToken(s.jwtSecret, token)
	if err != nil {
		// 升级前直接拒绝，客户端按 HTTP 状态码处理
		response.Fail(c, http.StatusUnauthorized, errcode.Unauthorized)
		return
	}

	var u model.User
	if err := s.db.WithContext(c.Request.Context()).First(&u, claims.UserID).Error; err != nil {
		response.Fail(c, http.StatusUnauthorized, errcode.Unauthorized)
		return
	}

	conn, err := upgrader.Upgrade(c.Writer, c.Request, nil)
	if err != nil {
		s.lg.Warn("ws upgrade failed", zap.Error(err))
		return
	}

	client := NewClient(uuid.NewString(), u.ID, conn, s.hub, s.lg)
	s.hub.register <- client
	s.markOnline(client)

	client.Send(NewEnvelope(EventConnected, map[string]any{
		"connId":     client.ID(),
		"userInfo":   user.ToPublic(&u),
		"serverTime": time.Now().UnixMilli(),
	}))

	go client.WritePump()
	go client.ReadPump(s.dispatch)
}

// dispatch 事件路由
func (s *Server) dispatch(c *Client, env *Envelope) {
	switch env.Event {
	case EventHeartbeatPing:
		s.refreshOnline(c)
		c.Send(NewEnvelope(EventHeartbeatPong, map[string]any{"serverTime": time.Now().UnixMilli()}))
	case EventMessageSend:
		if s.OnMessageSend != nil {
			s.OnMessageSend(c, env.Data, env.ReqID)
		}
	case EventMessageRead:
		if s.OnMessageRead != nil {
			s.OnMessageRead(c, env.Data)
		}
	default:
		c.sendError(errcode.BadRequest, "unsupported event: "+env.Event)
	}
}

func onlineKey(userID uint64) string {
	return fmt.Sprintf("ws:online:%d", userID)
}

// markOnline 登记在线状态（Hash：connId/device/serverId）
func (s *Server) markOnline(c *Client) {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	key := onlineKey(c.userID)
	pipe := s.rdb.Pipeline()
	pipe.HSet(ctx, key, map[string]any{
		"connId":   c.id,
		"device":   "pc",
		"serverId": s.serverID,
	})
	pipe.Expire(ctx, key, onlineTTL)
	if _, err := pipe.Exec(ctx); err != nil {
		s.lg.Warn("mark online failed", zap.Uint64("userId", c.userID), zap.Error(err))
	}
}

// refreshOnline 心跳续期
func (s *Server) refreshOnline(c *Client) {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	_ = s.rdb.Expire(ctx, onlineKey(c.userID), onlineTTL).Err()
}

// clearOnline 连接断开时清理（仅当登记的就是本连接，避免多端互踢）
func (s *Server) clearOnline(c *Client) {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	key := onlineKey(c.userID)
	if s.rdb.HGet(ctx, key, "connId").Val() == c.id {
		_ = s.rdb.Del(ctx, key).Err()
	}
}
