package auth

import (
	"log/slog"
	"net/http"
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

// RegisterSystemManagement 挂载系统用户管理。头像上传和删除通过已注入的文件存储实现真实生命周期。
func (h *Handler) RegisterSystemManagement(group *gin.RouterGroup, avatars avatarStore) {
	management := systemManagementHandler{service: systemManagementService{accounts: h.service.accounts, sessions: h.service.sessions, avatars: avatars, logger: h.logger}, logger: h.logger}
	group.GET("/sys-users", management.page)
	group.POST("/sys-users", management.create)
	group.PUT("/sys-users/:id", management.edit)
	group.PATCH("/sys-users/:id/status", management.changeStatus)
	group.PATCH("/sys-users/:id/password", management.resetPassword)
	group.POST("/sys-users/:id/avatar", management.uploadAvatar)
	group.DELETE("/sys-users/:id", management.delete)
}

func (h systemManagementHandler) page(c *gin.Context) {
	values, err := url.ParseQuery(c.Request.URL.RawQuery)
	query, ok := parseAccountListQuery(values, 30)
	if err != nil || !ok {
		httpx.WriteError(c, h.logger, badRequest)
		return
	}
	query.keyword = trimSystemUserText(query.keyword)
	result, err := h.service.page(c.Request.Context(), query)
	h.respond(c, result, err)
}

// trimSystemUserText 只去掉 Java String.trim() 定义的 U+0000–U+0020，保留历史用户名的非 ASCII 空格。
func trimSystemUserText(value string) string {
	return strings.TrimFunc(value, func(r rune) bool { return r <= ' ' })
}

// managedSystemForm 校验旧 Java DTO 的原始 UTF-16 长度，再按旧端规则清除资料首尾空白。
func managedSystemForm(username, nickname string) (systemAccount, bool) {
	if len(utf16.Encode([]rune(username))) > 20 || len(utf16.Encode([]rune(nickname))) > 30 || strings.ContainsRune(username, 0) || strings.ContainsRune(nickname, 0) {
		return systemAccount{}, false
	}
	profile := systemAccount{Username: trimSystemUserText(username), Nickname: trimSystemUserText(nickname)}
	return profile, strings.TrimSpace(profile.Username) != "" && strings.TrimSpace(profile.Nickname) != ""
}

// validManagedSystemPassword 不修改密码首尾空白；同时执行 Java 表单长度和 bcrypt 字节上限。
func validManagedSystemPassword(password string) bool {
	if len(password) > 72 || strings.TrimSpace(password) == "" {
		return false
	}
	n := len(utf16.Encode([]rune(password)))
	return n >= 8 && n <= 24
}

func validManagedAccountStatus(status *int) bool {
	return status != nil && (*status == 0 || *status == 1)
}

func (h systemManagementHandler) create(c *gin.Context) {
	var request struct {
		Username string `json:"username"`
		Nickname string `json:"nickname"`
		Password string `json:"password"`
		Status   *int   `json:"status"`
	}
	if !decodeAuthJSON(c, &request, true) || !validManagedSystemPassword(request.Password) || !validManagedAccountStatus(request.Status) {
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
	if err != nil || id < 1 || !decodeAuthJSON(c, &request, true) {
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
	if err != nil || id < 1 || !decodeAuthJSON(c, &request, true) || !validManagedAccountStatus(request.Status) {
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
	if err != nil || id < 1 || !decodeAuthJSON(c, &request, true) || !validManagedSystemPassword(request.Password) {
		httpx.WriteError(c, h.logger, badRequest)
		return
	}
	h.respond(c, nil, h.service.resetPassword(c.Request.Context(), id, request.Password))
}

func (h systemManagementHandler) uploadAvatar(c *gin.Context) {
	id, err := strconv.ParseInt(c.Param("id"), 10, 64)
	if err != nil || id < 1 {
		httpx.WriteError(c, h.logger, badRequest)
		return
	}
	// 2MB 图片加上 multipart 边界仍远小于 3MB；限制总请求体，避免无界落盘。
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, 3<<20)
	file, err := c.FormFile("file")
	if err != nil {
		httpx.WriteError(c, h.logger, badRequest)
		return
	}
	result, err := h.service.uploadAvatar(c.Request.Context(), id, file)
	h.respond(c, result, err)
}

func (h systemManagementHandler) delete(c *gin.Context) {
	id, err := strconv.ParseInt(c.Param("id"), 10, 64)
	if err != nil || id < 1 {
		httpx.WriteError(c, h.logger, badRequest)
		return
	}
	h.respond(c, nil, h.service.delete(c.Request.Context(), id))
}

func (h systemManagementHandler) respond(c *gin.Context, result any, err error) {
	if err != nil {
		httpx.WriteError(c, h.logger, err)
		return
	}
	httpx.WriteSuccess(c, result)
}
