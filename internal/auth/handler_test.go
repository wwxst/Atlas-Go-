package auth

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
)

type deadlineRecorder struct {
	*httptest.ResponseRecorder
	deadlines []time.Time
}

func (w *deadlineRecorder) SetReadDeadline(deadline time.Time) error {
	w.deadlines = append(w.deadlines, deadline)
	return nil
}

// TestDecodeJSONBodyDeadline 验证 Gin 下层的期限覆盖整个请求体，只有读到 EOF 才解除。
func TestDecodeJSONBodyDeadline(t *testing.T) {
	for _, test := range []struct {
		name, body string
		want       bool
	}{
		{"完整 JSON", `{"username":"fixture"}`, true},
		{"尾随值", `{"username":"fixture"} {}`, false},
		{"超出大小限制", `{"username":"` + strings.Repeat("x", 16<<10) + `"}`, false},
	} {
		t.Run(test.name, func(t *testing.T) {
			gin.SetMode(gin.TestMode)
			w := &deadlineRecorder{ResponseRecorder: httptest.NewRecorder()}
			c, _ := gin.CreateTestContext(w)
			c.Request = httptest.NewRequest(http.MethodPost, "/", strings.NewReader(test.body))
			var dst struct{ Username string }
			start := time.Now()
			if got := decodeJSON(c, &dst); got != test.want {
				t.Fatalf("请求体校验结果为 %t，预期 %t", got, test.want)
			}
			if len(w.deadlines) == 0 || w.deadlines[0].Before(start.Add(authBodyReadTimeout)) || w.deadlines[0].After(time.Now().Add(authBodyReadTimeout)) {
				t.Fatal("未设置有界的请求体期限")
			}
			if test.want {
				if len(w.deadlines) != 2 || !w.deadlines[1].IsZero() {
					t.Fatal("读到 EOF 后应清除期限以便连接复用")
				}
			} else if len(w.deadlines) != 1 {
				t.Fatal("校验失败不应提前清除期限")
			}
		})
	}
}
