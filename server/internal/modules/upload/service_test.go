package upload

import (
	"bytes"
	"mime/multipart"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// makeFileHeader 构造一个内存中的 multipart 文件头，用于测试上传校验
func makeFileHeader(t *testing.T, filename string, size int) *multipart.FileHeader {
	t.Helper()
	body := &bytes.Buffer{}
	w := multipart.NewWriter(body)
	fw, err := w.CreateFormFile("file", filename)
	require.NoError(t, err)
	if size > 0 {
		_, err = fw.Write(bytes.Repeat([]byte("a"), size))
		require.NoError(t, err)
	}
	require.NoError(t, w.Close())

	r := multipart.NewReader(body, w.Boundary())
	form, err := r.ReadForm(int64(size) + 4096)
	require.NoError(t, err)
	return form.File["file"][0]
}

func newTestService(t *testing.T) *Service {
	t.Helper()
	return NewService(t.TempDir(), "/uploads")
}

func TestSaveImage_OK(t *testing.T) {
	svc := newTestService(t)
	url, err := svc.SaveImage(makeFileHeader(t, "photo.PNG", 128), "image")
	require.NoError(t, err)
	assert.True(t, strings.HasPrefix(url, "/uploads/image/"), "url 应带分类前缀: %s", url)
	assert.True(t, strings.HasSuffix(url, ".png"), "扩展名应归一化为小写: %s", url)

	// 文件确实落盘
	rel := strings.TrimPrefix(url, "/uploads/")
	_, statErr := os.Stat(filepath.Join(svc.baseDir, rel))
	assert.NoError(t, statErr)
}

func TestSaveImage_RejectUnsupportedExt(t *testing.T) {
	svc := newTestService(t)
	_, err := svc.SaveImage(makeFileHeader(t, "note.txt", 32), "image")
	assert.ErrorIs(t, err, ErrUnsupported)
}

func TestSaveImage_RejectEmpty(t *testing.T) {
	svc := newTestService(t)
	_, err := svc.SaveImage(makeFileHeader(t, "empty.png", 0), "image")
	assert.ErrorIs(t, err, ErrEmptyFile)
}

func TestSaveImage_RejectTooLarge(t *testing.T) {
	svc := newTestService(t)
	old := MaxImageSize
	MaxImageSize = 64
	defer func() { MaxImageSize = old }()

	_, err := svc.SaveImage(makeFileHeader(t, "big.png", 256), "image")
	assert.ErrorIs(t, err, ErrTooLarge)
}

func TestSaveFile_OKWithMeta(t *testing.T) {
	svc := newTestService(t)
	meta, err := svc.SaveFile(makeFileHeader(t, "报告.pdf", 200))
	require.NoError(t, err)
	assert.Equal(t, "报告.pdf", meta.Name, "应保留原始文件名用于展示与下载")
	assert.Equal(t, int64(200), meta.Size)
	assert.Equal(t, "pdf", meta.Ext)
	assert.True(t, strings.HasPrefix(meta.URL, "/uploads/file/"))
	assert.NotContains(t, meta.URL, "报告", "落盘名应随机化，不含原始文件名")
}

func TestSaveFile_RejectBlockedExt(t *testing.T) {
	svc := newTestService(t)
	for _, name := range []string{"virus.exe", "run.SH", "setup.msi"} {
		_, err := svc.SaveFile(makeFileHeader(t, name, 64))
		assert.ErrorIs(t, err, ErrUnsupported, "应拒绝可执行类型: %s", name)
	}
}

func TestSaveFile_RejectTooLarge(t *testing.T) {
	svc := newTestService(t)
	old := MaxFileSize
	MaxFileSize = 128
	defer func() { MaxFileSize = old }()

	_, err := svc.SaveFile(makeFileHeader(t, "big.zip", 512))
	assert.ErrorIs(t, err, ErrTooLarge)
}

func TestSaveFile_PathTraversalNameIsSanitized(t *testing.T) {
	svc := newTestService(t)
	meta, err := svc.SaveFile(makeFileHeader(t, "../../etc/passwd.txt", 32))
	require.NoError(t, err)
	assert.Equal(t, "passwd.txt", meta.Name)
	assert.NotContains(t, meta.URL, "..")
}
