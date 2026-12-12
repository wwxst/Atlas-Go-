package auth

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"strconv"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/redis/go-redis/v9"
	"gorm.io/gorm"

	"github.com/wwxst/Atlas-Go-/internal/config"
	"github.com/wwxst/Atlas-Go-/internal/platform/database"
)

// checkRegistrationCommitFailure 验证提交失败不会留下账号、会话或在线标记，且能通过新验证码恢复。
// 只在单条新 PostgreSQL 连接的临时表上注入可延迟外键，不改变业务表或已发布迁移。
func checkRegistrationCommitFailure(t *testing.T, ctx context.Context, dsn string, cache *redis.Client, cfg config.AuthConfig,
	signingKey []byte, provider providerSender, messages <-chan fixtureMail, target, password string,
) {
	t.Helper()
	// 单独连接池避免主用例已缓存的查询计划仍指向 public；关闭连接同时销毁临时表。
	db, err := database.New(ctx, config.DatabaseConfig{URL: dsn, ConnectTimeout: 3 * time.Second, MaxOpenConns: 1, MaxIdleConns: 1})
	if err != nil {
		t.Fatal("无法连接注册故障实验的独占 PostgreSQL")
	}
	pool, err := db.DB()
	if err != nil {
		t.Fatal("无法取得注册故障实验的连接池")
	}
	defer func() {
		if err := pool.Close(); err != nil {
			t.Error("关闭注册故障实验连接池失败")
		}
	}()
	if err := db.WithContext(ctx).Connection(func(conn *gorm.DB) error {
		// 保留已固定的物理连接，每次查询仍须使用新 Statement，不能沿用上一次的 Model 或 WHERE。
		conn = conn.Session(&gorm.Session{NewDB: true})
		if err := conn.Exec(`CREATE TEMP TABLE user_account (LIKE public.user_account INCLUDING ALL)`).Error; err != nil {
			t.Fatal("无法从实际迁移表创建注册实验临时表")
		}
		var resolvesToTemp bool
		if err := conn.Raw(`SELECT to_regclass('user_account') IS NOT DISTINCT FROM 'pg_temp.user_account'::regclass`).Scan(&resolvesToTemp).Error; err != nil || !resolvesToTemp {
			t.Fatal("注册实验未解析到临时账号表，禁止发起写请求")
		}
		for _, sql := range []string{
			`CREATE TEMP TABLE registration_allowed_email (email VARCHAR(100) PRIMARY KEY)`,
			// 默认延迟到 COMMIT；INSERT 成功后仍会进入原有 Redis 写入路径。
			`ALTER TABLE pg_temp.user_account ADD CONSTRAINT registration_commit_gate
				FOREIGN KEY (email) REFERENCES pg_temp.registration_allowed_email(email) DEFERRABLE INITIALLY DEFERRED`,
		} {
			if err := conn.Exec(sql).Error; err != nil {
				t.Fatal("设置 PostgreSQL 提交故障夹具失败")
			}
		}

		var sqlState string
		logger := slog.New(slog.NewTextHandler(io.Discard, &slog.HandlerOptions{
			ReplaceAttr: func(_ []string, attr slog.Attr) slog.Attr {
				// 只捕获 SQLSTATE；驱动错误详情可能含合成联系方式，不记录原文。
				if err, ok := attr.Value.Any().(error); attr.Key == "error" && ok {
					var state interface{ SQLState() string }
					if errors.As(err, &state) {
						sqlState = state.SQLState()
					}
				}
				return attr
			},
		}))
		s := NewService(conn, cache, cfg, signingKey, logger)
		s.sender = provider
		router := gin.New()
		if err := router.SetTrustedProxies(nil); err != nil {
			t.Fatal("设置注册实验路由失败")
		}
		Register(router, s, logger)
		call := newUserAuthCaller(t, ctx, router)
		accountIDs := func() []int64 {
			t.Helper()
			var ids []int64
			if err := conn.Table("pg_temp.user_account").Where("email = ?", target).Pluck("id", &ids).Error; err != nil {
				t.Fatal("读取事务结束后的注册账号失败")
			}
			return ids
		}

		const prefix = "/api/user/auth"
		code := readUserAuthCode(t, ctx, call, messages, "REGISTER", target, "")
		body := map[string]string{"target": target, "targetType": email, "code": code, "password": password}
		suffix := codeKey(registerScene, contact{kind: email, value: target})
		assertRegistrationCodeKey(t, ctx, cache, suffix, true)
		before := snapshotRegistrationCache(t, ctx, cache)
		call(http.MethodPost, prefix+"/register", "", body, 500, 50000)
		if sqlState != "23503" || len(accountIDs()) != 0 {
			t.Fatalf("预期 PostgreSQL 外键拒绝提交且无账号行；SQLSTATE=%q", sqlState)
		}
		assertRegistrationCodeKey(t, ctx, cache, suffix, false)
		sessions, presence := snapshotRegistrationCache(t, ctx, cache).addedSince(before)
		if len(sessions) != 0 || len(presence) != 0 {
			t.Fatalf("提交失败后不应新增会话或在线标记：会话=%d，在线标记=%d", len(sessions), len(presence))
		}

		// 原验证码不能重试，且重新发送仍受冷却限制。解除故障不等于恢复已消费验证码。
		if err := conn.Exec(`INSERT INTO pg_temp.registration_allowed_email (email) VALUES (?)`, target).Error; err != nil {
			t.Fatal("解除 PostgreSQL 提交故障失败")
		}
		call(http.MethodPost, prefix+"/register", "", body, 400, 40014)
		call(http.MethodPost, prefix+"/send-code", "", map[string]string{"target": target, "targetType": email, "scene": "REGISTER"}, 400, 40012)
		// 已验证 HTTP 冷却拒绝；只清除此合成目标的冷却键，免去等待整分钟。
		if removed, err := cache.Del(ctx, "auth:code:lock:"+suffix).Result(); err != nil || removed != 1 {
			t.Fatal("推进合成目标的发送冷却失败")
		}
		body["code"] = readUserAuthCode(t, ctx, call, messages, "REGISTER", target, "")
		var pair TokenPair
		data := call(http.MethodPost, prefix+"/register", "", body, 200, 200)
		if err := json.Unmarshal(data, &pair); err != nil || pair.AccessToken == "" || pair.RefreshToken == "" {
			t.Fatal("恢复注册未返回双 Token")
		}
		ids := accountIDs()
		if len(ids) != 1 {
			t.Fatalf("恢复注册预期恰有一个账号，实际 %d 个", len(ids))
		}
		var me struct{ ID, Email string }
		data = call(http.MethodGet, "/api/user/me", pair.AccessToken, nil, 200, 200)
		if err := json.Unmarshal(data, &me); err != nil || me.ID != strconv.FormatInt(ids[0], 10) || me.Email != target {
			t.Fatal("恢复注册的可用会话未指向唯一已提交账号")
		}
		call(http.MethodPost, prefix+"/register", "", body, 400, 40015)
		call(http.MethodPost, prefix+"/logout", pair.AccessToken, nil, 200, 200)

		// 退出注册会话后再用密码登录，验证恢复后的账号不依赖一次性的注册 Token。
		var loggedIn TokenPair
		data = call(http.MethodPost, prefix+"/login", "", map[string]string{"target": target, "targetType": email, "password": password}, 200, 200)
		if err := json.Unmarshal(data, &loggedIn); err != nil || loggedIn.AccessToken == "" || loggedIn.RefreshToken == "" {
			t.Fatal("恢复后的账号无法通过密码重新登录")
		}
		me.ID = ""
		data = call(http.MethodGet, "/api/user/me", loggedIn.AccessToken, nil, 200, 200)
		if err := json.Unmarshal(data, &me); err != nil || me.ID != strconv.FormatInt(ids[0], 10) || len(accountIDs()) != 1 {
			t.Fatal("重新登录没有指向唯一已提交账号")
		}
		call(http.MethodPost, prefix+"/logout", loggedIn.AccessToken, nil, 200, 200)
		return nil
	}); err != nil {
		t.Fatal("无法保留注册故障实验的专用 PostgreSQL 连接")
	}
}

