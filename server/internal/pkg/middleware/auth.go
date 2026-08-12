package middleware

import (
	"net/http"
	"strings"

	"github.com/gin-gonic/gin"

	"miniwechat/server/internal/pkg/errcode"
	"miniwechat/server/internal/pkg/jwt"
	"miniwechat/server/internal/pkg/response"
)

const ctxUserID = "userID"

// Auth AccessToken 鉴权中间件
func Auth(jwtSecret string) gin.HandlerFunc {
	return func(c *gin.Context) {
		h := c.GetHeader("Authorization")
		token, found := strings.CutPrefix(h, "Bearer ")
		if !found || token == "" {
			response.Fail(c, http.StatusUnauthorized, errcode.Unauthorized)
			return
		}
		claims, err := jwt.ParseAccessToken(jwtSecret, token)
		if err != nil {
			response.Fail(c, http.StatusUnauthorized, errcode.Unauthorized)
			return
		}
		c.Set(ctxUserID, claims.UserID)
		c.Next()
	}
}

// UserID 从上下文取当前用户 ID（需在 Auth 之后调用）
func UserID(c *gin.Context) uint64 {
	if v, ok := c.Get(ctxUserID); ok {
		if id, ok := v.(uint64); ok {
			return id
		}
	}
	return 0
}
