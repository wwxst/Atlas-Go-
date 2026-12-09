// Package httpserver 负责创建 Gin 引擎、注册中间件和 HTTP 路由。
package httpserver

import (
	"log/slog"

	"github.com/gin-gonic/gin"
	"github.com/redis/go-redis/v9"
	"gorm.io/gorm"

	"github.com/wwxst/Atlas-Go-/internal/config"
	"github.com/wwxst/Atlas-Go-/internal/platform/httpserver/middleware"
)

// New 创建 HTTP 路由。当前只注册健康检查，不预设尚未确认的业务 API。
func New(cfg config.ServerConfig, logger *slog.Logger, db *gorm.DB, redisClient *redis.Client) *gin.Engine {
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

	health := NewHealthHandler(db, redisClient, logger)
	router.GET("/health/live", health.Live)
	router.GET("/health/ready", health.Ready)

	return router
}
