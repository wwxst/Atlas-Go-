package settings

import (
	"encoding/json"
	"io"
	"log/slog"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
)

// TestTemplateInputBoundary 用 nil Service 保证非法查询、ID 和表单不能进入数据库层。
func TestTemplateInputBoundary(t *testing.T) {
	gin.SetMode(gin.TestMode)
	router := gin.New()
	RegisterTemplates(router.Group("/api/sys-user"), nil, slog.New(slog.NewTextHandler(io.Discard, nil)))
	const path = "/api/sys-user/sms-templates"
	for _, query := range []string{"page=", "page=0", "page=1000001", "page=abc", "pageSize=0", "pageSize=101", "pageSize=", "provider=", "provider=ALIYUN", "kind=other", "reviewStatus=other", "keyword=" + strings.Repeat("a", 101)} {
		w := httptest.NewRecorder()
		router.ServeHTTP(w, httptest.NewRequest("GET", path+"?"+query, nil))
		if w.Code != 400 {
			t.Fatal("非法模板查询未在边界拒绝")
		}
	}
	for _, method := range []string{"PUT", "DELETE"} {
		for _, id := range []string{"0", "-1", "9223372036854775808", "unknown"} {
			w := httptest.NewRecorder()
			router.ServeHTTP(w, httptest.NewRequest(method, path+"/"+id, strings.NewReader(`{}`)))
			if w.Code != 400 {
				t.Fatal("非法模板 ID 未在边界拒绝")
			}
		}
	}
	valid := map[string]any{"provider": "aliyun", "name": "Template", "templateCode": "SMS_TEST", "kind": "verification", "content": "Your code: ${code}", "variables": []string{"code"}, "reviewStatus": "approved", "enabled": false}
	for _, field := range []struct {
		key   string
		value any
	}{
		{"provider", ""}, {"provider", "other"}, {"name", " "}, {"name", strings.Repeat("😀", 41)},
		{"templateCode", strings.Repeat("a", 101)}, {"kind", "other"}, {"content", ""}, {"content", strings.Repeat("a", 1001)},
		{"variables", nil}, {"variables", []string{"code", "code"}}, {"variables", []string{"1code"}},
		{"variables", []string{" code"}}, {"variables", []string{strings.Repeat("a", 51)}},
		{"variables", []any{nil}}, {"variables", "code"}, {"reviewStatus", "other"}, {"enabled", nil}, {"enabled", "false"},
	} {
		input := make(map[string]any, len(valid))
		for k, v := range valid {
			input[k] = v
		}
		input[field.key] = field.value
		body, err := json.Marshal(input)
		if err != nil {
			t.Fatal(err)
		}
		w := httptest.NewRecorder()
		router.ServeHTTP(w, httptest.NewRequest("POST", path, strings.NewReader(string(body))))
		if w.Code != 400 || !strings.Contains(w.Body.String(), `"code":40000`) {
			t.Fatal("非法模板表单未在边界拒绝")
		}
	}
	for _, body := range []string{`{}`, `null`, `{} {}`, strings.Repeat(" ", 16<<10) + `{}`} {
		w := httptest.NewRecorder()
		router.ServeHTTP(w, httptest.NewRequest("POST", path, strings.NewReader(body)))
		if w.Code != 400 {
			t.Fatal("非法模板 JSON 未被拒绝")
		}
	}
}

func TestTemplateValidInput(t *testing.T) {
	enabled := false
	input := templateInput{Provider: "tencent", Name: " Name ", TemplateCode: " id ", Kind: "marketing", Content: " Content ", Variables: []string{}, ReviewStatus: "pending", Enabled: &enabled}
	if !input.valid() {
		t.Fatal("空变量数组和显式 false 应被接受")
	}
	input.Variables = make([]string, 21)
	if input.valid() {
		t.Fatal("超过20个变量不应被接受")
	}
	query, ok := parseTemplateQuery(url.Values{})
	if !ok || query.Page != 1 || query.PageSize != 20 {
		t.Fatal("模板查询默认分页错误")
	}
	query, ok = parseTemplateQuery(url.Values{"page": {"1000000"}, "pageSize": {"100"}, "keyword": {" Test "}, "provider": {"tencent"}, "kind": {"notification"}, "reviewStatus": {"rejected"}})
	if !ok || query.Keyword != "Test" || query.Page != 1000000 || query.PageSize != 100 {
		t.Fatal("合法边界筛选未被接受")
	}
}
