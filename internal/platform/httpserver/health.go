package httpserver

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/wwxst/Atlas-Go-/internal/platform/logging"
)

// HealthHandler 负责将健康检查结果映射为 HTTP 响应，不直接访问数据库或 Redis。
type HealthHandler struct {
	readinessCheck func(context.Context) error
	logger         *slog.Logger
}

// NewHealthHandler 创建健康检查处理器。
func NewHealthHandler(logger *slog.Logger, readinessCheck func(context.Context) error) *HealthHandler {
	return &HealthHandler{readinessCheck: readinessCheck, logger: logger}
}

// Live 只检查 HTTP 进程是否能够响应，不检查外部依赖。
func (h *HealthHandler) Live(c *gin.Context) {
	c.JSON(http.StatusOK, gin.H{"status": "ok", "requestId": logging.RequestID(c.Request.Context())})
}

// Ready 将基础设施就绪检查结果映射为 HTTP 状态。探测逻辑由基础设施层提供。
func (h *HealthHandler) Ready(c *gin.Context) {
	ctx, cancel := context.WithTimeout(c.Request.Context(), 2*time.Second)
	defer cancel()

	if h.readinessCheck == nil {
		err := errors.New("就绪检查器未初始化")
		logging.FromContext(ctx, h.logger).ErrorContext(ctx, "就绪检查失败", "error", err)
		c.JSON(http.StatusServiceUnavailable, gin.H{"status": "not_ready", "requestId": logging.RequestID(ctx)})
		return
	}

	if err := h.readinessCheck(ctx); err != nil {
		logging.FromContext(ctx, h.logger).ErrorContext(ctx, "就绪检查失败", "error", err)
		c.JSON(http.StatusServiceUnavailable, gin.H{"status": "not_ready", "requestId": logging.RequestID(ctx)})
		return
	}

	c.JSON(http.StatusOK, gin.H{"status": "ready", "requestId": logging.RequestID(ctx)})
}
