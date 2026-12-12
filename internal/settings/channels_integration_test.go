package settings

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"sync"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/redis/go-redis/v9"
	"golang.org/x/crypto/bcrypt"

	"github.com/wwxst/Atlas-Go-/internal/auth"
	"github.com/wwxst/Atlas-Go-/internal/config"
	"github.com/wwxst/Atlas-Go-/internal/platform/apperr"
	"github.com/wwxst/Atlas-Go-/internal/platform/cache"
	"github.com/wwxst/Atlas-Go-/internal/platform/database"
	"github.com/wwxst/Atlas-Go-/internal/storage"
)

// TestChannelsIntegration 仅使用 CI 专用迁移库及 Redis，实际验证权限、HTTP、行锁与回滚。
func TestChannelsIntegration(t *testing.T) {
	dsn, addr := os.Getenv("ATLAS_TEST_SETTINGS_DATABASE_URL"), os.Getenv("ATLAS_TEST_REDIS_ADDR")
	if dsn == "" || addr == "" {
		t.Skip("需要独占已迁移 settings 测试库及 Redis")
	}
	ctx, cancel := context.WithTimeout(t.Context(), 45*time.Second)
	defer cancel()
	db, err := database.New(ctx, config.DatabaseConfig{URL: dsn, ConnectTimeout: 3 * time.Second, MaxOpenConns: 6, MaxIdleConns: 2, ConnMaxLifetime: time.Minute})
	if err != nil {
		t.Fatal("连接专用配置测试库失败")
	}
	sqlDB, err := db.DB()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = sqlDB.Close() })
	for _, table := range []string{"sys_user", "user_account"} {
		var count int64
		if err := db.WithContext(ctx).Table(table).Count(&count).Error; err != nil || count != 0 {
			t.Fatal("测试只允许独占空账号库")
		}
	}
	rdb, err := cache.NewClient(ctx, config.RedisConfig{Addr: addr, DB: 10, DialTimeout: time.Second, ReadTimeout: time.Second, WriteTimeout: time.Second})
	if err != nil {
		t.Fatal("连接专用测试 Redis 失败")
	}
	t.Cleanup(func() { _ = rdb.Close() })
	password := "isolated-channel-test"
	hash, err := bcrypt.GenerateFromPassword([]byte(password), bcrypt.DefaultCost)
	if err != nil {
		t.Fatal(err)
	}
	// 按正式空库流程分配 ID 1，测试后续创建时不手动修补 identity 序列。
	if err := auth.BootstrapAdmin(ctx, db, "channel-admin", "测试管理员", password); err != nil {
		t.Fatal("准备测试管理员失败")
	}
	if err := db.WithContext(ctx).Table("user_account").Create(map[string]any{"id": int64(9007199254740993), "user_no": "111111", "email": "channel@example.invalid", "password": string(hash)}).Error; err != nil {
		t.Fatal("准备测试普通用户失败")
	}
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	cfg := config.AuthConfig{Issuer: "web-project", AccessTTL: time.Minute, RefreshTTL: time.Hour, RateWindow: time.Minute, MaxConcurrent: 2, MaxByIP: 100, MaxByAccount: 50, CredentialKey: providerTestKey}
	authService := auth.NewService(db, rdb, cfg, make([]byte, 32), logger)
	pair, err := authService.LoginSystem(ctx, "127.0.0.1", "channel-admin", password)
	if err != nil {
		t.Fatal("测试管理员登录失败")
	}
	gin.SetMode(gin.TestMode)
	router := gin.New()
	if err := router.SetTrustedProxies(nil); err != nil {
		t.Fatal(err)
	}
	authHandler := auth.Register(router, authService, logger)
	service := NewService(db)
	systemGroup := router.Group("/api/sys-user", authHandler.Require(auth.System))
	Register(systemGroup, service, logger)
	RegisterProviders(systemGroup, NewProviderService(db, cfg.CredentialKey), logger)
	RegisterTemplates(systemGroup, NewTemplateService(db), logger)
	authHandler.RegisterUserManagement(systemGroup)
	storageService, err := storage.NewService(db, t.TempDir(), providerTestKey, logger)
	if err != nil {
		t.Fatal("准备测试文件存储失败")
	}
	authHandler.RegisterSystemManagement(systemGroup, storageService)
	storage.Register(systemGroup, storageService, logger)
	storage.RegisterPublic(router, storageService, logger)
	call := func(method, path, token, body string, status, code int) json.RawMessage {
		t.Helper()
		req := httptest.NewRequestWithContext(ctx, method, path, bytes.NewBufferString(body))
		req.Header.Set("Content-Type", "application/json")
		if token != "" {
			req.Header.Set("Authorization", "Bearer "+token)
		}
		w := httptest.NewRecorder()
		router.ServeHTTP(w, req)
		var response struct {
			Code int
			Msg  json.RawMessage
			Data json.RawMessage
		}
		if err := json.Unmarshal(w.Body.Bytes(), &response); err != nil || w.Code != status || response.Code != code {
			t.Fatalf("%s %s 的 HTTP/业务码为 %d/%d，预期 %d/%d", method, path, w.Code, response.Code, status, code)
		}
		if code == 200 && string(response.Msg) != "null" {
			t.Fatal("成功响应必须保留 msg:null")
		}
		return response.Data
	}
	const path = "/api/sys-user/auth-channels"
	call(http.MethodGet, path, "", "", 401, 40102)
	userData := call(http.MethodPost, "/api/user/auth/login", "", `{"targetType":"EMAIL","target":"channel@example.invalid","password":"isolated-channel-test"}`, 200, 200)
	var userPair auth.TokenPair
	if err := json.Unmarshal(userData, &userPair); err != nil || userPair.AccessToken == "" {
		t.Fatal("测试普通用户登录未签发会话")
	}
	call(http.MethodGet, path, userPair.AccessToken, "", 403, 40301)
	var result Channels
	if err := json.Unmarshal(call(http.MethodGet, path, pair.AccessToken, "", 200, 200), &result); err != nil || !result.PhoneEnabled || !result.EmailEnabled {
		t.Fatal("没有读取初始渠道配置")
	}
	for _, body := range []string{`{}`, `{"enabled":false}`, `{"enabled":null,"codeEnabled":true}`, `{"enabled":"true","codeEnabled":true}`, `{"enabled":true,"codeEnabled":true} {}`} {
		call(http.MethodPut, path+"/phone", pair.AccessToken, body, 400, 40000)
	}
	call(http.MethodPut, path+"/other", pair.AccessToken, `{"enabled":true,"codeEnabled":true}`, 400, 40000)
	if data := call(http.MethodPut, path+"/PHoNe", pair.AccessToken, `{"enabled":false,"codeEnabled":false}`, 200, 200); string(data) != "null" {
		t.Fatal("更新成功 data 必须为 null")
	}
	call(http.MethodPut, path+"/email", pair.AccessToken, `{"enabled":false,"codeEnabled":false}`, 400, 40018)
	state, err := service.Channels(ctx)
	if err != nil || state.PhoneEnabled || state.PhoneCodeEnabled || !state.EmailEnabled || !state.EmailCodeEnabled {
		t.Fatal("拒绝同时关闭时应保留原配置，且只更新目标渠道")
	}
	// 验证码开关关闭后密码登录仍成功，验证码发送立即读到新配置而拒绝。
	call(http.MethodPut, path+"/email", pair.AccessToken, `{"enabled":true,"codeEnabled":false}`, 200, 200)
	call(http.MethodPost, "/api/user/auth/login", "", `{"targetType":"EMAIL","target":"channel@example.invalid","password":"isolated-channel-test"}`, 200, 200)
	call(http.MethodPost, "/api/user/auth/send-code", "", `{"targetType":"EMAIL","target":"channel@example.invalid","scene":"LOGIN"}`, 400, 40011)
	call(http.MethodPut, path+"/email", pair.AccessToken, `{"enabled":false,"codeEnabled":false}`, 400, 40018)
	// 缺失第二条记录时，第一条总开关写入必须回滚。
	if err := db.WithContext(ctx).Exec("DELETE FROM sys_config WHERE config_key = ?", phoneCode).Error; err != nil {
		t.Fatal(err)
	}
	call(http.MethodGet, path, pair.AccessToken, "", 500, 50000)
	call(http.MethodPut, path+"/phone", pair.AccessToken, `{"enabled":true,"codeEnabled":true}`, 500, 50000)
	values, err := (repository{db: db}).load(ctx, []string{phoneMaster}, false)
	if err != nil || values[phoneMaster] != "false" {
		t.Fatal("缺失验证码配置时总开关更新未回滚")
	}
	if err := db.WithContext(ctx).Table("sys_config").Create(map[string]any{"config_key": phoneCode, "config_value": "false"}).Error; err != nil {
		t.Fatal(err)
	}
	if err := db.WithContext(ctx).Table("sys_config").Where("config_key = ?", emailMaster).Update("config_value", "broken").Error; err != nil {
		t.Fatal(err)
	}
	call(http.MethodGet, path, pair.AccessToken, "", 500, 50000)
	call(http.MethodPut, path+"/phone", pair.AccessToken, `{"enabled":true,"codeEnabled":true}`, 500, 50000)
	if err := db.WithContext(ctx).Table("sys_config").Where("config_key = ?", emailMaster).Update("config_value", "true").Error; err != nil {
		t.Fatal(err)
	}
	testProviderSettings(t, ctx, db, pair.AccessToken, userPair.AccessToken, call)
	testTemplateSettings(t, ctx, db, pair.AccessToken, userPair.AccessToken, call)
	testManagedUsers(t, ctx, db, rdb, pair.AccessToken, userPair.AccessToken, call)
	testManagedSystems(t, ctx, db, rdb, router, pair.AccessToken, userPair.AccessToken, call)
	testManagedUserStatus(t, ctx, db, pair.AccessToken, userPair, password, call)
	// 并发压力回归：两个请求各关闭一个总开关，恰好一个成功；真实锁等待另有观测用例。
	for range 8 {
		if err := service.updateChannel(ctx, "phone", true, true); err != nil {
			t.Fatal(err)
		}
		if err := service.updateChannel(ctx, "email", true, true); err != nil {
			t.Fatal(err)
		}
		start := make(chan struct{})
		results := make(chan error, 2)
		var wg sync.WaitGroup
		for _, channel := range []string{"phone", "email"} {
			wg.Go(func() { <-start; results <- service.updateChannel(ctx, channel, false, false) })
		}
		close(start)
		wg.Wait()
		close(results)
		success, rejected := 0, 0
		for err := range results {
			var appErr *apperr.Error
			switch {
			case err == nil:
				success++
			case errors.As(err, &appErr) && appErr.Code == 40018:
				rejected++
			default:
				t.Fatal("并发修改返回意外错误")
			}
		}
		state, err := service.Channels(ctx)
		if err != nil || success != 1 || rejected != 1 || state.PhoneEnabled == state.EmailEnabled {
			t.Fatal("并发关闭必须恰好成功一次并留下一个开启渠道")
		}
	}
	// Redis 故障仍由鉴权拒绝，不得因为配置查询是只读而放行。
	if err := rdb.Close(); err != nil && !errors.Is(err, redis.ErrClosed) {
		t.Fatal(err)
	}
	call(http.MethodGet, path, pair.AccessToken, "", 500, 50000)
	call(http.MethodGet, "/api/sys-user/users", pair.AccessToken, "", 500, 50000)
	call(http.MethodGet, managedSystemsPath, pair.AccessToken, "", 500, 50000)
	for _, providerPath := range []string{"/login-settings", "/login-providers/sms/aliyun", "/login-providers/sms/tencent", "/login-providers/email"} {
		call(http.MethodGet, "/api/sys-user"+providerPath, pair.AccessToken, "", 500, 50000)
	}
}
