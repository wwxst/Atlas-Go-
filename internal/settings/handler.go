package settings

import (
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"strings"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/wwxst/Atlas-Go-/internal/platform/apperr"
	"github.com/wwxst/Atlas-Go-/internal/platform/httpx"
)

type handler struct {
	service *Service
	logger  *slog.Logger
}

// Register 只挂载至应用传入的、已要求系统用户身份的路由组。
func Register(group *gin.RouterGroup, service *Service, logger *slog.Logger) {
	h := handler{service: service, logger: logger}
	group.GET("/auth-channels", h.channels)
	group.PUT("/auth-channels/:channel", h.updateChannel)
}

func (h handler) channels(c *gin.Context) {
	result, err := h.service.Channels(c.Request.Context())
	if err != nil {
		httpx.WriteError(c, h.logger, err)
		return
	}
	httpx.WriteSuccess(c, result)
}

// updateChannel 在可信边界区分显式 false 和缺失/null，保留旧 Java 的大小写不敏感渠道参数。
func (h handler) updateChannel(c *gin.Context) {
	channel := strings.ToLower(c.Param("channel"))
	if channel != "phone" && channel != "email" {
		httpx.WriteError(c, h.logger, apperr.New(400, 40000, "渠道类型不正确"))
		return
	}
	var req struct {
		Enabled     *bool `json:"enabled"`
		CodeEnabled *bool `json:"codeEnabled"`
	}
	if !readJSON(c, &req) || req.Enabled == nil || req.CodeEnabled == nil {
		httpx.WriteError(c, h.logger, apperr.New(400, 40000, "请选择是否启用该渠道及验证码"))
		return
	}
	if err := h.service.updateChannel(c.Request.Context(), channel, *req.Enabled, *req.CodeEnabled); err != nil {
		httpx.WriteError(c, h.logger, err)
		return
	}
	httpx.WriteSuccess(c, nil)
}

// readJSON 限制配置请求体为 16 KiB/5 秒并拒绝尾随值；失败不清除连接读取期限。
func readJSON(c *gin.Context, dst any) bool {
	controller := http.NewResponseController(c.Writer)
	err := controller.SetReadDeadline(time.Now().Add(5 * time.Second))
	if err != nil && !errors.Is(err, http.ErrNotSupported) {
		return false
	}
	d := json.NewDecoder(http.MaxBytesReader(c.Writer, c.Request.Body, 16<<10))
	if d.Decode(dst) != nil {
		return false
	}
	var extra json.RawMessage
	if !errors.Is(d.Decode(&extra), io.EOF) {
		return false
	}
	return err != nil || controller.SetReadDeadline(time.Time{}) == nil
}
