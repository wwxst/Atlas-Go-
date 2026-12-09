// Package middleware 提供 HTTP 服务使用的中间件。
package middleware

import (
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"strings"
	"sync/atomic"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/wwxst/Atlas-Go-/internal/platform/logging"
)

const requestIDHeader = "X-Request-ID"

var fallbackSequence atomic.Uint64

// RequestID 为每个请求设置 request_id，并将其写入响应头和请求上下文。
// 只接受长度和字符集符合要求的上游 ID，避免把任意请求头内容带入日志。
func RequestID() gin.HandlerFunc {
	return func(c *gin.Context) {
		requestID := strings.TrimSpace(c.GetHeader(requestIDHeader))
		if !validRequestID(requestID) {
			requestID = newRequestID()
		}

		c.Writer.Header().Set(requestIDHeader, requestID)
		c.Request = c.Request.WithContext(logging.WithRequestID(c.Request.Context(), requestID))
		c.Next()
	}
}

func validRequestID(value string) bool {
	if len(value) == 0 || len(value) > 64 {
		return false
	}
	for _, char := range value {
		allowed := (char >= 'a' && char <= 'z') ||
			(char >= 'A' && char <= 'Z') ||
			(char >= '0' && char <= '9') ||
			char == '-' || char == '_' || char == '.'
		if !allowed {
			return false
		}
	}
	return true
}

func newRequestID() string {
	randomBytes := make([]byte, 16)
	if _, err := rand.Read(randomBytes); err == nil {
		return hex.EncodeToString(randomBytes)
	}
	// 极少数随机源不可用时，使用时间和进程内递增序号，保证请求仍可追踪。
	return fmt.Sprintf("fallback-%x-%x", time.Now().UnixNano(), fallbackSequence.Add(1))
}
