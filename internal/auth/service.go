package auth

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"strings"
	"sync/atomic"
	"time"

	"github.com/redis/go-redis/v9"
	"golang.org/x/crypto/bcrypt"
	"gorm.io/gorm"

	"github.com/wwxst/Atlas-Go-/internal/config"
	"github.com/wwxst/Atlas-Go-/internal/platform/apperr"
)

var (
	badRequest         = apperr.New(http.StatusBadRequest, 40000, "请求参数不正确")
	invalidCredentials = apperr.New(http.StatusUnauthorized, 40101, "账号或密码错误")
	invalidLogin       = apperr.New(http.StatusUnauthorized, 40102, "登录状态无效或已过期")
	invalidRefresh     = apperr.New(http.StatusUnauthorized, 40104, "刷新令牌无效或已过期")
	accessDenied       = apperr.New(http.StatusForbidden, 40301, "没有权限访问该接口")
	systemDisabled     = apperr.New(http.StatusForbidden, 40302, "当前账号已被禁用")
	rateLimited        = apperr.New(http.StatusTooManyRequests, 42901, "登录请求过于频繁，请稍后再试")
)

// dependencyError 对日志隐藏可能含联系方式、验证码或密文的驱动错误，同时保留错误链。
type dependencyError struct {
	operation string
	cause     error
}

func (e *dependencyError) Error() string { return e.operation }
func (e *dependencyError) Unwrap() error { return e.cause }
func dep(operation string, err error) error {
	if err == nil {
		return nil
	}
	return &dependencyError{operation: operation, cause: err}
}

// Service 负责账号认证、会话与登录保护；通过构造函数绑定当前应用的 PostgreSQL 和 Redis。
type Service struct {
	accounts repository
	sessions sessionStore
	tokens   tokens
	login    loginProtection
	codes    codeStore
	sender   codeSender
	ids      snowflake
	logger   *slog.Logger
}

// NewService 使用启动时已校验的密钥与超时配置；运行中 Redis 故障不能绕过会话校验。
func NewService(db *gorm.DB, cache *redis.Client, cfg config.AuthConfig, key []byte, logger *slog.Logger) *Service {
	return &Service{
		accounts: repository{db: db}, sessions: sessionStore{cache: cache},
		tokens: tokens{key: key, issuer: cfg.Issuer, accessTTL: cfg.AccessTTL, refreshTTL: cfg.RefreshTTL},
		login:  loginProtection{slots: make(chan struct{}, cfg.MaxConcurrent), cache: cache, cfg: cfg},
		codes:  codeStore{cache: cache},
		sender: newProviderSender(repository{db: db}, cfg.CredentialKey),
		ids:    snowflake{node: cfg.DatacenterID<<17 | cfg.WorkerID<<12},
		logger: logger,
	}
}

type loginProtection struct {
	slots                                         chan struct{}
	cache                                         *redis.Client
	cfg                                           config.AuthConfig
	current, rejected, rateRejected, count, nanos atomic.Int64
}

// loginMetrics 的字段名沿用现有管理端接口，不包含任何账号或来源标识。
type loginMetrics struct {
	CurrentConcurrent      int64 `json:"currentConcurrent"`
	RejectedCount          int64 `json:"rejectedCount"`
	RedisRateLimitedCount  int64 `json:"redisRateLimitedCount"`
	VerificationCount      int64 `json:"verificationCount"`
	TotalVerificationNanos int64 `json:"totalVerificationNanos"`
}

func (p *loginProtection) metrics() loginMetrics {
	return loginMetrics{CurrentConcurrent: p.current.Load(), RejectedCount: p.rejected.Load(), RedisRateLimitedCount: p.rateRejected.Load(), VerificationCount: p.count.Load(), TotalVerificationNanos: p.nanos.Load()}
}

func (p *loginProtection) limit(ctx context.Context, ip, account string) error {
	keys := []string{"auth:login:rate:ip:" + digest(ip), "auth:login:rate:account:" + digest(account)}
	allowed, err := loginWindow.Run(ctx, p.cache, keys, int64(p.cfg.RateWindow/time.Second), p.cfg.MaxByIP, p.cfg.MaxByAccount).Int()
	if err != nil {
		return dep("Redis 登录限流失败", err)
	}
	if allowed != 1 {
		p.rateRejected.Add(1)
		return rateLimited
	}
	return nil
}

// matches 不排队等待 bcrypt 许可；资源耗尽时直接返回既定 429，而不是拥塞 HTTP 工作协程。
func (p *loginProtection) matches(password, hash string) error {
	select {
	case p.slots <- struct{}{}:
	default:
		p.rejected.Add(1)
		return rateLimited
	}
	start := time.Now()
	p.current.Add(1)
	defer func() { p.count.Add(1); p.nanos.Add(time.Since(start).Nanoseconds()); p.current.Add(-1); <-p.slots }()
	// 不允许超过 bcrypt 有效输入的密码因尾字节被截断而匹配。
	if len(password) > 72 {
		return invalidCredentials
	}
	if err := bcrypt.CompareHashAndPassword([]byte(hash), []byte(password)); err != nil {
		return invalidCredentials
	}
	return nil
}

// TokenPair 登录或注册成功后返回的两个 Token；Refresh 响应不使用此结构。
type TokenPair struct {
	AccessToken  string `json:"accessToken"`
	RefreshToken string `json:"refreshToken"`
}

