package httpserver

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/redis/go-redis/v9"
	"gorm.io/gorm"

	"github.com/wwxst/Atlas-Go-/internal/platform/logging"
)

// HealthHandler 提供存活和就绪检查。
type HealthHandler struct {
	db     *gorm.DB
	redis  *redis.Client
	logger *slog.Logger
}

// NewHealthHandler 创建健康检查处理器。
func NewHealthHandler(db *gorm.DB, redisClient *redis.Client, logger *slog.Logger) *HealthHandler {
	return &HealthHandler{db: db, redis: redisClient, logger: logger}
}

// Live 只检查 HTTP 进程是否能够响应，不检查外部依赖。
func (h *HealthHandler) Live(c *gin.Context) {
	c.JSON(http.StatusOK, gin.H{"status": "ok", "request_id": logging.RequestID(c.Request.Context())})
}

// Ready 检查服务依赖是否可用。Redis 未配置时不作为就绪条件。
func (h *HealthHandler) Ready(c *gin.Context) {
	ctx, cancel := context.WithTimeout(c.Request.Context(), 2*time.Second)
	defer cancel()

	if err := h.checkPostgres(ctx); err != nil {
		logging.FromContext(ctx, h.logger).ErrorContext(ctx, "就绪检查失败：PostgreSQL 不可用", "error", err)
		c.JSON(http.StatusServiceUnavailable, gin.H{"status": "not_ready", "request_id": logging.RequestID(ctx)})
		return
	}

	if h.redis != nil {
		if err := h.redis.Ping(ctx).Err(); err != nil {
			logging.FromContext(ctx, h.logger).ErrorContext(ctx, "就绪检查失败：Redis 不可用", "error", err)
			c.JSON(http.StatusServiceUnavailable, gin.H{"status": "not_ready", "request_id": logging.RequestID(ctx)})
			return
		}
	}

	c.JSON(http.StatusOK, gin.H{"status": "ready", "request_id": logging.RequestID(ctx)})
}

func (h *HealthHandler) checkPostgres(ctx context.Context) error {
	if h.db == nil {
		return errors.New("PostgreSQL 数据库未初始化")
	}
	sqlDB, err := h.db.DB()
	if err != nil {
		return err
	}
	return sqlDB.PingContext(ctx)
}
