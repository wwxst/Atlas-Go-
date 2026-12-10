package auth

import (
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/gin-gonic/gin"
)

func (h *Handler) registerUserRoutes(router *gin.Engine) {
	a := router.Group("/api/user/auth")
	a.POST("/login", h.loginUser)
	a.POST("/register", h.createUser)
	a.POST("/send-code", h.sendUserCode)
	a.POST("/reset-password", h.resetUserPassword(false))
	a.POST("/refresh", h.refresh(User))
	a.POST("/logout", h.logout(User))
	me := router.Group("/api/user/me", h.Require(User))
	me.GET("", h.userMe)
	me.PUT("", h.updateUserMe)
	me.PUT("/password", h.resetUserPassword(true))
	me.PUT("/phone", h.rebind(phone))
	me.PUT("/email", h.rebind(email))
}

type targetInput struct {
	Target     string `json:"target"`
	TargetType string `json:"targetType"`
}

func (r targetInput) contact() (contact, error) { return normalizeContact(r.TargetType, r.Target) }

func (h *Handler) loginUser(c *gin.Context) {
	var req struct {
		targetInput
		Password string  `json:"password"`
		Code     *string `json:"code"`
	}
	if !decodeJSON(c, &req) || (req.Password != "") == (req.Code != nil) || len(req.Password) > 72 || (req.Code != nil && !codeFormat.MatchString(*req.Code)) {
		h.fail(c, badRequest)
		return
	}
	ct, err := req.contact()
	if err != nil {
		h.fail(c, err)
		return
	}
	code := ""
	if req.Code != nil {
		code = *req.Code
	}
	pair, err := h.service.loginUser(c.Request.Context(), c.ClientIP(), ct, req.Password, code)
	if err != nil {
		h.fail(c, err)
		return
	}
	ok(c, pair)
}

func validNewPassword(p string) bool { return utf8.RuneCountInString(p) >= 8 && len(p) <= 72 }

func (h *Handler) createUser(c *gin.Context) {
	var req struct {
		targetInput
		Password string `json:"password"`
		Code     string `json:"code"`
	}
	if !decodeJSON(c, &req) || !codeFormat.MatchString(req.Code) || (req.Password != "" && !validNewPassword(req.Password)) {
		h.fail(c, badRequest)
		return
	}
	ct, err := req.contact()
	if err != nil {
		h.fail(c, err)
		return
	}
	pair, err := h.service.registerUser(c.Request.Context(), ct, req.Code, req.Password)
	if err != nil {
		h.fail(c, err)
		return
	}
	ok(c, pair)
}

// sendUserCode 只有换绑场景要求登录，不能靠请求字段声明当前用户。
func (h *Handler) sendUserCode(c *gin.Context) {
	var req struct {
		targetInput
		Scene string `json:"scene"`
	}
	if !decodeJSON(c, &req) || req.Scene != strings.ToUpper(req.Scene) {
		h.fail(c, badRequest)
		return
	}
	ct, err := req.contact()
	if err != nil {
		h.fail(c, err)
		return
	}
	scene := codeScene(strings.ToLower(req.Scene))
	ctx := c.Request.Context()
	var p identity
	switch scene {
	case registerScene, loginScene, resetScene:
	case rebindOldScene, rebindNewScene:
		p, err = h.service.authenticate(ctx, bearer(c), User)
		if err != nil {
			h.fail(c, err)
			return
		}
	default:
		h.fail(c, badRequest)
		return
	}
	if err := h.service.sendCode(ctx, scene, ct, p); err != nil {
		h.fail(c, err)
		return
	}
	ok(c, nil)
}

func (h *Handler) resetUserPassword(authenticated bool) gin.HandlerFunc {
	return func(c *gin.Context) {
		var req struct {
			targetInput
			Code     string `json:"code"`
			Password string `json:"newPassword"`
		}
		if !decodeJSON(c, &req) || !codeFormat.MatchString(req.Code) || !validNewPassword(req.Password) {
			h.fail(c, badRequest)
			return
		}
		ct, err := req.contact()
		if err != nil {
			h.fail(c, err)
			return
		}
		var p *identity
		if authenticated {
			principal := current(c)
			p = &principal
		}
		if err := h.service.resetUserPassword(c.Request.Context(), p, ct, req.Code, req.Password); err != nil {
			h.fail(c, err)
			return
		}
		ok(c, nil)
	}
}

func (h *Handler) userMe(c *gin.Context) {
	a := current(c).user
	// Java LocalDateTime 不含时区后缀，而时间值本身沿用数据库 UTC 约定。
	ok(c, struct {
		ID        string  `json:"id"`
		UserNo    string  `json:"userNo"`
		Phone     *string `json:"phone"`
		Email     *string `json:"email"`
		Nickname  *string `json:"nickname"`
		Avatar    *string `json:"avatar"`
		Status    int     `json:"status"`
		CreatedAt string  `json:"createdAt"`
	}{strconv.FormatInt(a.ID, 10), a.UserNo, a.Phone, a.Email, a.Nickname, a.Avatar, a.Status, a.CreatedAt.Format("2006-01-02T15:04:05.999999999")})
}

func (h *Handler) updateUserMe(c *gin.Context) {
	var req struct {
		Nickname string  `json:"nickname"`
		Avatar   *string `json:"avatar"`
	}
	if !decodeJSON(c, &req) || strings.TrimSpace(req.Nickname) == "" || utf8.RuneCountInString(req.Nickname) > 50 || (req.Avatar != nil && utf8.RuneCountInString(*req.Avatar) > 255) {
		h.fail(c, badRequest)
		return
	}
	if err := h.service.updateProfile(c.Request.Context(), current(c), req.Nickname, req.Avatar); err != nil {
		h.fail(c, err)
		return
	}
	ok(c, nil)
}

func (h *Handler) rebind(kind string) gin.HandlerFunc {
	return func(c *gin.Context) {
		var req struct {
			OldTarget string `json:"oldTarget"`
			OldType   string `json:"oldTargetType"`
			OldCode   string `json:"oldCode"`
			NewPhone  string `json:"newPhone"`
			NewEmail  string `json:"newEmail"`
			NewCode   string `json:"newCode"`
		}
		if !decodeJSON(c, &req) || !codeFormat.MatchString(req.OldCode) || !codeFormat.MatchString(req.NewCode) {
			h.fail(c, badRequest)
			return
		}
		old, err := normalizeContact(req.OldType, req.OldTarget)
		if err != nil {
			h.fail(c, err)
			return
		}
		target := req.NewEmail
		if kind == phone {
			target = req.NewPhone
		}
		next, err := normalizeContact(kind, target)
		if err != nil {
			h.fail(c, err)
			return
		}
		if err := h.service.rebindUser(c.Request.Context(), current(c), old, next, req.OldCode, req.NewCode); err != nil {
			h.fail(c, err)
			return
		}
		ok(c, nil)
	}
}
