package auth

import (
	"context"
	"crypto/rand"
	"encoding/json"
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
)

// checkRegistrationSessionRejected 让真实 Redis 拒绝实验会话客户端认证，不改 ACL，也不干扰验证码消费。
// 账号应已提交；恢复连接后，必须能通过密码或新登录验证码访问原账号。
func checkRegistrationSessionRejected(t *testing.T, ctx context.Context, db *gorm.DB, cache *redis.Client,
	cfg config.AuthConfig, signingKey []byte, provider providerSender, messages <-chan fixtureMail, target, password string,
) {
	t.Helper()
	pool, err := db.DB()
	if err != nil {
		t.Fatal("无法取得注册观测连接池")
	}
	account := newRegistrationObserver(t, ctx, pool, target)
	if count, _ := account(); count != 0 {
		t.Fatal("会话故障实验的合成目标不是新账号")
	}
	rejected := redis.NewClient(&redis.Options{
		Addr: cache.Options().Addr, DB: cache.Options().DB,
		Username: "atlas-assessment-absent-" + rand.Text(), Password: rand.Text(),
		MaxRetries: -1, DialTimeout: 2 * time.Second, DialerRetries: 1,
	})
	t.Cleanup(func() {
		if err := rejected.Close(); err != nil {
			t.Error("关闭实验会话客户端失败")
		}
	})
	var authRejected bool
	logger := slog.New(slog.NewTextHandler(io.Discard, &slog.HandlerOptions{
		ReplaceAttr: func(_ []string, attr slog.Attr) slog.Attr {
			// 核对错误来自 Redis，而不是客户端超时、数据库故障或验证码错误。
			if err, ok := attr.Value.Any().(error); attr.Key == "error" && ok && redis.HasErrorPrefix(err, "WRONGPASS") {
				authRejected = true
			}
			return attr
		},
	}))
	s := NewService(db, cache, cfg, signingKey, logger)
	s.sessions.cache = rejected
	s.sender = provider
	router := gin.New()
	if err := router.SetTrustedProxies(nil); err != nil {
		t.Fatal("设置会话故障实验路由失败")
	}
	Register(router, s, logger)
	call := newUserAuthCaller(t, ctx, router)
	code := readUserAuthCode(t, ctx, call, messages, "REGISTER", target, "")
	body := map[string]string{"target": target, "targetType": email, "code": code}
	if password != "" {
		body["password"] = password
	}
	suffix := codeKey(registerScene, contact{kind: email, value: target})
	assertRegistrationCodeKey(t, ctx, cache, suffix, true)
	before := snapshotRegistrationCache(t, ctx, cache)
	call(http.MethodPost, ordinaryRegistrationPath, "", body, 500, 50000)
	if !authRejected {
		t.Fatal("未观察到会话客户端被 Redis 拒绝认证")
	}
	count, committedID := account()
	if count != 1 || committedID <= 0 {
		t.Fatal("会话拒绝后应已提交唯一账号")
	}
	assertRegistrationCodeKey(t, ctx, cache, suffix, false)
	sessions, presence := snapshotRegistrationCache(t, ctx, cache).addedSince(before)
	if len(sessions) != 0 || len(presence) != 0 {
		t.Fatalf("会话拒绝后不应新增会话或在线标记：会话=%d，在线标记=%d", len(sessions), len(presence))
	}
	t.Logf("会话拒绝：WRONGPASS，账号行=%d，验证码已消费，新增会话=0，新增在线标记=0", count)

	// 恢复仅替换实验会话客户端。不能把重试注册返回已注册当作验证码未消费或登录成功。
	s.sessions.cache = cache
	const prefix = "/api/user/auth"
	login := map[string]string{"target": target, "targetType": email}
	if password != "" {
		login["password"] = password
	}
	call(http.MethodPost, ordinaryRegistrationPath, "", body, 400, 40015)
	call(http.MethodPost, prefix+"/send-code", "", map[string]string{"target": target, "targetType": email, "scene": "REGISTER"}, 400, 40015)
	// 验证码也能登录有密码的账号，需独立确认密码字段状态，只查布尔值，不读取哈希。
	var withoutPassword bool
	if err := pool.QueryRowContext(ctx, `SELECT password IS NULL FROM public.user_account WHERE id = $1`, committedID).Scan(&withoutPassword); err != nil || withoutPassword != (password == "") {
		t.Fatal("已提交账号的密码状态与注册请求不符")
	}
	// 从公开登录接口取得新凭据；无密码账号只能使用独立签发的 LOGIN 验证码。
	if password == "" {
		login["code"] = readUserAuthCode(t, ctx, call, messages, "LOGIN", target, "")
	}
	var pair TokenPair
	data := call(http.MethodPost, prefix+"/login", "", login, 200, 200)
	if err := json.Unmarshal(data, &pair); err != nil || pair.AccessToken == "" || pair.RefreshToken == "" {
		t.Fatal("会话故障恢复后登录未返回双 Token")
	}
	var me struct{ ID, Email string }
	data = call(http.MethodGet, "/api/user/me", pair.AccessToken, nil, 200, 200)
	if err := json.Unmarshal(data, &me); err != nil || me.ID != strconv.FormatInt(committedID, 10) || me.Email != target {
		t.Fatal("恢复登录的凭据未指向唯一账号")
	}
	if count, id := account(); count != 1 || id != committedID {
		t.Fatal("注册重试或恢复登录改变了账号数量或身份")
	}
	call(http.MethodPost, prefix+"/logout", pair.AccessToken, nil, 200, 200)
}
