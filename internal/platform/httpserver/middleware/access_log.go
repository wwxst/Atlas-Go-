package middleware

import (
	"log/slog"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/wwxst/Atlas-Go-/internal/platform/logging"
)

// AccessLog 记录 HTTP 请求的状态码、耗时和 request_id，不记录请求体、客户端 IP 或敏感参数。
func AccessLog(logger *slog.Logger) gin.HandlerFunc {
	return func(c *gin.Context) {
		startedAt := time.Now()
		c.Next()

		requestLogger := logging.FromContext(c.Request.Context(), logger)
		requestLogger.InfoContext(c.Request.Context(), "HTTP 请求完成",
			"method", c.Request.Method,
			"path", c.Request.URL.Path,
			"status", c.Writer.Status(),
			"duration_ms", time.Since(startedAt).Milliseconds(),
		)
	}
}
