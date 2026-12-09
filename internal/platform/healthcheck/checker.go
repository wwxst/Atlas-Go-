// Package healthcheck 负责探测服务接流量所需的基础设施。
package healthcheck

import (
	"context"
	"errors"
	"fmt"

	"github.com/redis/go-redis/v9"
	"gorm.io/gorm"

	"github.com/wwxst/Atlas-Go-/internal/platform/database"
)

// Checker 检查 PostgreSQL 和已配置 Redis 的可用性。
type Checker struct {
	db    *gorm.DB
	redis *redis.Client
}

// New 创建基础设施就绪检查器。
func New(db *gorm.DB, redisClient *redis.Client) *Checker {
	return &Checker{db: db, redis: redisClient}
}

// Check 检查 PostgreSQL 和已配置的 Redis。Redis 未配置时不作为就绪条件。
func (c *Checker) Check(ctx context.Context) error {
	if c == nil || c.db == nil {
		return errors.New("数据库未初始化（PostgreSQL）")
	}

	if err := database.Ping(ctx, c.db); err != nil {
		return err
	}

	if c.redis != nil {
		if err := c.redis.Ping(ctx).Err(); err != nil {
			return fmt.Errorf("缓存不可用（Redis）：%w", err)
		}
	}

	return nil
}
