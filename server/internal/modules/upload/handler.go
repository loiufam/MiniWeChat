package upload

import (
	"errors"
	"fmt"
	"net/http"

	"github.com/gin-gonic/gin"

	"miniwechat/server/internal/pkg/errcode"
	"miniwechat/server/internal/pkg/response"
)

type Handler struct {
	svc *Service
}

func NewHandler(svc *Service) *Handler {
	return &Handler{svc: svc}
}

// RegisterRoutes 挂载 /upload 路由（需鉴权）
func (h *Handler) RegisterRoutes(rg *gin.RouterGroup) {
	g := rg.Group("/upload")
	g.POST("/image", h.image)
	g.POST("/file", h.file)
}

func (h *Handler) image(c *gin.Context) {
	file, err := c.FormFile("file")
	if err != nil {
		response.FailMsg(c, http.StatusBadRequest, errcode.BadRequest, "缺少 file 字段")
		return
	}
	category := c.DefaultPostForm("category", "image") // avatar / image
	url, err := h.svc.SaveImage(file, category)
	switch {
	case errors.Is(err, ErrEmptyFile):
		response.FailMsg(c, http.StatusBadRequest, errcode.BadRequest, "文件为空")
	case errors.Is(err, ErrTooLarge):
		response.FailMsg(c, http.StatusBadRequest, errcode.BadRequest,
			fmt.Sprintf("图片不能超过 %dMB", MaxImageSize>>20))
	case errors.Is(err, ErrUnsupported):
		response.FailMsg(c, http.StatusBadRequest, errcode.BadRequest, "仅支持 jpg/png/gif/webp/bmp")
	case err != nil:
		response.Fail(c, http.StatusInternalServerError, errcode.Internal)
	default:
		response.OK(c, gin.H{"url": url})
	}
}

// file 通用文件上传：返回 url/name/size/ext，供客户端组装文件消息 content
func (h *Handler) file(c *gin.Context) {
	fh, err := c.FormFile("file")
	if err != nil {
		response.FailMsg(c, http.StatusBadRequest, errcode.BadRequest, "缺少 file 字段")
		return
	}
	meta, err := h.svc.SaveFile(fh)
	switch {
	case errors.Is(err, ErrEmptyFile):
		response.FailMsg(c, http.StatusBadRequest, errcode.BadRequest, "文件为空")
	case errors.Is(err, ErrTooLarge):
		response.FailMsg(c, http.StatusBadRequest, errcode.BadRequest,
			fmt.Sprintf("文件不能超过 %dMB", MaxFileSize>>20))
	case errors.Is(err, ErrUnsupported):
		response.FailMsg(c, http.StatusBadRequest, errcode.BadRequest, "该类型文件不允许上传")
	case err != nil:
		response.Fail(c, http.StatusInternalServerError, errcode.Internal)
	default:
		response.OK(c, meta)
	}
}
