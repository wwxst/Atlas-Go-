package auth

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/redis/go-redis/v9"

	"github.com/wwxst/Atlas-Go-/internal/config"
	"github.com/wwxst/Atlas-Go-/internal/platform/database"
)

// TestSystemAuthIntegration 使用独占空迁移库和真实 Redis 验证 HTTP、版本、会话与限流链路。
func TestSystemAuthIntegration(t *testing.T) {
	dsn, addr := os.Getenv("ATLAS_TEST_AUTH_DATABASE_URL"), os.Getenv("ATLAS_TEST_REDIS_ADDR")
	if dsn == "" || addr == "" {
		t.Skip("需要独占的已迁移空库 ATLAS_TEST_AUTH_DATABASE_URL 和测试 Redis")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	db, err := database.New(ctx, config.DatabaseConfig{URL: dsn, ConnectTimeout: 3 * time.Second, MaxOpenConns: 4, MaxIdleConns: 2, ConnMaxLifetime: time.Minute})
	if err != nil {
		t.Fatal("连接测试 PostgreSQL 失败")
	}
	sqlDB, err := db.DB()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := sqlDB.Close(); err != nil {
			t.Error(err)
		}
	})
	rdb := redis.NewClient(&redis.Options{Addr: addr, DB: 11})
	t.Cleanup(func() {
		if err := rdb.Close(); err != nil {
			t.Error(err)
		}
	})
	if err := rdb.Ping(ctx).Err(); err != nil {
		t.Fatal("连接测试 Redis 失败")
	}
	var seed [32]byte
	_, _ = rand.Read(seed[:])
	username := "t" + base64.RawURLEncoding.EncodeToString(seed[:9])
	password := base64.RawURLEncoding.EncodeToString(seed[12:28])
	if err := BootstrapAdmin(ctx, db, username, "测试管理员", password); err != nil {
		t.Fatal(err)
	}
	if err := BootstrapAdmin(ctx, db, username, "测试管理员", password); err == nil {
		t.Fatal("非空账号表不能重复初始化")
	}
	cfg := config.AuthConfig{Issuer: "web-project", AccessTTL: 30 * time.Minute, RefreshTTL: 720 * time.Hour, RateWindow: time.Minute, MaxConcurrent: 2, MaxByIP: 100, MaxByAccount: 8}
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	s := NewService(db, rdb, cfg, seed[:], logger)
	router := gin.New()
	if err := router.SetTrustedProxies(nil); err != nil {
		t.Fatal(err)
	}
	h := Register(router, s, logger)
	router.GET("/test-user-protected", h.Require(User), func(c *gin.Context) { ok(c, nil) })
	type result struct {
		Code int
		Msg  *string
		Data json.RawMessage
	}
	call := func(method, path, token string, body any, status, code int) result {
		t.Helper()
		var b []byte
		if body != nil {
			b, err = json.Marshal(body)
			if err != nil {
				t.Fatal(err)
			}
		}
		req := httptest.NewRequestWithContext(ctx, method, path, bytes.NewReader(b))
		req.Header.Set("Content-Type", "application/json")
		if token != "" {
			req.Header.Set("Authorization", "Bearer "+token)
		}
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, req)
		var got result
		if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil || rec.Code != status || got.Code != code || (code == 200) != (got.Msg == nil) {
			t.Fatalf("%s %s：HTTP/code=%d/%d，期望 %d/%d", method, path, rec.Code, got.Code, status, code)
		}
		return got
	}
	prefix := "/api/sys-user/auth"
	creds := map[string]string{"username": username, "password": password}
	login := func() TokenPair {
		t.Helper()
		var tokens TokenPair
		v := call(http.MethodPost, prefix+"/login", "", creds, 200, 200)
		if err := json.Unmarshal(v.Data, &tokens); err != nil || tokens.AccessToken == "" || tokens.RefreshToken == "" {
			t.Fatal("登录结果未返回双 Token")
		}
		return tokens
	}
	pair := login()
	claims, _, err := s.tokens.verify(pair.AccessToken, accessToken, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	key := sessionKey(System, claims.SessionID)
	t.Cleanup(func() {
		if err := rdb.Del(context.Background(), key, presenceKey(System, 1)).Err(); err != nil {
			t.Error(err)
		}
	})
	ttlBefore, err := rdb.PTTL(ctx, key).Result()
	if err != nil || ttlBefore < cfg.RefreshTTL-time.Second || ttlBefore > cfg.RefreshTTL {
		t.Fatal("Redis 会话 TTL 不等于 Refresh 生命周期")
	}
	me := call(http.MethodGet, prefix+"/me", pair.AccessToken, nil, 200, 200)
	var profile struct {
		ID       int64
		Username string
		Nickname string
	}
	if err := json.Unmarshal(me.Data, &profile); err != nil || profile.ID != 1 || profile.Username != username || profile.Nickname != "测试管理员" {
		t.Fatal("系统资料不符合契约")
	}
	call(http.MethodGet, "/test-user-protected", pair.AccessToken, nil, 403, 40301)
	call(http.MethodGet, prefix+"/me", pair.RefreshToken, nil, 401, 40102)
	call(http.MethodPost, prefix+"/refresh", "", map[string]string{"refreshToken": pair.AccessToken}, 401, 40104)
	body := map[string]string{"refreshToken": pair.RefreshToken}
	for range 2 {
		refreshed := call(http.MethodPost, prefix+"/refresh", "", body, 200, 200)
		var data map[string]string
		if err := json.Unmarshal(refreshed.Data, &data); err != nil || len(data) != 1 || data["accessToken"] == "" {
			t.Fatal("Refresh 仅应返回 Access Token")
		}
	}
	ttlAfter, err := rdb.PTTL(ctx, key).Result()
	if err != nil || ttlAfter > ttlBefore || ttlAfter < cfg.RefreshTTL-time.Second {
		t.Fatal("Refresh 不应延长会话 TTL")
	}
	call(http.MethodPost, prefix+"/logout", pair.RefreshToken, nil, 401, 40102)
	call(http.MethodPost, prefix+"/logout", pair.AccessToken, nil, 200, 200)
	call(http.MethodPost, prefix+"/logout", pair.AccessToken, nil, 200, 200)
	call(http.MethodGet, prefix+"/me", pair.AccessToken, nil, 401, 40102)
	call(http.MethodPost, prefix+"/refresh", "", body, 401, 40104)
	pair = login()
	claims, _, err = s.tokens.verify(pair.AccessToken, accessToken, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	secondKey := sessionKey(System, claims.SessionID)
	t.Cleanup(func() {
		if err := rdb.Del(context.Background(), secondKey).Err(); err != nil {
			t.Error(err)
		}
	})
	// 使用关闭的独立 Redis 客户端模拟连接故障，保留真实 Redis 内的有效会话。
	closed := redis.NewClient(rdb.Options())
	if err := closed.Close(); err != nil {
		t.Fatal(err)
	}
	rdbOriginal := s.sessions.cache
	s.sessions.cache = closed
	call(http.MethodGet, prefix+"/me", pair.AccessToken, nil, 500, 50000)
	s.sessions.cache = rdbOriginal
	if err := db.WithContext(ctx).Exec("UPDATE sys_user SET auth_version = auth_version + 1 WHERE id = 1").Error; err != nil {
		t.Fatal("更新测试账号版本失败")
	}
	call(http.MethodGet, prefix+"/me", pair.AccessToken, nil, 401, 40102)
	call(http.MethodPost, prefix+"/refresh", "", map[string]string{"refreshToken": pair.RefreshToken}, 401, 40104)
	call(http.MethodPost, prefix+"/login", "", map[string]string{"username": username, "password": "incorrect"}, 401, 40101)
	// 两次成功、六次失败，共用同一账号配额。
	for range 5 {
		call(http.MethodPost, prefix+"/login", "", map[string]string{"username": username, "password": "incorrect"}, 401, 40101)
	}
	call(http.MethodPost, prefix+"/login", "", creds, 429, 42901)
	if metrics := s.login.metrics(); metrics.VerificationCount != 8 || metrics.RedisRateLimitedCount != 1 || metrics.CurrentConcurrent != 0 {
		t.Fatal("登录聚合指标与实际执行次数不符")
	}
}
