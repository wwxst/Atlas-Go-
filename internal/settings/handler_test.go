package settings

import (
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
)

// TestChannelInputBoundary 在没有数据库的情况下验证非法输入不会越过 HTTP 边界。
func TestChannelInputBoundary(t *testing.T) {
	gin.SetMode(gin.TestMode)
	router := gin.New()
	Register(router.Group("/api/sys-user"), nil, slog.New(slog.NewTextHandler(io.Discard, nil)))
	for _, tc := range []struct{ channel, body string }{
		{"phone", `{}`},
		{"email", `{"enabled":true}`},
		{"phone", `{"enabled":null,"codeEnabled":false}`},
		{"phone", `{"enabled":true,"codeEnabled":"false"}`},
		{"phone", `{"enabled":true,"codeEnabled":true} {}`},
		{"other", `{"enabled":true,"codeEnabled":true}`},
		{"phone", strings.Repeat(" ", 16<<10) + `{}`},
	} {
		w := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodPut, "/api/sys-user/auth-channels/"+tc.channel, strings.NewReader(tc.body))
		router.ServeHTTP(w, req)
		if w.Code != http.StatusBadRequest || !strings.Contains(w.Body.String(), `"code":40000`) {
			t.Fatalf("非法输入未在 HTTP 边界拒绝：%d", w.Code)
		}
	}
}

// TestChannelBooleanParsing 保持与旧 Java 一致的布尔规范化，缺失和非法值不是 false。
func TestChannelBooleanParsing(t *testing.T) {
	for _, value := range []string{"true", " TRUE ", "false", " False "} {
		got, err := booleanValue(map[string]string{phoneMaster: value}, phoneMaster)
		if err != nil || got != strings.EqualFold(strings.TrimSpace(value), "true") {
			t.Fatal("合法布尔配置未正确解析")
		}
	}
	for _, values := range []map[string]string{nil, {phoneMaster: ""}, {phoneMaster: "1"}, {phoneMaster: "broken"}} {
		if _, err := booleanValue(values, phoneMaster); err == nil {
			t.Fatal("缺失或非法布尔值应返回服务器错误")
		}
	}
}
