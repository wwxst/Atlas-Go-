// Package logging 统一创建结构化日志记录器。
package logging

import (
	"fmt"
	"log/slog"
	"os"
	"strings"

	"github.com/wwxst/Atlas-Go-/internal/config"
)

// New 根据配置创建 JSON 或文本格式的 slog Logger。
func New(cfg config.LoggingConfig) (*slog.Logger, error) {
	var level slog.Level
	switch strings.ToLower(cfg.Level) {
	case "debug":
		level = slog.LevelDebug
	case "info":
		level = slog.LevelInfo
	case "warn":
		level = slog.LevelWarn
	case "error":
		level = slog.LevelError
	default:
		return nil, fmt.Errorf("不支持的日志级别：%s", cfg.Level)
	}

	options := &slog.HandlerOptions{Level: level, AddSource: cfg.AddSource}
	var handler slog.Handler
	switch strings.ToLower(cfg.Format) {
	case "json":
		handler = slog.NewJSONHandler(os.Stdout, options)
	case "text":
		handler = slog.NewTextHandler(os.Stdout, options)
	default:
		return nil, fmt.Errorf("不支持的日志格式：%s", cfg.Format)
	}

	return slog.New(handler), nil
}