// LoginSystem 验证系统账号密码，再向持有人返回账号状态，最后写入会话并签发 Token。
func (s *Service) LoginSystem(ctx context.Context, ip, username, password string) (TokenPair, error) {
	if err := s.login.limit(ctx, ip, "SYS:"+strings.ToLower(strings.TrimSpace(username))); err != nil {
		return TokenPair{}, err
	}
	row, err := s.accounts.findSystem(ctx, username)
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return TokenPair{}, invalidCredentials
	}
	if err != nil {
		return TokenPair{}, dep("查询系统账号失败", err)
	}
	if err := s.login.matches(password, row.Password); err != nil {
		return TokenPair{}, err
	}
	if row.Status != 1 {
		return TokenPair{}, systemDisabled
	}
	return s.createSession(ctx, System, row.ID, row.AuthVersion)
}

func (s *Service) createSession(ctx context.Context, kind AccountType, id, version int64) (TokenPair, error) {
	sid := sessionID()
	now := time.Now()
	access, err := s.tokens.sign(kind, id, sid, accessToken, version, now)
	if err != nil {
		return TokenPair{}, err
	}
	refresh, err := s.tokens.sign(kind, id, sid, refreshToken, version, now)
	if err != nil {
		return TokenPair{}, err
	}
	v := versions(kind, version)
	data := sessionData{AccountID: id, PasswordVersion: v.PasswordVersion, AuthVersion: v.AuthVersion}
	if err := s.sessions.put(ctx, kind, sid, data, s.tokens.refreshTTL); err != nil {
		return TokenPair{}, dep("Redis 写入会话失败", err)
	}
	s.recordActivity(ctx, kind, id)
	return TokenPair{AccessToken: access, RefreshToken: refresh}, nil
}

// identity 是已通过签名、会话与数据库校验的身份，附带 /me 所需资料，避免二次查库。
type identity struct {
	kind        AccountType
	id, version int64
	system      systemAccount
	user        userAccount
}

// checkedIdentity 确认 JWT、Redis 和 PostgreSQL 的主键、版本、有效状态一致。
// 缺失或过期凭据返回调用方指定的 401，依赖访问失败则保留为服务器错误。
func (s *Service) checkedIdentity(ctx context.Context, c claims, id int64, invalid error) (identity, error) {
	kind := c.AccountType
	version := *c.version(kind)
	sess, err := s.sessions.get(ctx, kind, c.SessionID)
	if err != nil {
		return identity{}, dep("Redis 读取会话失败", err)
	}
	sv := sess.version(kind)
	if sess.AccountID != id || sv == nil || *sv != version {
		return identity{}, invalid
	}
	principal := identity{kind: kind, id: id, version: version}
	if kind == System {
		principal.system, err = s.accounts.currentSystem(ctx, id)
		if err == nil && (principal.system.Status != 1 || principal.system.AuthVersion != version) {
			return identity{}, invalid
		}
	} else {
		principal.user, err = s.accounts.currentUser(ctx, id)
		if err == nil && (principal.user.Status != 1 || principal.user.PasswordVersion != version) {
			return identity{}, invalid
		}
	}
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return identity{}, invalid
	}
	if err != nil {
		return identity{}, dep("校验当前账号状态失败", err)
	}
	return principal, nil
}

func (s *Service) authenticate(ctx context.Context, raw string, expected AccountType) (identity, error) {
	c, id, err := s.tokens.verify(raw, accessToken, time.Now())
	if err != nil {
		return identity{}, invalidLogin
	}
	principal, err := s.checkedIdentity(ctx, c, id, invalidLogin)
	if err != nil {
		return identity{}, err
	}
	if c.AccountType != expected {
		return identity{}, accessDenied
	}
	s.recordActivity(ctx, expected, id)
	return principal, nil
}

func (s *Service) recordActivity(ctx context.Context, kind AccountType, id int64) {
	// 在线状态不是授权条件；只在独立会话检查完成后记录，失败不影响已完成鉴权的请求。
	if err := s.sessions.touch(ctx, kind, id); err != nil {
		s.logger.WarnContext(ctx, "记录账号在线状态失败")
	}
}

// Refresh 只签发 Access Token，不续期会话且不旋转 Refresh Token。
func (s *Service) Refresh(ctx context.Context, raw string, expected AccountType) (string, error) {
	c, id, err := s.tokens.verify(raw, refreshToken, time.Now())
	if err != nil || c.AccountType != expected {
		return "", invalidRefresh
	}
	principal, err := s.checkedIdentity(ctx, c, id, invalidRefresh)
	if err != nil {
		return "", err
	}
	s.recordActivity(ctx, expected, id)
	return s.tokens.sign(expected, id, c.SessionID, accessToken, principal.version, time.Now())
}

// Logout 校验 Access Token 后删除所属会话。不要求会话仍存在，保证同一有效 Token 可重试。
func (s *Service) Logout(ctx context.Context, raw string, expected AccountType) error {
	c, _, err := s.tokens.verify(raw, accessToken, time.Now())
	if err != nil || c.AccountType != expected {
		return invalidLogin
	}
	return dep("Redis 删除会话失败", s.sessions.delete(ctx, expected, c.SessionID))
}
