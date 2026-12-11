package auth

import (
	"io"
	"log/slog"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
)

// 错误输入用无 DB 的 Handler 验证，必须在 HTTP 边界返回既有参数错误。
func TestManagedUserInputBoundary(t *testing.T) {
	router := gin.New()
	h := Handler{service: &Service{}, logger: slog.New(slog.NewTextHandler(io.Discard, nil))}
	h.RegisterUserManagement(router.Group("/api/sys-user"))
	const path = "/api/sys-user/users"
	call := func(method, path, body string) {
		t.Helper()
		w := httptest.NewRecorder()
		router.ServeHTTP(w, httptest.NewRequest(method, path, strings.NewReader(body)))
		if w.Code != 400 || !strings.Contains(w.Body.String(), `"code":40000`) {
			t.Fatal("非法管理请求未在 HTTP 入口拒绝")
		}
	}
	for _, query := range []string{"page=", "page=0", "page=2147483648", "pageSize=101", "pageSize=bad", "status=2", "status=1.0", "createdAtOrder=", "createdAtOrder=DESC", "keyword=%GG", "keyword=%00", "keyword=" + url.QueryEscape(strings.Repeat("😀", 26))} {
		call("GET", path+"?"+query, "")
	}
	for _, id := range []string{"0", "-1", "9223372036854775808", "unknown"} {
		call("PUT", path+"/"+id, `{"nickname":"Test","email":"test@example.invalid"}`)
		call("PATCH", path+"/"+id+"/status", `{"status":0}`)
	}
	for _, body := range []string{`{}`, `{"status":null}`, `{"status":2}`, `{"status":"0"}`, `{"status":0} {}`} {
		call("PATCH", path+"/9007199254740993/status", body)
	}
	for _, body := range []string{`null`, `{}`, `{"nickname":" ","email":"x@example.invalid"}`, `{"nickname":"Test","phone":null,"email":" "}`, `{"nickname":"Test","phone":123}`, `{"nickname":"Test","phone":"123"}`, `{"nickname":"Test","email":"invalid"}`, `{"nickname":"Test","email":"x@example.invalid"} {}`, `{"nickname":"` + strings.Repeat("😀", 26) + `","email":"x@example.invalid"}`} {
		call("PUT", path+"/9007199254740993", body)
	}
}

func TestManagedUserQueryAndContacts(t *testing.T) {
	query, ok := parseManagedUserQuery(url.Values{})
	if !ok || query.page != 1 || query.size != 10 || query.status != nil || query.ascending {
		t.Fatal("普通用户列表分页默认值不正确")
	}
	query, ok = parseManagedUserQuery(url.Values{"page": {"2147483647"}, "pageSize": {"100"}, "status": {"0"}, "createdAtOrder": {"asc"}, "keyword": {" name "}})
	if !ok || query.page != 2147483647 || query.size != 100 || query.status == nil || *query.status != 0 || !query.ascending || query.keyword != "name" {
		t.Fatal("合法的查询边界未正确处理")
	}
	if got, err := managedUserContact(email, " Test@EXAMPLE.INVALID "); err != nil || got == nil || *got != "test@example.invalid" {
		t.Fatal("邮箱没有复用认证规范化")
	}
	if got, err := managedUserContact(phone, " \t "); err != nil || got != nil {
		t.Fatal("空白联系方式应按清空处理")
	}
}
