package logging

import (
	"context"
	"log/slog"
)

type contextKey string

const requestIDKey contextKey = "atlas_request_id"

// WithRequestID 将请求 ID 放入上下文，供业务日志关联同一次 HTTP 请求。
func WithRequestID(ctx context.Context, requestID string) context.Context {
	return context.WithValue(ctx, requestIDKey, requestID)
}

// RequestID 从上下文中读取请求 ID；没有请求 ID 时返回空字符串。
func RequestID(ctx context.Context) string {
	requestID, _ := ctx.Value(requestIDKey).(string)
	return requestID
}

// FromContext 返回带有 request_id 字段的 Logger。
// 后台任务没有 HTTP 请求上下文时，直接返回传入的基础 Logger。
func FromContext(ctx context.Context, base *slog.Logger) *slog.Logger {
	if base == nil {
		base = slog.Default()
	}
	if requestID := RequestID(ctx); requestID != "" {
		return base.With("request_id", requestID)
	}
	return base
}
