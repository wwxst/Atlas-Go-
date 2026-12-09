// Package httpx 提供统一 HTTP 错误响应。
package httpx

import (
	"errors"
	"log/slog"
	"net/http"

	"github.com/gin-gonic/gin"

	"github.com/wwxst/Atlas-Go-/internal/platform/apperr"
	"github.com/wwxst/Atlas-Go-/internal/platform/logging"
)

// ErrorResponse 是对外统一错误结构，不包含 SQL、堆栈或内部连接信息。
type ErrorResponse struct {
	Code      string `json:"code"`
	Message   string `json:"message"`
	RequestID string `json:"request_id,omitempty"`
}

// WriteError 将应用错误转换为 HTTP 响应；未知错误统一返回 500，不向客户端泄露内部细节。
func WriteError(c *gin.Context, logger *slog.Logger, err error) {
	status := http.StatusInternalServerError
	code := "internal_error"
	message := "服务器内部错误"

	var applicationError *apperr.Error
	if errors.As(err, &applicationError) {
		if applicationError.Status >= 400 && applicationError.Status <= 599 {
			status = applicationError.Status
		}
		if applicationError.Code != "" {
			code = applicationError.Code
		}
		if applicationError.Message != "" && status < 500 {
			message = applicationError.Message
		}
	}

	if status >= 500 {
		logging.FromContext(c.Request.Context(), logger).ErrorContext(c.Request.Context(), "处理 HTTP 请求失败", "error", err)
	}

	c.AbortWithStatusJSON(status, ErrorResponse{
		Code: code, Message: message, RequestID: logging.RequestID(c.Request.Context()),
	})
}
