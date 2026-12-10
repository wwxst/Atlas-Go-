package settings

import (
	"log/slog"
	"net/url"
	"regexp"
	"strconv"
	"strings"

	"github.com/gin-gonic/gin"

	"github.com/wwxst/Atlas-Go-/internal/platform/apperr"
	"github.com/wwxst/Atlas-Go-/internal/platform/httpx"
)

type templateHandler struct {
	service *TemplateService
	logger  *slog.Logger
}

// RegisterTemplates 只挂载到应用已要求系统用户身份的路由组，不实现通知投递接口。
func RegisterTemplates(group *gin.RouterGroup, service *TemplateService, logger *slog.Logger) {
	h := templateHandler{service: service, logger: logger}
	group.GET("/sms-templates", h.page)
	group.POST("/sms-templates", h.create)
	group.PUT("/sms-templates/:id", h.update)
	group.DELETE("/sms-templates/:id", h.delete)
}

type templateQuery struct {
	Page, PageSize                        int
	Keyword, Provider, Kind, ReviewStatus string
}

type templateInput struct {
	Provider     string   `json:"provider"`
	Name         string   `json:"name"`
	TemplateCode string   `json:"templateCode"`
	Kind         string   `json:"kind"`
	Content      string   `json:"content"`
	Variables    []string `json:"variables"`
	ReviewStatus string   `json:"reviewStatus"`
	Enabled      *bool    `json:"enabled"`
}

// 变量语法与旧端 DTO 一致，空列表合法，但每个变量必须是有界 ASCII 标识符。
var templateVariablePattern = regexp.MustCompile(`\A[A-Za-z_][A-Za-z0-9_]{0,49}\z`)

func (input templateInput) valid() bool {
	if !validSMSProvider(input.Provider) || !requiredText(input.Name, 80) || !requiredText(input.TemplateCode, 100) || !validTemplateKind(input.Kind) || !requiredText(input.Content, 1000) || input.Variables == nil || len(input.Variables) > 20 || !validTemplateReview(input.ReviewStatus) || input.Enabled == nil {
		return false
	}
	seen := make(map[string]bool, len(input.Variables))
	for _, variable := range input.Variables {
		if !templateVariablePattern.MatchString(variable) || seen[variable] {
			return false
		}
		seen[variable] = true
	}
	return true
}

func validTemplateKind(value string) bool {
	return value == "verification" || value == "notification" || value == "marketing"
}

func validTemplateReview(value string) bool {
	return value == "pending" || value == "approved" || value == "rejected"
}

func queryInteger(values url.Values, key string, fallback, max int) (int, bool) {
	if !values.Has(key) {
		return fallback, true
	}
	value, err := strconv.Atoi(values.Get(key))
	return value, err == nil && value >= 1 && value <= max
}

func parseTemplateQuery(values url.Values) (templateQuery, bool) {
	page, pageOK := queryInteger(values, "page", 1, 1000000)
	size, sizeOK := queryInteger(values, "pageSize", 20, 100)
	keyword := values.Get("keyword")
	query := templateQuery{page, size, strings.TrimSpace(keyword), values.Get("provider"), values.Get("kind"), values.Get("reviewStatus")}
	if !pageOK || !sizeOK || javaTextLength(keyword) > 100 {
		return templateQuery{}, false
	}
	// 缺省筛选合法，显式空值不能绕过旧 DTO 的枚举约束。
	if values.Has("provider") && !validSMSProvider(query.Provider) || values.Has("kind") && !validTemplateKind(query.Kind) || values.Has("reviewStatus") && !validTemplateReview(query.ReviewStatus) {
		return templateQuery{}, false
	}
	return query, true
}

func (h templateHandler) invalid(c *gin.Context) {
	httpx.WriteError(c, h.logger, apperr.New(400, 40000, "短信模板参数不正确"))
}

func (h templateHandler) reply(c *gin.Context, result any, err error) {
	if err != nil {
		httpx.WriteError(c, h.logger, err)
		return
	}
	httpx.WriteSuccess(c, result)
}

func (h templateHandler) page(c *gin.Context) {
	query, ok := parseTemplateQuery(c.Request.URL.Query())
	if !ok {
		h.invalid(c)
		return
	}
	result, err := h.service.page(c.Request.Context(), query)
	h.reply(c, result, err)
}

func (h templateHandler) create(c *gin.Context) {
	var input templateInput
	if !readJSON(c, &input) || !input.valid() {
		h.invalid(c)
		return
	}
	result, err := h.service.save(c.Request.Context(), 0, input, true)
	h.reply(c, result, err)
}

func (h templateHandler) update(c *gin.Context) {
	id, err := strconv.ParseInt(c.Param("id"), 10, 64)
	var input templateInput
	if err != nil || id < 1 || !readJSON(c, &input) || !input.valid() {
		h.invalid(c)
		return
	}
	result, err := h.service.save(c.Request.Context(), id, input, false)
	h.reply(c, result, err)
}

func (h templateHandler) delete(c *gin.Context) {
	id, err := strconv.ParseInt(c.Param("id"), 10, 64)
	if err != nil || id < 1 {
		h.invalid(c)
		return
	}
	h.reply(c, nil, h.service.delete(c.Request.Context(), id))
}
