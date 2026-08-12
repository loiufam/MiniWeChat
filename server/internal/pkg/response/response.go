package response

import (
	"net/http"

	"github.com/gin-gonic/gin"

	"miniwechat/server/internal/pkg/errcode"
)

// Body 统一响应体 {code, message, data}
type Body struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
	Data    any    `json:"data,omitempty"`
}

func OK(c *gin.Context, data any) {
	c.JSON(http.StatusOK, Body{Code: errcode.OK, Message: errcode.Msg(errcode.OK), Data: data})
}

func Fail(c *gin.Context, httpStatus, code int) {
	c.AbortWithStatusJSON(httpStatus, Body{Code: code, Message: errcode.Msg(code)})
}

// FailMsg 自定义错误文案（覆盖默认 message）
func FailMsg(c *gin.Context, httpStatus, code int, msg string) {
	c.AbortWithStatusJSON(httpStatus, Body{Code: code, Message: msg})
}
