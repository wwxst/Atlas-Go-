// Package cache 提供 Redis 客户端初始化。
package cache

import (
	"context"
	"fmt"

	"github.com/redis/go-redis/v9"

	"github.com/wwxst/Atlas-Go-/internal/config"
)

// NewClient 创建 Redis 客户端。
// Redis 地址为空时返回 nil，表示当前环境暂不启用 Redis；配置了地址但连接失败时明确报错。
func NewClient(ctx context.Context, cfg config.RedisConfig) (*redis.Client, error) {
	if cfg.Addr == "" {
		return nil, nil
	}

	client := redis.NewClient(&redis.Options{
		Addr:     cfg.Addr,
		Password: cfg.Password,
		DB:       cfg.DB,
		PoolSize: cfg.PoolSize,
		// 验证码消费、发送额度和登录计数不是幂等命令；响应丢失时不能重放。
		MaxRetries:            -1,
		ContextTimeoutEnabled: true,
		DialTimeout:           cfg.DialTimeout,
		ReadTimeout:           cfg.ReadTimeout,
		WriteTimeout:          cfg.WriteTimeout,
	})

	if err := client.Ping(ctx).Err(); err != nil {
		if closeErr := client.Close(); closeErr != nil {
			return nil, fmt.Errorf("连接 Redis 失败：%w；关闭 Redis 客户端也失败：%v", err, closeErr)
		}
		return nil, fmt.Errorf("连接 Redis 失败：%w", err)
	}

	return client, nil
}
