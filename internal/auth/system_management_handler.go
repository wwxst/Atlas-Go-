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

type systemManagementHandler struct {
	service systemManagementService
	logger  *slog.Logger
}

// RegisterSystemManagement 只挂载现有系统用户鉴权组；删除和头像留待真实存储生命周期实现。
func (h *Handler) RegisterSystemManagement(group *gin.RouterGroup) {
	management := systemManagementHandler{service: systemManagementService{accounts: h.service.accounts, sessions: h.service.sessions}, logger: h.logger}
	group.GET("/sys-users", management.page)
	group.POST("/sys-users", management.create)
	group.PUT("/sys-users/:id", management.edit)
	group.PATCH("/sys-users/:id/status", management.changeStatus)
	group.PATCH("/sys-users/:id/password", management.resetPassword)
}

func (h systemManagementHandler) page(c *gin.Context) {
	values, err := url.ParseQuery(c.Request.URL.RawQuery)
	query, ok := parseAccountListQuery(values, 30)
	if err != nil || !ok {
		httpx.WriteError(c, h.logger, badRequest)
		return
	}
	result, err := h.service.page(c.Request.Context(), query)
	h.respond(c, result, err)
}

// managedSystemForm 校验旧 Java DTO 的原始 UTF-16 长度，再清除资料首尾空白。
func managedSystemForm(username, nickname string) (systemAccount, bool) {
	if len(utf16.Encode([]rune(username))) > 20 || len(utf16.Encode([]rune(nickname))) > 30 || strings.ContainsRune(username, 0) || strings.ContainsRune(nickname, 0) {
		return systemAccount{}, false
	}
	profile := systemAccount{Username: strings.TrimSpace(username), Nickname: strings.TrimSpace(nickname)}
	return profile, profile.Username != "" && profile.Nickname != ""
}

// validManagedSystemPassword 不修改密码首尾空白；同时执行 Java 表单长度和 bcrypt 字节上限。
func validManagedSystemPassword(password string) bool {
	if len(password) > 72 || strings.TrimSpace(password) == "" {
		return false
	}
	n := len(utf16.Encode([]rune(password)))
	return n >= 8 && n <= 24
}

func validManagedSystemStatus(status *int) bool {
	return status != nil && (*status == 0 || *status == 1)
}

func (h systemManagementHandler) create(c *gin.Context) {
	var request struct {
		Username string `json:"username"`
		Nickname string `json:"nickname"`
		Password string `json:"password"`
		Status   *int   `json:"status"`
	}
	if !decodeJSON(c, &request) || !validManagedSystemPassword(request.Password) || !validManagedSystemStatus(request.Status) {
		httpx.WriteError(c, h.logger, badRequest)
		return
	}
	profile, ok := managedSystemForm(request.Username, request.Nickname)
	if !ok {
		httpx.WriteError(c, h.logger, badRequest)
		return
	}
	profile.Status = *request.Status
	result, err := h.service.create(c.Request.Context(), profile, request.Password)
	h.respond(c, result, err)
}

func (h systemManagementHandler) edit(c *gin.Context) {
	id, err := strconv.ParseInt(c.Param("id"), 10, 64)
	var request struct {
		Username string `json:"username"`
		Nickname string `json:"nickname"`
	}
	if err != nil || id < 1 || !decodeJSON(c, &request) {
		httpx.WriteError(c, h.logger, badRequest)
		return
	}
	profile, ok := managedSystemForm(request.Username, request.Nickname)
	if !ok {
		httpx.WriteError(c, h.logger, badRequest)
		return
	}
	result, err := h.service.saveProfile(c.Request.Context(), id, profile)
	h.respond(c, result, err)
}

func (h systemManagementHandler) changeStatus(c *gin.Context) {
	id, err := strconv.ParseInt(c.Param("id"), 10, 64)
	var request struct {
		Status *int `json:"status"`
	}
	if err != nil || id < 1 || !decodeJSON(c, &request) || !validManagedSystemStatus(request.Status) {
		httpx.WriteError(c, h.logger, badRequest)
		return
	}
	h.respond(c, nil, h.service.changeStatus(c.Request.Context(), id, *request.Status))
}

func (h systemManagementHandler) resetPassword(c *gin.Context) {
	id, err := strconv.ParseInt(c.Param("id"), 10, 64)
	var request struct {
		Password string `json:"password"`
	}
	if err != nil || id < 1 || !decodeJSON(c, &request) || !validManagedSystemPassword(request.Password) {
		httpx.WriteError(c, h.logger, badRequest)
		return
	}
	h.respond(c, nil, h.service.resetPassword(c.Request.Context(), id, request.Password))
}

func (h systemManagementHandler) respond(c *gin.Context, result any, err error) {
	if err != nil {
		httpx.WriteError(c, h.logger, err)
		return
	}
	httpx.WriteSuccess(c, result)
}
