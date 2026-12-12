// Package httpx 提供与现有前端契约一致的 HTTP 错误响应。
package httpx

import (
	"errors"
	"log/slog"
	"net/http"

	"github.com/gin-gonic/gin"

	"github.com/wwxst/Atlas-Go-/internal/platform/apperr"
	"github.com/wwxst/Atlas-Go-/internal/platform/logging"
)

// ErrorResponse 沿用 Atlas Console 的统一响应结构。
type ErrorResponse struct {
	Code int    `json:"code"`
	Msg  string `json:"msg"`
	Data any    `json:"data"`
}

// WriteSuccess 保留统一业务响应的 msg:null，不能以空字符串替代。
func WriteSuccess(c *gin.Context, data any) {
	c.JSON(http.StatusOK, struct {
		Code int     `json:"code"`
		Msg  *string `json:"msg"`
		Data any     `json:"data"`
	}{Code: 200, Data: data})
}

// WriteError 将应用错误映射为现有 API 契约；未知错误不向客户端泄露内部细节。
func WriteError(c *gin.Context, logger *slog.Logger, err error) {
	status := http.StatusInternalServerError
	code := 50000
	message := "服务器内部错误"

	var applicationError *apperr.Error
	if errors.As(err, &applicationError) {
		if applicationError.Status >= 400 && applicationError.Status <= 599 {
			status = applicationError.Status
		}
		if applicationError.Code > 0 {
			code = applicationError.Code
		}
		// 按实际发出的状态判断：非法 Status 已回落为 500，此时同样不能回显消息。
		if applicationError.Message != "" && (status < 500 || applicationError.Public) {
			message = applicationError.Message
		}
	}

	if status >= 500 {
		logging.FromContext(c.Request.Context(), logger).ErrorContext(c.Request.Context(), "处理 HTTP 请求失败", "error", err)
	}

	c.AbortWithStatusJSON(status, ErrorResponse{Code: code, Msg: message, Data: nil})
}
