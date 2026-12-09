// Package httpserver 负责创建 Gin 引擎、注册中间件和 HTTP 路由。
package httpserver

import (
	"context"
	"log/slog"

	"github.com/gin-gonic/gin"

	"github.com/wwxst/Atlas-Go-/internal/config"
	"github.com/wwxst/Atlas-Go-/internal/platform/httpserver/middleware"
)

// New 创建 HTTP 路由。当前只注册健康检查，不预设尚未确认的业务 API。
func New(cfg config.ServerConfig, logger *slog.Logger, readinessCheck func(context.Context) error) *gin.Engine {
	switch cfg.Mode {
	case "release":
		gin.SetMode(gin.ReleaseMode)
	case "test":
		gin.SetMode(gin.TestMode)
	default:
		gin.SetMode(gin.DebugMode)
	}

	router := gin.New()
	router.Use(middleware.RequestID(), middleware.Recovery(logger), middleware.AccessLog(logger))

	health := NewHealthHandler(logger, readinessCheck)
	router.GET("/health/live", health.Live)
	router.GET("/health/ready", health.Ready)

	return router
}
