// Package healthcheck 负责探测服务接流量所需的基础设施。
package healthcheck

import (
	"context"
	"errors"
	"fmt"

	"github.com/redis/go-redis/v9"
	"gorm.io/gorm"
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
		return errors.New("PostgreSQL 数据库未初始化")
	}

	sqlDB, err := c.db.DB()
	if err != nil {
		return fmt.Errorf("获取 PostgreSQL 连接池失败：%w", err)
	}
	if err := sqlDB.PingContext(ctx); err != nil {
		return fmt.Errorf("PostgreSQL 不可用：%w", err)
	}

	if c.redis != nil {
		if err := c.redis.Ping(ctx).Err(); err != nil {
			return fmt.Errorf("Redis 不可用：%w", err)
		}
	}

	return nil
}
