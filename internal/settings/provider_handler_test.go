package settings

import (
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
)

// TestProviderInputBoundary 用 nil Service 证明非法表单不会触碰持久化或密钥。
func TestProviderInputBoundary(t *testing.T) {
	gin.SetMode(gin.TestMode)
	router := gin.New()
	RegisterProviders(router.Group("/api/sys-user"), nil, slog.New(slog.NewTextHandler(io.Discard, nil)))
	cases := []struct{ path, body string }{
		{"/login-settings", `{}`},
		{"/login-settings", `{"phoneLoginEnabled":true,"emailLoginEnabled":null,"smsProvider":"aliyun"}`},
		{"/login-settings", `{"phoneLoginEnabled":true,"emailLoginEnabled":true,"smsProvider":"ALIYUN"}`},
		{"/login-settings", `{"phoneLoginEnabled":true,"emailLoginEnabled":true,"smsProvider":"aliyun"} {}`},
		{"/login-providers/sms/aliyun", `{"accessKeyId":"id","signName":"Atlas","templateCode":"SMS_1"}`},
		{"/login-providers/sms/tencent", `{"secretId":"id","secretKey":"","sdkAppId":"1400","signName":"Atlas","templateId":"1","region":"unknown"}`},
	}
	valid := map[string]any{"host": "smtp.example.invalid", "port": 465, "username": "sender", "password": "", "fromAddress": "sender@example.invalid", "fromName": "Atlas", "security": "SSL"}
	for _, field := range []struct {
		key   string
		value any
	}{
		{"security", "NONE"}, {"security", "ssl"}, {"security", "STARTTLS "},
		{"password", nil}, {"password", strings.Repeat("a", 129)},
		{"port", 0}, {"port", 65536}, {"port", "465"}, {"port", nil},
		{"host", "smtp://example.invalid"}, {"host", "smtp.example.invalid\r\n"}, {"host", strings.Repeat("x", 256)},
		{"username", "user\r\nAUTH"}, {"username", "user\x00name"},
		{"fromAddress", "Name <sender@example.invalid>"}, {"fromAddress", "not-an-email"},
		{"fromName", "Atlas\nInjected"}, {"fromName", strings.Repeat("😀", 41)},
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
		cases = append(cases, struct{ path, body string }{"/login-providers/email", string(body)})
	}
	cases = append(cases, struct{ path, body string }{"/login-providers/email", strings.Repeat(" ", 16<<10) + `{}`})
	for i, tc := range cases {
		w := httptest.NewRecorder()
		router.ServeHTTP(w, httptest.NewRequest(http.MethodPut, "/api/sys-user"+tc.path, strings.NewReader(tc.body)))
		if w.Code != 400 || !strings.Contains(w.Body.String(), `"code":40000`) {
			t.Fatalf("配置非法输入 %d 未在 HTTP 边界拒绝：%d", i, w.Code)
		}
	}
}

// TestProviderValidation 保持长度、保留密钥与两种 TLS 输入的边界，不打印候选凭据。
func TestProviderValidation(t *testing.T) {
	secret := "  synthetic password  "
	if !(aliyunUpdate{AccessKeyID: " id ", AccessKeySecret: &secret, SignName: " Atlas ", TemplateCode: "SMS_1"}).valid() {
		t.Fatal("正常阿里云表单被拒绝")
	}
	if (aliyunUpdate{AccessKeyID: "id", AccessKeySecret: &secret, SignName: strings.Repeat("😀", 26), TemplateCode: "SMS_1"}).valid() {
		t.Fatal("UTF-16 长度超过限制仍被接受")
	}
	for _, mode := range []string{"SSL", "STARTTLS"} {
		if !(emailUpdate{Host: "smtp.example.invalid", Port: 65535, Username: "user", Password: &secret, FromAddress: "sender@example.invalid", FromName: "Atlas", Security: mode}).valid() {
			t.Fatal("合法 TLS SMTP 配置被拒绝")
		}
	}
	for _, region := range []string{"ap-guangzhou", "ap-shanghai", "ap-beijing", "ap-chengdu", "ap-hongkong", "ap-singapore"} {
		if !(tencentUpdate{SecretID: "id", SecretKey: &secret, SDKAppID: "1400", SignName: "Atlas", TemplateID: "1", Region: region}).valid() {
			t.Fatal("旧契约允许的腾讯云地域被拒绝")
		}
	}
}
