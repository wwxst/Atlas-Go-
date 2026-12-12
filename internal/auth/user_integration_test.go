package auth

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/redis/go-redis/v9"
	"gorm.io/gorm"

	"github.com/wwxst/Atlas-Go-/internal/config"
	"github.com/wwxst/Atlas-Go-/internal/platform/credential"
	"github.com/wwxst/Atlas-Go-/internal/platform/database"
)

// TestUserAuthIntegration 验证真实 PostgreSQL、Redis、SMTP 传输和 HTTP 契约。
// SMTP 连接测试进程监听的本地服务器，不给外部地址发送真实验证码。
func TestUserAuthIntegration(t *testing.T) {
	dsn, addr := os.Getenv("ATLAS_TEST_AUTH_DATABASE_URL"), os.Getenv("ATLAS_TEST_REDIS_ADDR")
	if dsn == "" || addr == "" {
		t.Skip("需要已迁移的独占空库及真实 Redis")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
	defer cancel()
	db, err := database.New(ctx, config.DatabaseConfig{URL: dsn, ConnectTimeout: 3 * time.Second, MaxOpenConns: 4, MaxIdleConns: 2, ConnMaxLifetime: time.Minute})
	if err != nil {
		t.Fatal("连接测试 PostgreSQL 失败")
	}
	sqlDB, err := db.DB()
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if err := sqlDB.Close(); err != nil {
			t.Error(err)
		}
	}()
	var count int64
	if err := db.WithContext(ctx).Table("user_account").Count(&count).Error; err != nil || count != 0 {
		t.Fatal("认证测试只允许独占的空普通账号表")
	}
	cache := redis.NewClient(&redis.Options{Addr: addr, DB: 12})
	t.Cleanup(func() {
		if err := cache.Close(); err != nil {
			t.Error(err)
		}
	})
	if err := cache.Ping(ctx).Err(); err != nil {
		t.Fatal("连接测试 Redis 失败")
	}
	target := fmt.Sprintf("test-%d@example.invalid", time.Now().UnixNano())
	ct := contact{kind: email, value: target}
	var seed [32]byte
	_, _ = rand.Read(seed[:])
	cfg := config.AuthConfig{Issuer: "web-project", AccessTTL: 30 * time.Minute, RefreshTTL: 720 * time.Hour, RateWindow: time.Minute, MaxConcurrent: 2, MaxByIP: 100, MaxByAccount: 20, CredentialKey: base64.StdEncoding.EncodeToString(seed[:])}
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	// 模拟 UTC+8 应用宿主；数据库仍负责生成无时区字段的 UTC 时间。
	appDB := db.Session(&gorm.Session{NowFunc: func() time.Time { return time.Now().In(shanghai) }})
	s := NewService(appDB, cache, cfg, seed[:], logger)
	router := gin.New()
	if err := router.SetTrustedProxies(nil); err != nil {
		t.Fatal(err)
	}
	Register(router, s, logger)
	call := newUserAuthCaller(t, ctx, router)
	// 首先验证未配置发送真实失败，不冒充成功；使用不同目标隔离发送间隔。
	const prefix = "/api/user/auth"
	call(http.MethodPost, prefix+"/send-code", "", map[string]string{"target": "unsent-" + target, "targetType": email, "scene": "REGISTER"}, 500, 50000)
	listener, messages, roots := smtpFixture(t, false)
	provider := newProviderSender(s.accounts, cfg.CredentialKey)
	provider.smtpRoots = roots
	s.sender = provider
	_, port, err := net.SplitHostPort(listener.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	password := base64.RawURLEncoding.EncodeToString(seed[:18])
	cipher := credential.Cipher{Key: cfg.CredentialKey}
	encrypted, err := cipher.Encrypt(password)
	if err != nil {
		t.Fatal(err)
	}
	for key, v := range map[string]string{"host": "127.0.0.1", "port": port, "username": "fixture", "password": encrypted, "from-address": "sender@example.invalid", "from-name": "Atlas", "security": "SSL"} {
		res := db.WithContext(ctx).Table("sys_config").Where("config_key = ?", "auth.email.smtp."+key).Update("config_value", v)
		if res.Error != nil || res.RowsAffected != 1 {
			t.Fatal("准备 SMTP 隔离测试配置失败")
		}
	}
	readCode := func(scene, recipient, token string) string {
		t.Helper()
		return readUserAuthCode(t, ctx, call, messages, scene, recipient, token)
	}
	registerCode := readCode("REGISTER", target, "")
	call(http.MethodPost, prefix+"/send-code", "", map[string]string{"target": target, "targetType": email, "scene": "REGISTER"}, 400, 40012)
	key := "auth:code:" + codeKey(registerScene, ct)
	if ttl, err := cache.TTL(ctx, key).Result(); err != nil || ttl < 295*time.Second || ttl > 300*time.Second {
		t.Fatal("验证码 TTL 不正确")
	}
	registerBody := map[string]string{"target": target, "targetType": email, "code": registerCode, "password": password}
	data := call(http.MethodPost, prefix+"/register", "", registerBody, 200, 200)
	var pair TokenPair
	if err := json.Unmarshal(data, &pair); err != nil || pair.AccessToken == "" || pair.RefreshToken == "" {
		t.Fatal("注册没有签发双 Token")
	}
	call(http.MethodPost, prefix+"/register", "", registerBody, 400, 40015)
	data = call(http.MethodGet, "/api/user/me", pair.AccessToken, nil, 200, 200)
	var me struct {
		ID, Email, UserNo, CreatedAt string
		Phone                        *string
	}
	var committedIDs []int64
	if err := db.WithContext(ctx).Table("user_account").Where("email = ?", target).Pluck("id", &committedIDs).Error; err != nil || len(committedIDs) != 1 {
		t.Fatal("正常注册未提交唯一账号")
	}
	if err := json.Unmarshal(data, &me); err != nil || me.ID != strconv.FormatInt(committedIDs[0], 10) || me.Email != target || len(me.UserNo) != 6 || me.Phone != nil || strings.HasSuffix(me.CreatedAt, "Z") {
		t.Fatal("当前用户资料未遵守字符串 ID 和字段契约")
	}
	createdAt, err := time.Parse("2006-01-02T15:04:05", me.CreatedAt)
	if err != nil || time.Since(createdAt).Abs() > time.Minute {
		t.Fatal("注册时间应来自数据库 UTC 默认值，不受应用宿主时区影响")
	}
	call(http.MethodGet, "/api/sys-user/auth/me", pair.AccessToken, nil, 403, 40301)
	call(http.MethodPut, "/api/user/me", pair.AccessToken, map[string]string{"nickname": "测试账号"}, 200, 200)
	call(http.MethodPost, prefix+"/refresh", "", map[string]string{"refreshToken": pair.RefreshToken}, 200, 200)
	call(http.MethodPost, prefix+"/login", "", map[string]string{"target": target, "targetType": email, "password": password}, 200, 200)
	loginCode := readCode("LOGIN", target, "")
	loginBody := map[string]string{"target": target, "targetType": email, "code": loginCode}
	call(http.MethodPost, prefix+"/login", "", loginBody, 200, 200)
	call(http.MethodPost, prefix+"/login", "", loginBody, 400, 40014)
	resetCode := readCode("RESET_PASSWORD", target, "")
	call(http.MethodPut, "/api/user/me/password", pair.AccessToken, map[string]string{"target": target, "targetType": email, "code": resetCode, "newPassword": "new-" + password}, 200, 200)
	call(http.MethodGet, "/api/user/me", pair.AccessToken, nil, 401, 40102)
	call(http.MethodPost, prefix+"/refresh", "", map[string]string{"refreshToken": pair.RefreshToken}, 401, 40104)
	call(http.MethodPost, prefix+"/logout", pair.AccessToken, nil, 200, 200)
	// 已失效的旧会话不参与换绑；用新密码登录后再验证旧、新目标各自的验证码。
	data = call(http.MethodPost, prefix+"/login", "", map[string]string{"target": target, "targetType": email, "password": "new-" + password}, 200, 200)
	if err := json.Unmarshal(data, &pair); err != nil || pair.AccessToken == "" {
		t.Fatal("新密码登录未返回会话")
	}
	call(http.MethodPost, prefix+"/send-code", "", map[string]string{"target": target, "targetType": email, "scene": "REBIND_OLD"}, 401, 40102)
	newTarget := "new-" + target
	oldCode := readCode("REBIND_OLD", target, pair.AccessToken)
	newCode := readCode("REBIND_NEW", newTarget, pair.AccessToken)
	call(http.MethodPut, "/api/user/me/email", pair.AccessToken, map[string]string{"oldTarget": target, "oldTargetType": email, "oldCode": oldCode, "newEmail": newTarget, "newCode": newCode}, 200, 200)
	data = call(http.MethodGet, "/api/user/me", pair.AccessToken, nil, 200, 200)
	if err := json.Unmarshal(data, &me); err != nil || me.Email != newTarget {
		t.Fatal("未保存通过验证码验证的新联系方式")
	}
	// 模拟新邮箱在签发验证码后被其他账号占用。应优先返回已绑定，不能修改当前账号。
	occupied := "occupied-" + target
	oldCode = readCode("REBIND_OLD", newTarget, pair.AccessToken)
	_ = readCode("REBIND_NEW", occupied, pair.AccessToken)
	if err := db.WithContext(ctx).Table("user_account").Create(map[string]any{"id": 42, "user_no": "000042", "email": occupied}).Error; err != nil {
		t.Fatal("准备竞争占用的账号失败")
	}
	call(http.MethodPut, "/api/user/me/email", pair.AccessToken, map[string]string{"oldTarget": newTarget, "oldTargetType": email, "oldCode": oldCode, "newEmail": occupied, "newCode": "000000"}, 400, 40017)
	data = call(http.MethodGet, "/api/user/me", pair.AccessToken, nil, 200, 200)
	if err := json.Unmarshal(data, &me); err != nil || me.Email != newTarget {
		t.Fatal("新邮箱被占用时不应变更原邮箱")
	}
	// 管理更新已写入后，如果用于响应的在线查询失败，不能提交修改再返回失败。
	closedCache := redis.NewClient(&redis.Options{Addr: addr, DB: 12})
	if err := closedCache.Close(); err != nil {
		t.Fatal("准备 Redis 故障客户端失败")
	}
	management := userManagementService{accounts: s.accounts, sessions: sessionStore{cache: closedCache}}
	id, err := strconv.ParseInt(me.ID, 10, 64)
	if err != nil {
		t.Fatal("测试账号 ID 无法解析")
	}
	candidate := "failed-edit@example.invalid"
	if _, err := management.edit(ctx, id, managedUserEdit{nickname: "不应写入", email: &candidate}); !errors.Is(err, redis.ErrClosed) {
		t.Fatal("在线状态故障未明确向上返回")
	}
	row, err := s.accounts.managedUserByID(ctx, id)
	if err != nil || row.Email == nil || *row.Email != newTarget || row.Nickname == nil || *row.Nickname != "测试账号" {
		t.Fatal("在线依赖故障时，管理更新没有完整回滚")
	}
	t.Run("registration_commit_failure", func(t *testing.T) {
		checkRegistrationCommitFailure(t, ctx, dsn, cache, cfg, seed[:], provider, messages, "commit-"+target, password)
	})
	t.Run("registration_session_rejected", func(t *testing.T) {
		t.Run("password", func(t *testing.T) {
			checkRegistrationSessionRejected(t, ctx, appDB, cache, cfg, seed[:], provider, messages, "redis-password-"+target, password)
		})
		t.Run("verification_code", func(t *testing.T) {
			checkRegistrationSessionRejected(t, ctx, appDB, cache, cfg, seed[:], provider, messages, "redis-code-"+target, "")
		})
	})
	t.Run("registration_reply_lost", func(t *testing.T) {
		t.Run("password", func(t *testing.T) {
			checkRegistrationReplyLost(t, ctx, sqlDB, router, messages, "lost-password-"+target, password)
		})
		t.Run("verification_code", func(t *testing.T) {
			checkRegistrationReplyLost(t, ctx, sqlDB, router, messages, "lost-code-"+target, "")
		})
	})
}

type userAuthCaller func(method, path, token string, body any, wantStatus, wantCode int) json.RawMessage

// newUserAuthCaller 使用实际 Handler 并检查响应包装，不在测试失败时回显凭据或响应正文。
func newUserAuthCaller(t *testing.T, ctx context.Context, router *gin.Engine) userAuthCaller {
	t.Helper()
	return func(method, path, token string, body any, wantStatus, wantCode int) json.RawMessage {
		t.Helper()
		encoded, err := json.Marshal(body)
		if err != nil {
			t.Fatal(err)
		}
		req := httptest.NewRequestWithContext(ctx, method, path, bytes.NewReader(encoded))
		req.Header.Set("Content-Type", "application/json")
		if token != "" {
			req.Header.Set("Authorization", "Bearer "+token)
		}
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, req)
		var result struct {
			Code int
			Data json.RawMessage
			Msg  json.RawMessage
		}
		if err := json.Unmarshal(rec.Body.Bytes(), &result); err != nil || rec.Code != wantStatus || result.Code != wantCode {
			t.Fatalf("%s %s: HTTP=%d 业务码=%d；预期 %d/%d", method, path, rec.Code, result.Code, wantStatus, wantCode)
		}
		if wantCode == 200 {
			if !bytes.Equal(result.Msg, []byte("null")) || len(result.Data) == 0 {
				t.Fatalf("%s %s: 成功包装缺少 msg:null 或 data", method, path)
			}
		} else {
			var msg string
			if !bytes.Equal(result.Data, []byte("null")) || json.Unmarshal(result.Msg, &msg) != nil || strings.TrimSpace(msg) == "" {
				t.Fatalf("%s %s: 失败包装缺少消息或 data:null", method, path)
			}
			if wantStatus == http.StatusInternalServerError && msg != "服务器内部错误" {
				t.Fatalf("%s %s: 服务器错误未使用通用消息", method, path)
			}
			if wantCode == 40015 && msg != "该手机号或邮箱已注册，请使用密码或登录验证码登录" {
				t.Fatalf("%s %s: 已注册响应缺少登录指引", method, path)
			}
		}
		return result.Data
	}
}

// readUserAuthCode 通过真实发送链路取验证码；仅测试进程的环回 TLS 接收器会收到邮件。
func readUserAuthCode(t *testing.T, ctx context.Context, call userAuthCaller, messages <-chan fixtureMail, scene, recipient, token string) string {
	t.Helper()
	body := map[string]string{"target": "  " + strings.ToUpper(recipient) + "  ", "targetType": email, "scene": scene}
	call(http.MethodPost, "/api/user/auth/send-code", token, body, 200, 200)
	select {
	case msg := <-messages:
		if msg.recipient != recipient {
			t.Fatal("本地 SMTP 信封未发给当前合成目标")
		}
		_, after, ok := strings.Cut(readFixtureMailBody(t, msg.data), "您的验证码为：")
		if !ok || len(after) < 6 || !codeFormat.MatchString(after[:6]) {
			t.Fatal("本地 SMTP 未收到正确验证码邮件")
		}
		return after[:6]
	case <-ctx.Done():
		t.Fatal("等待本地 SMTP 超时")
		return ""
	}
}
