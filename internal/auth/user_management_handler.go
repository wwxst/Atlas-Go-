package auth

import (
	"log/slog"
	"net/url"
	"strconv"
	"strings"
	"unicode/utf16"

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
	group.PATCH("/users/:id/status", management.changeStatus)
}

// changeStatus 独立处理启停，资料编辑接口不能改变账号状态或凭据版本。
func (h userManagementHandler) changeStatus(c *gin.Context) {
	id, err := strconv.ParseInt(c.Param("id"), 10, 64)
	var request struct {
		Status *int `json:"status"`
	}
	if err != nil || id < 1 || !decodeAuthJSON(c, &request, true) || !validManagedAccountStatus(request.Status) {
		httpx.WriteError(c, h.logger, badRequest)
		return
	}
	if err := h.service.changeStatus(c.Request.Context(), id, *request.Status); err != nil {
		httpx.WriteError(c, h.logger, err)
		return
	}
	httpx.WriteSuccess(c, nil)
}

func parseManagedUserQuery(values url.Values) (managedUserQuery, bool) {
	query, ok := parseAccountListQuery(values, 50)
	return managedUserQuery{page: query.page, size: query.size, keyword: strings.TrimSpace(query.keyword), status: query.status, ascending: query.order == "asc"}, ok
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
