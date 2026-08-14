package redpacket

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/gin-gonic/gin"
)

// 验证 grab-unsafe 路由确实已从路由表移除，且正常路由未受影响。
// 这是回归防护：若将来有人再次注册该路由，本测试会失败。
func TestGrabUnsafeRouteRemoved(t *testing.T) {
	gin.SetMode(gin.TestMode)
	r := gin.New()
	h := &Handler{}
	h.RegisterRoutes(r.Group("/api/v1"))

	cases := []struct {
		name       string
		method     string
		path       string
		wantAbsent bool
	}{
		{"已移除的对照路由", http.MethodPost, "/api/v1/redpacket/:id/grab-unsafe", true},
		{"正常抢红包路由", http.MethodPost, "/api/v1/redpacket/:id/grab", false},
		{"发红包路由", http.MethodPost, "/api/v1/redpacket", false},
		{"红包详情路由", http.MethodGet, "/api/v1/redpacket/:id", false},
	}

	for _, c := range cases {
		found := false
		for _, ri := range r.Routes() {
			if ri.Method == c.method && ri.Path == c.path {
				found = true
				break
			}
		}
		if c.wantAbsent && found {
			t.Errorf("%s：%s %s 仍然注册在路由表中，应已移除", c.name, c.method, c.path)
		}
		if !c.wantAbsent && !found {
			t.Errorf("%s：%s %s 未注册，正常路由被误删", c.name, c.method, c.path)
		}
	}

	// 实际发一次请求确认返回 404 而非被某个通配路由捕获
	w := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, "/api/v1/redpacket/1/grab-unsafe", nil)
	r.ServeHTTP(w, req)
	if w.Code != http.StatusNotFound {
		t.Errorf("grab-unsafe 应返回 404，实际 %d", w.Code)
	}
}
