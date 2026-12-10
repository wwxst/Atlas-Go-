package auth

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/gin-gonic/gin"

	"github.com/wwxst/Atlas-Go-/internal/platform/httpx"
)

// Handler 将认证服务接入 Gin，并为其他模块提供按账号类型鉴权的中间件。
type Handler struct {
	service *Service
	logger  *slog.Logger
}

const identityKey = "atlas.auth.identity"

// Register 挂载现有接口，不由 Handler 直接读取数据表或 Redis。
func Register(router *gin.Engine, service *Service, logger *slog.Logger) *Handler {
	h := &Handler{service: service, logger: logger}
	system := router.Group("/api/sys-user/auth")
	system.POST("/login", h.loginSystem)
	system.POST("/refresh", h.refresh(System))
	system.POST("/logout", h.logout(System))
	system.GET("/me", h.Require(System), h.systemMe)
	system.GET("/login-metrics", h.Require(System), func(c *gin.Context) { ok(c, service.login.metrics()) })
	h.registerUserRoutes(router)
	return h
}

// Require 验证身份和权限范围；中间件通过后才允许继续执行受保护用例。
func (h *Handler) Require(kind AccountType) gin.HandlerFunc {
	return func(c *gin.Context) {
		p, err := h.service.authenticate(c.Request.Context(), bearer(c), kind)
		if err != nil {
			h.fail(c, err)
			return
		}
		c.Set(identityKey, p)
		c.Next()
	}
}

// AccountID 从已执行 Require 的路由获取当前账号主键。
func AccountID(c *gin.Context) int64 { return current(c).id }

func current(c *gin.Context) identity { return c.MustGet(identityKey).(identity) }

func (h *Handler) fail(c *gin.Context, err error) { httpx.WriteError(c, h.logger, err) }
func ok(c *gin.Context, data any)                 { httpx.WriteSuccess(c, data) }

const authBodyReadTimeout = 5 * time.Second

// decodeJSON 限制认证请求体大小及读取时间，并拒绝尾随内容而不回显输入值。
// 只在读到 EOF 后清除期限；失败时服务器丢弃剩余请求体也不能无限等待。
func decodeJSON(c *gin.Context, dst any) bool {
	return decodeAuthJSON(c, dst, false)
}

// decodeAuthJSON 可在受控大小内先校验原始 UTF-8，避免管理端保存经 JSON 解码替换的字符。
func decodeAuthJSON(c *gin.Context, dst any, strictUTF8 bool) bool {
	controller := http.NewResponseController(c.Writer)
	deadlineErr := controller.SetReadDeadline(time.Now().Add(authBodyReadTimeout))
	if deadlineErr != nil && !errors.Is(deadlineErr, http.ErrNotSupported) {
		return false
	}
	var body io.Reader = http.MaxBytesReader(c.Writer, c.Request.Body, 16<<10)
	if strictUTF8 {
		raw, err := io.ReadAll(body)
		if err != nil || !utf8.Valid(raw) {
			return false
		}
		body = bytes.NewReader(raw)
	}
	d := json.NewDecoder(body)
	if err := d.Decode(dst); err != nil {
		return false
	}
	var extra json.RawMessage
	if !errors.Is(d.Decode(&extra), io.EOF) {
		return false
	}
	// httptest 的 ResponseRecorder 不支持连接期限，生产 net/http writer 支持。
	return deadlineErr != nil || controller.SetReadDeadline(time.Time{}) == nil
}

func bearer(c *gin.Context) string {
	scheme, value, ok := strings.Cut(c.GetHeader("Authorization"), " ")
	if !ok || !strings.EqualFold(scheme, "Bearer") {
		return ""
	}
	return strings.TrimSpace(value)
}

func (h *Handler) loginSystem(c *gin.Context) {
	var req struct {
		Username string `json:"username"`
		Password string `json:"password"`
	}
	if !decodeJSON(c, &req) || strings.TrimSpace(req.Username) == "" || strings.TrimSpace(req.Password) == "" || utf8.RuneCountInString(req.Username) > 20 || utf8.RuneCountInString(req.Password) > 24 {
		h.fail(c, badRequest)
		return
	}
	pair, err := h.service.LoginSystem(c.Request.Context(), c.ClientIP(), req.Username, req.Password)
	if err != nil {
		h.fail(c, err)
		return
	}
	ok(c, pair)
}

func (h *Handler) refresh(kind AccountType) gin.HandlerFunc {
	return func(c *gin.Context) {
		var req struct {
			Token string `json:"refreshToken"`
		}
		if !decodeJSON(c, &req) || strings.TrimSpace(req.Token) == "" {
			h.fail(c, badRequest)
			return
		}
		token, err := h.service.Refresh(c.Request.Context(), req.Token, kind)
		if err != nil {
			h.fail(c, err)
			return
		}
		ok(c, struct {
			AccessToken string `json:"accessToken"`
		}{token})
	}
}

func (h *Handler) logout(kind AccountType) gin.HandlerFunc {
	return func(c *gin.Context) {
		if err := h.service.Logout(c.Request.Context(), bearer(c), kind); err != nil {
			h.fail(c, err)
			return
		}
		ok(c, nil)
	}
}

func (h *Handler) systemMe(c *gin.Context) {
	a := current(c).system
	ok(c, struct {
		ID       int64  `json:"id"`
		Username string `json:"username"`
		Nickname string `json:"nickname"`
	}{a.ID, a.Username, a.Nickname})
}
