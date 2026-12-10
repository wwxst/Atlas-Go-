package settings

import (
	"log/slog"
	"net/mail"
	"strings"
	"unicode"

	"github.com/gin-gonic/gin"

	"github.com/wwxst/Atlas-Go-/internal/platform/apperr"
	"github.com/wwxst/Atlas-Go-/internal/platform/httpx"
)

type providerHandler struct {
	service *ProviderService
	logger  *slog.Logger
}

// RegisterProviders 只接收已由应用设置系统用户鉴权的路由组，不提供匿名管理接口。
func RegisterProviders(group *gin.RouterGroup, service *ProviderService, logger *slog.Logger) {
	h := providerHandler{service: service, logger: logger}
	group.GET("/login-settings", h.loginSettings)
	group.PUT("/login-settings", h.updateLoginSettings)
	group.GET("/login-providers/sms/aliyun", h.aliyun)
	group.PUT("/login-providers/sms/aliyun", h.updateAliyun)
	group.GET("/login-providers/sms/tencent", h.tencent)
	group.PUT("/login-providers/sms/tencent", h.updateTencent)
	group.GET("/login-providers/email", h.email)
	group.PUT("/login-providers/email", h.updateEmail)
}

func (h providerHandler) reply(c *gin.Context, result any, err error) {
	if err != nil {
		httpx.WriteError(c, h.logger, err)
		return
	}
	httpx.WriteSuccess(c, result)
}

func (h providerHandler) badInput(c *gin.Context) {
	httpx.WriteError(c, h.logger, apperr.New(400, 40000, "登录服务商配置参数不正确"))
}

func (h providerHandler) loginSettings(c *gin.Context) {
	result, err := h.service.loginSettings(c.Request.Context())
	h.reply(c, result, err)
}

func (h providerHandler) updateLoginSettings(c *gin.Context) {
	var req struct {
		PhoneLoginEnabled *bool  `json:"phoneLoginEnabled"`
		EmailLoginEnabled *bool  `json:"emailLoginEnabled"`
		SMSProvider       string `json:"smsProvider"`
	}
	if !readJSON(c, &req) || req.PhoneLoginEnabled == nil || req.EmailLoginEnabled == nil || !validSMSProvider(req.SMSProvider) {
		h.badInput(c)
		return
	}
	result, err := h.service.updateLoginSettings(c.Request.Context(), LoginSettings{*req.PhoneLoginEnabled, *req.EmailLoginEnabled, req.SMSProvider})
	h.reply(c, result, err)
}

// 请求与响应分离，只有候选密钥使用指针来区分空串保留与缺失/null 非法输入。
type aliyunUpdate struct {
	AccessKeyID     string  `json:"accessKeyId"`
	AccessKeySecret *string `json:"accessKeySecret"`
	SignName        string  `json:"signName"`
	TemplateCode    string  `json:"templateCode"`
}

type tencentUpdate struct {
	SecretID   string  `json:"secretId"`
	SecretKey  *string `json:"secretKey"`
	SDKAppID   string  `json:"sdkAppId"`
	SignName   string  `json:"signName"`
	TemplateID string  `json:"templateId"`
	Region     string  `json:"region"`
}

type emailUpdate struct {
	Host        string  `json:"host"`
	Port        int     `json:"port"`
	Username    string  `json:"username"`
	Password    *string `json:"password"`
	FromAddress string  `json:"fromAddress"`
	FromName    string  `json:"fromName"`
	Security    string  `json:"security"`
}

func (h providerHandler) aliyun(c *gin.Context) {
	result, err := h.service.aliyunSettings(c.Request.Context())
	h.reply(c, result, err)
}

func (h providerHandler) updateAliyun(c *gin.Context) {
	var req aliyunUpdate
	if !readJSON(c, &req) || !req.valid() {
		h.badInput(c)
		return
	}
	result, err := h.service.updateAliyun(c.Request.Context(), req)
	h.reply(c, result, err)
}

func (req aliyunUpdate) valid() bool {
	return requiredText(req.AccessKeyID, 128) && secretText(req.AccessKeySecret) && requiredText(req.SignName, 50) && requiredText(req.TemplateCode, 100)
}

func (h providerHandler) tencent(c *gin.Context) {
	result, err := h.service.tencentSettings(c.Request.Context())
	h.reply(c, result, err)
}

func (h providerHandler) updateTencent(c *gin.Context) {
	var req tencentUpdate
	if !readJSON(c, &req) || !req.valid() {
		h.badInput(c)
		return
	}
	result, err := h.service.updateTencent(c.Request.Context(), req)
	h.reply(c, result, err)
}

func (req tencentUpdate) valid() bool {
	return requiredText(req.SecretID, 128) && secretText(req.SecretKey) && requiredText(req.SDKAppID, 32) && requiredText(req.SignName, 50) && requiredText(req.TemplateID, 100) && validTencentRegion(req.Region)
}

func (h providerHandler) email(c *gin.Context) {
	result, err := h.service.emailSettings(c.Request.Context())
	h.reply(c, result, err)
}

func (h providerHandler) updateEmail(c *gin.Context) {
	var req emailUpdate
	if !readJSON(c, &req) || !req.valid() {
		h.badInput(c)
		return
	}
	result, err := h.service.updateEmail(c.Request.Context(), req)
	h.reply(c, result, err)
}

func (req emailUpdate) valid() bool {
	if !requiredText(req.Host, 255) || req.Port < 1 || req.Port > 65535 || !requiredText(req.Username, 254) || !secretText(req.Password) || !requiredText(req.FromAddress, 254) || !requiredText(req.FromName, 80) || (req.Security != "SSL" && req.Security != "STARTTLS") {
		return false
	}
	for _, ch := range req.Host {
		if !(ch >= 'a' && ch <= 'z' || ch >= 'A' && ch <= 'Z' || ch >= '0' && ch <= '9' || ch == '.' || ch == '-') {
			return false
		}
	}
	for _, value := range []string{req.Username, req.FromName} {
		if strings.ContainsFunc(value, unicode.IsControl) {
			return false
		}
	}
	address, err := mail.ParseAddress(req.FromAddress)
	return err == nil && address.Address == req.FromAddress
}

func requiredText(value string, max int) bool {
	return strings.TrimSpace(value) != "" && javaTextLength(value) <= max
}

func secretText(value *string) bool { return value != nil && javaTextLength(*value) <= 128 }

// javaTextLength 沿用旧 Jakarta @Size 的 UTF-16 单元长度，避免补充字符放宽字段上限。
func javaTextLength(value string) int {
	length := 0
	for _, ch := range value {
		length++
		if ch > 0xffff {
			length++
		}
	}
	return length
}