type registrationCacheSnapshot struct {
	sessions map[string]struct{}
	presence map[string]struct{}
}

// snapshotRegistrationCache 分开观测独占 Redis 中普通用户的会话和在线状态，不能从没有 Session 推断没有在线标记。
func snapshotRegistrationCache(t *testing.T, ctx context.Context, cache *redis.Client) registrationCacheSnapshot {
	t.Helper()
	scan := func(pattern string) map[string]struct{} {
		t.Helper()
		keys := make(map[string]struct{})
		var cursor uint64
		for {
			batch, next, err := cache.Scan(ctx, cursor, pattern, 100).Result()
			if err != nil {
				t.Fatal("扫描独占 Redis 中的注册状态失败")
			}
			for _, key := range batch {
				keys[key] = struct{}{}
			}
			cursor = next
			if cursor == 0 {
				return keys
			}
		}
	}
	return registrationCacheSnapshot{scan(sessionKey(User, "*")), scan("auth:presence:" + string(User) + ":*")}
}

func (after registrationCacheSnapshot) addedSince(before registrationCacheSnapshot) (sessions, presence []string) {
	added := func(before, after map[string]struct{}) []string {
		var keys []string
		for key := range after {
			if _, existed := before[key]; !existed {
				keys = append(keys, key)
			}
		}
		return keys
	}
	return added(before.sessions, after.sessions), added(before.presence, after.presence)
}

// assertRegistrationCodeKey 独立检查验证码是否消费；重复注册先检查账号，不能从 40015 推断验证码状态。
func assertRegistrationCodeKey(t *testing.T, ctx context.Context, cache *redis.Client, suffix string, wantPresent bool) {
	t.Helper()
	if n, err := cache.Exists(ctx, "auth:code:"+suffix).Result(); err != nil || (n == 1) != wantPresent {
		t.Fatalf("注册验证码状态不符；预期存在=%t", wantPresent)
	}
}
