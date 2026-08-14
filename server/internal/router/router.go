package router

import (
	"context"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/redis/go-redis/v9"
	"go.uber.org/zap"
	"gorm.io/gorm"

	"miniwechat/server/internal/config"
	"miniwechat/server/internal/gateway"
	"miniwechat/server/internal/modules/auth"
	"miniwechat/server/internal/modules/conversation"
	"miniwechat/server/internal/modules/friend"
	"miniwechat/server/internal/modules/group"
	"miniwechat/server/internal/modules/message"
	"miniwechat/server/internal/modules/redpacket"
	"miniwechat/server/internal/modules/upload"
	"miniwechat/server/internal/modules/user"
	"miniwechat/server/internal/pkg/middleware"
	"miniwechat/server/internal/pkg/response"
)

// pusherAdapter 将 Hub 适配为业务模块的 Pusher 接口
type pusherAdapter struct {
	hub *gateway.Hub
}

func (p *pusherAdapter) SendToUser(userID uint64, event string, data any) {
	p.hub.SendToUser(userID, gateway.NewEnvelope(event, data))
}

func New(lg *zap.Logger, db *gorm.DB, rdb *redis.Client, hub *gateway.Hub, cfg *config.Config) *gin.Engine {
	r := gin.New()
	r.Use(middleware.RequestLogger(lg), gin.Recovery(), middleware.CORS())

	api := r.Group("/api/v1")
	api.GET("/health", health(db, rdb))

	// 无需鉴权：认证接口
	authSvc := auth.NewService(db, rdb, cfg.JWT)
	auth.NewHandler(authSvc, rdb).RegisterRoutes(api)

	// 需鉴权：业务接口
	pusher := &pusherAdapter{hub: hub}
	convSvc := conversation.NewService(db, rdb)
	msgSvc := message.NewService(db, rdb)
	friendSvc := friend.NewService(db, pusher, hub.IsOnline)

	authed := api.Group("", middleware.Auth(cfg.JWT.Secret))
	user.NewHandler(user.NewService(db)).RegisterRoutes(authed)
	friend.NewHandler(friendSvc).RegisterRoutes(authed)
	message.NewHandler(msgSvc, convSvc, pusher).RegisterRoutes(authed)
	upload.NewHandler(upload.NewService(cfg.Upload.Dir, cfg.Upload.URLPrefix)).RegisterRoutes(authed)
	groupSvc := group.NewService(db, convSvc, msgSvc, pusher, hub.IsOnline)
	group.NewHandler(groupSvc).RegisterRoutes(authed)
	redpacket.NewHandler(redpacket.NewService(db, rdb), convSvc, msgSvc, friendSvc, pusher).RegisterRoutes(authed)

	// 上传文件静态访问（头像 / 聊天图片）
	uploadDir := cfg.Upload.Dir
	if uploadDir == "" {
		uploadDir = "./uploads"
	}
	uploadPrefix := cfg.Upload.URLPrefix
	if uploadPrefix == "" {
		uploadPrefix = "/uploads"
	}
	r.Static(uploadPrefix, uploadDir)

	// WebSocket 网关（token 鉴权 + 在线状态 + 消息事件）
	wsServer := gateway.NewServer(hub, lg, db, rdb, cfg.JWT.Secret)
	message.NewWsHandler(msgSvc, convSvc, friendSvc, hub, rdb, lg).Bind(wsServer)
	r.GET("/ws", wsServer.HandleWS)

	return r
}

// health 健康检查：探测 MySQL / Redis 连通性
func health(db *gorm.DB, rdb *redis.Client) gin.HandlerFunc {
	return func(c *gin.Context) {
		ctx, cancel := context.WithTimeout(c.Request.Context(), 2*time.Second)
		defer cancel()

		status := map[string]string{"mysql": "up", "redis": "up"}
		if sqlDB, err := db.DB(); err != nil || sqlDB.PingContext(ctx) != nil {
			status["mysql"] = "down"
		}
		if err := rdb.Ping(ctx).Err(); err != nil {
			status["redis"] = "down"
		}

		response.OK(c, gin.H{"status": status, "time": time.Now().Format(time.RFC3339)})
	}
}
