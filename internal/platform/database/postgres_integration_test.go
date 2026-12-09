package database

import (
	"context"
	"os"
	"testing"
	"time"

	"github.com/wwxst/Atlas-Go-/internal/config"
)

func TestPostgresConnectionIntegration(t *testing.T) {
	databaseURL := os.Getenv("ATLAS_TEST_DATABASE_URL")
	if databaseURL == "" {
		t.Skip("未设置 ATLAS_TEST_DATABASE_URL，跳过 PostgreSQL 集成测试")
	}

	db, err := New(context.Background(), config.DatabaseConfig{
		URL:             databaseURL,
		MaxOpenConns:    4,
		MaxIdleConns:    0,
		ConnMaxLifetime: time.Minute,
		ConnectTimeout:  5 * time.Second,
	})
	if err != nil {
		t.Fatalf("连接测试 PostgreSQL 失败：%v", err)
	}

	pingCtx, pingCancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer pingCancel()
	if err := Ping(pingCtx, db); err != nil {
		t.Fatalf("探测测试 PostgreSQL 失败：%v", err)
	}

	sqlDB, err := db.DB()
	if err != nil {
		t.Fatalf("获取测试数据库连接池失败：%v", err)
	}
	defer func() {
		if err := sqlDB.Close(); err != nil {
			t.Errorf("关闭测试 PostgreSQL 连接失败：%v", err)
		}
	}()

	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()

	var result int
	if err := db.WithContext(ctx).Raw("SELECT 1").Scan(&result).Error; err != nil {
		t.Fatalf("执行数据库探测查询失败：%v", err)
	}
	if result != 1 {
		t.Fatalf("数据库探测结果错误，期望 1，实际 %d", result)
	}
}


// TestPostgresPingRejectsNilDatabase 验证未初始化数据库时返回明确错误。
func TestPostgresPingRejectsNilDatabase(t *testing.T) {
	if err := Ping(context.Background(), nil); err == nil {
		t.Fatal("数据库未初始化时应返回错误")
	}
}
