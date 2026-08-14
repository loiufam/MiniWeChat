package upload

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"io"
	"mime/multipart"
	"os"
	"path/filepath"
	"strings"
	"time"
)

var (
	ErrEmptyFile   = errors.New("empty file")
	ErrTooLarge    = errors.New("file too large")
	ErrUnsupported = errors.New("unsupported file type")

	// MaxImageSize 图片上传上限 10MB
	MaxImageSize = int64(10 << 20)
	// MaxFileSize 通用文件上传上限 50MB
	MaxFileSize = int64(50 << 20)

	allowedImageExt = map[string]bool{
		".jpg": true, ".jpeg": true, ".png": true, ".gif": true, ".webp": true, ".bmp": true,
	}
	// blockedFileExt 出于安全禁止的可执行/脚本类型
	blockedFileExt = map[string]bool{
		".exe": true, ".bat": true, ".cmd": true, ".com": true, ".scr": true,
		".msi": true, ".dll": true, ".sh": true, ".app": true, ".vbs": true,
	}
)

// FileMeta 上传结果元信息（文件消息 content 的 JSON 结构）
type FileMeta struct {
	URL  string `json:"url"`
	Name string `json:"name"`
	Size int64  `json:"size"`
	Ext  string `json:"ext"`
}

// Service 本地文件存储：落盘到 baseDir，URL 前缀为 urlPrefix
type Service struct {
	baseDir   string // 磁盘根目录，如 ./uploads
	urlPrefix string // 访问前缀，如 /uploads
}

func NewService(baseDir, urlPrefix string) *Service {
	if baseDir == "" {
		baseDir = "./uploads"
	}
	if urlPrefix == "" {
		urlPrefix = "/uploads"
	}
	return &Service{baseDir: baseDir, urlPrefix: strings.TrimRight(urlPrefix, "/")}
}

// SaveImage 保存上传图片，返回可访问的相对 URL（如 /uploads/image/20260812/abc.png）
func (s *Service) SaveImage(file *multipart.FileHeader, category string) (string, error) {
	if file == nil || file.Size == 0 {
		return "", ErrEmptyFile
	}
	if file.Size > MaxImageSize {
		return "", ErrTooLarge
	}
	ext := strings.ToLower(filepath.Ext(file.Filename))
	if !allowedImageExt[ext] {
		return "", ErrUnsupported
	}
	if category == "" {
		category = "image"
	}
	return s.save(file, category, ext)
}

// SaveFile 保存任意（非黑名单）类型文件，返回文件元信息
func (s *Service) SaveFile(file *multipart.FileHeader) (*FileMeta, error) {
	if file == nil || file.Size == 0 {
		return nil, ErrEmptyFile
	}
	if file.Size > MaxFileSize {
		return nil, ErrTooLarge
	}
	ext := strings.ToLower(filepath.Ext(file.Filename))
	if blockedFileExt[ext] {
		return nil, ErrUnsupported
	}
	url, err := s.save(file, "file", ext)
	if err != nil {
		return nil, err
	}
	return &FileMeta{
		URL:  url,
		Name: filepath.Base(file.Filename),
		Size: file.Size,
		Ext:  strings.TrimPrefix(ext, "."),
	}, nil
}

// save 按 category/日期 分目录落盘，文件名随机化避免碰撞与路径穿越
func (s *Service) save(file *multipart.FileHeader, category, ext string) (string, error) {
	day := time.Now().Format("20060102")
	dir := filepath.Join(s.baseDir, category, day)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return "", err
	}

	name, err := randomName()
	if err != nil {
		return "", err
	}
	filename := name + ext
	dst := filepath.Join(dir, filename)

	src, err := file.Open()
	if err != nil {
		return "", err
	}
	defer func() { _ = src.Close() }()

	out, err := os.Create(dst)
	if err != nil {
		return "", err
	}
	defer func() { _ = out.Close() }()

	if _, err := io.Copy(out, src); err != nil {
		return "", err
	}
	return s.urlPrefix + "/" + category + "/" + day + "/" + filename, nil
}

func randomName() (string, error) {
	buf := make([]byte, 16)
	if _, err := rand.Read(buf); err != nil {
		return "", err
	}
	return hex.EncodeToString(buf), nil
}
