package auth

import (
	"log/slog"
	"net/url"
	"strconv"
	"strings"
	"unicode/utf16"
	"unicode/utf8"

	"github.com/gin-gonic/gin"

	"github.com/wwxst/Atlas-Go-/internal/platform/httpx"
)

type userManagementHandler struct {
	service userManagementService
	logger  *slog.Logger
}

// RegisterUserManagement 显式挂载普通用户管理；只接收 app 已设置系统用户鉴权的路由组。
func (h *Handler) RegisterUserManagement(group *gin.RouterGroup) {
	management := userManagementHandler{service: userManagementService{accounts: h.service.accounts, sessions: h.service.sessions}, logger: h.logger}
	group.GET("/users", management.page)
	group.PUT("/users/:id", management.edit)
}

func parseManagedUserQuery(values url.Values) (managedUserQuery, bool) {
	query := managedUserQuery{page: 1, size: 10}
	for _, field := range []struct {
		key string
		dst *int
		max int64
	}{{"page", &query.page, 1<<31 - 1}, {"pageSize", &query.size, 100}} {
		if values.Has(field.key) {
			n, err := strconv.ParseInt(values.Get(field.key), 10, 32)
			if err != nil || n < 1 || n > field.max {
				return managedUserQuery{}, false
			}
			*field.dst = int(n)
		}
	}
	keyword := values.Get("keyword")
	if len(keyword) > 200 || !utf8.ValidString(keyword) || len(utf16.Encode([]rune(keyword))) > 50 || strings.ContainsRune(keyword, 0) {
		return managedUserQuery{}, false
	}
	query.keyword = strings.TrimSpace(keyword)
	// 旧端状态筛选为可空 Integer；空值等同省略，不影响分页参数的必填规则。
	if raw := values.Get("status"); raw != "" {
		n, err := strconv.Atoi(raw)
		if err != nil || n < 0 || n > 1 {
			return managedUserQuery{}, false
		}
		query.status = &n
	}
	if values.Has("createdAtOrder") {
		order := values.Get("createdAtOrder")
		if order != "asc" && order != "desc" {
			return managedUserQuery{}, false
		}
		query.ascending = order == "asc"
	}
	return query, true
}

func (h userManagementHandler) page(c *gin.Context) {
	values, err := url.ParseQuery(c.Request.URL.RawQuery)
	query, ok := parseManagedUserQuery(values)
	if err != nil || !ok {
		httpx.WriteError(c, h.logger, badRequest)
		return
	}
	result, err := h.service.page(c.Request.Context(), query)
	if err != nil {
		httpx.WriteError(c, h.logger, err)
		return
	}
	httpx.WriteSuccess(c, result)
}

// managedUserContact 复用认证联系方式规则；管理端空值表示清空而不是保留原字段。
func managedUserContact(kind, raw string) (*string, error) {
	if strings.TrimSpace(raw) == "" {
		return nil, nil
	}
	value, err := normalizeContact(kind, raw)
	if err != nil {
		return nil, err
	}
	if kind == email && len(utf16.Encode([]rune(value.value))) > 100 {
		return nil, badRequest
	}
	return &value.value, nil
}

func (h userManagementHandler) edit(c *gin.Context) {
	id, err := strconv.ParseInt(c.Param("id"), 10, 64)
	var request struct {
		Nickname string `json:"nickname"`
		Phone    string `json:"phone"`
		Email    string `json:"email"`
	}
	if err != nil || id < 1 || !decodeJSON(c, &request) {
		httpx.WriteError(c, h.logger, badRequest)
		return
	}
	nickname := strings.TrimSpace(request.Nickname)
	if nickname == "" || len(utf16.Encode([]rune(nickname))) > 50 || strings.ContainsRune(nickname, 0) {
		httpx.WriteError(c, h.logger, badRequest)
		return
	}
	phoneValue, err := managedUserContact(phone, request.Phone)
	if err != nil {
		httpx.WriteError(c, h.logger, err)
		return
	}
	emailValue, err := managedUserContact(email, request.Email)
	if err != nil {
		httpx.WriteError(c, h.logger, err)
		return
	}
	if phoneValue == nil && emailValue == nil {
		httpx.WriteError(c, h.logger, badRequest)
		return
	}
	result, err := h.service.edit(c.Request.Context(), id, managedUserEdit{nickname: nickname, phone: phoneValue, email: emailValue})
	if err != nil {
		httpx.WriteError(c, h.logger, err)
		return
	}
	httpx.WriteSuccess(c, result)
}
