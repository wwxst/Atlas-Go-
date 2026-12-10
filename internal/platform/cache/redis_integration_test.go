package cache

import (
	"context"
	"os"
	"testing"
	"time"

	"github.com/wwxst/Atlas-Go-/internal/config"
)

func TestRedisConnectionIntegration(t *testing.T) {
	address := os.Getenv("ATLAS_TEST_REDIS_ADDR")
	if address == "" {
		t.Skip("未设置 ATLAS_TEST_REDIS_ADDR，跳过 Redis 集成测试")
	}

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	client, err := NewClient(ctx, config.RedisConfig{
		Addr:         address,
		PoolSize:     4,
		DialTimeout:  2 * time.Second,
		ReadTimeout:  2 * time.Second,
		WriteTimeout: 2 * time.Second,
	})
	if err != nil {
		t.Fatalf("连接测试 Redis 失败：%v", err)
	}
	defer func() {
		if err := client.Close(); err != nil {
			t.Errorf("关闭测试 Redis 客户端失败：%v", err)
		}
	}()

	if client.Options().MaxRetries != 0 {
		t.Fatal("应用 Redis 客户端不应自动重放认证命令")
	}
	if err := client.Ping(ctx).Err(); err != nil {
		t.Fatalf("Redis PING 失败：%v", err)
	}
}
