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

// 非法输入必须在 Handler 拒绝，不接触未初始化的持久化依赖。
func TestManagedSystemInputBoundary(t *testing.T) {
	router := gin.New()
	h := Handler{service: &Service{}, logger: slog.New(slog.NewTextHandler(io.Discard, nil))}
	h.RegisterSystemManagement(router.Group("/api/sys-user"), nil)
	const path = "/api/sys-user/sys-users"
	call := func(method, target, body string) {
		t.Helper()
		w := httptest.NewRecorder()
		router.ServeHTTP(w, httptest.NewRequest(method, path+target, strings.NewReader(body)))
		if w.Code != 400 || !strings.Contains(w.Body.String(), `"code":40000`) {
			t.Fatalf("%s %s 未按参数错误拒绝：%d", method, target, w.Code)
		}
	}
	for _, query := range []string{"page=0", "pageSize=101", "status=2", "createdAtOrder=", "createdAtOrder=ASC", "keyword=%FF", "keyword=%00", "keyword=" + url.QueryEscape(strings.Repeat("😀", 16))} {
		call("GET", "?"+query, "")
	}
	for _, body := range []string{
		`null`, `{"username":"example","nickname":"Test","password":"synthetic-password"}`,
		`{"username":"example","nickname":"Test","password":"synthetic-password","status":null}`,
		`{"username":"example","nickname":"Test","password":"synthetic-password","status":2}`,
		`{"username":"example","nickname":"Test","password":"short","status":1}`,
		`{"username":"example","nickname":"Test","password":"        ","status":1}`,
		`{"username":"example","nickname":"Test","password":"` + "bad\xff-password" + `","status":1}`,
		`{"username":"example","nickname":"Test","password":"synthetic-\uD800-pass","status":1}`,
		`{"username":"example","nickname":"Test","password":"synthetic-password","status":1} {}`,
		`{"username":"` + strings.Repeat("x", 20) + ` ","nickname":"Test","password":"synthetic-password","status":1}`,
	} {
		call("POST", "", body)
	}
	for _, body := range []string{`{}`, `{"username":" ","nickname":"Test"}`, `{"username":"test","nickname":"x\u0000"}`, `{"username":"test","nickname":"` + strings.Repeat("😀", 16) + `"}`} {
		call("PUT", "/2", body)
	}
	for _, body := range []string{`{}`, `{"status":null}`, `{"status":"0"}`, `{"status":1.0}`, `{"status":-1}`} {
		call("PATCH", "/2/status", body)
	}
	for _, id := range []string{"0", "-1", "9223372036854775808", "unknown"} {
		call("PUT", "/"+id, `{"username":"test","nickname":"Test"}`)
		call("PATCH", "/"+id+"/status", `{"status":1}`)
		call("PATCH", "/"+id+"/password", `{"password":"synthetic-password"}`)
	}
	for _, body := range []string{`{"password":null}`, `{"password":12345678}`, `{"password":"` + strings.Repeat("😀", 13) + `"}`, `{"password":"` + "bad\xff-password" + `"}`} {
		call("PATCH", "/2/password", body)
	}
}

// 合法替换字符、补充平面码点和字面反斜杠必须按原意接受，不能靠拒绝 U+FFFD 来验证。
func TestManagedSystemJSONUnicode(t *testing.T) {
	const high, low = `\uD83D`, `\uDE00`
	for _, body := range []string{
		`"plain"`, `"�"`, `"😀"`, `"` + high + low + `"`, `"\\uD800"`, `"\"😀"`,
	} {
		if !validAuthJSONUnicode([]byte(body)) {
			t.Fatal("合法 Unicode 文本被拒绝")
		}
	}
	for _, body := range []string{
		"\"bad\xff\"", `"\uD800"`, `"\uDC00"`, `"\uD83D "`, `"\uD83D\\uDE00"`, `"\\\uD800"`, `"\uD83D\uD83D"`,
	} {
		if validAuthJSONUnicode([]byte(body)) {
			t.Fatal("非法 Unicode 文本未在解码前拒绝")
		}
	}
}

func TestManagedSystemFormBoundaries(t *testing.T) {
	username, nickname := strings.Repeat("😀", 10), strings.Repeat("😀", 14)
	profile, ok := managedSystemForm(username, " "+nickname+" ")
	if !ok || profile.Username != username || profile.Nickname != nickname {
		t.Fatal("合法 UTF-16 长度或资料首尾空白处理错误")
	}
	query, ok := parseAccountListQuery(url.Values{"keyword": {strings.Repeat("😀", 15)}}, 30)
	if !ok || query.page != 1 || query.size != 10 || query.status != nil || query.order != "" {
		t.Fatal("系统用户列表应允许长度边界并保留空排序")
	}
	for _, password := range []string{"  secret  ", strings.Repeat("😀", 4), strings.Repeat("中", 24)} {
		if !validManagedSystemPassword(password) {
			t.Fatal("拒绝了合法的旧端密码长度")
		}
	}
	for _, password := range []string{"short", strings.Repeat("x", 25), strings.Repeat("😀", 13)} {
		if validManagedSystemPassword(password) {
			t.Fatal("接受了非法的旧端密码长度")
		}
	}
}
