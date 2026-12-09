package middleware

import (
	"fmt"
	"log/slog"
	"net/http"
	"runtime/debug"

	"github.com/gin-gonic/gin"

	"github.com/wwxst/Atlas-Go-/internal/platform/httpx"
	"github.com/wwxst/Atlas-Go-/internal/platform/logging"
)

// Recovery 捕获 HTTP 处理过程中的 panic，记录堆栈并返回统一的内部错误。
// 日志只记录 panic 类型，不记录 panic 值，避免意外输出敏感数据。
func Recovery(logger *slog.Logger) gin.HandlerFunc {
	return func(c *gin.Context) {
		defer func() {
			if recovered := recover(); recovered != nil {
				requestLogger := logging.FromContext(c.Request.Context(), logger)
				requestLogger.ErrorContext(c.Request.Context(), "HTTP 请求发生 panic",
					"panic_type", fmt.Sprintf("%T", recovered),
					"stack", string(debug.Stack()),
				)

				c.AbortWithStatusJSON(http.StatusInternalServerError, httpx.ErrorResponse{
					Code:      "internal_error",
					Message:   "服务器内部错误",
					RequestID: logging.RequestID(c.Request.Context()),
				})
			}
		}()
		c.Next()
	}
}
