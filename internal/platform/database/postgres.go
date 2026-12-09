// Package database 提供 PostgreSQL 连接初始化。
package database

import (
	"context"
	"errors"
	"fmt"

	"gorm.io/driver/postgres"
	"gorm.io/gorm"
	gormlogger "gorm.io/gorm/logger"

	"github.com/wwxst/Atlas-Go-/internal/config"
)

// New 创建 GORM 数据库连接，配置连接池并验证 PostgreSQL 可用性。
func New(ctx context.Context, cfg config.DatabaseConfig) (*gorm.DB, error) {
	db, err := gorm.Open(postgres.Open(cfg.URL), &gorm.Config{
		Logger:               gormlogger.Default.LogMode(gormlogger.Silent),
		DisableAutomaticPing: true,
	})
	if err != nil {
		return nil, fmt.Errorf("创建 PostgreSQL 连接失败：%w", err)
	}

	sqlDB, err := db.DB()
	if err != nil {
		return nil, fmt.Errorf("获取 PostgreSQL 连接池失败：%w", err)
	}

	sqlDB.SetMaxOpenConns(cfg.MaxOpenConns)
	sqlDB.SetMaxIdleConns(cfg.MaxIdleConns)
	sqlDB.SetConnMaxLifetime(cfg.ConnMaxLifetime)

	pingCtx, cancel := context.WithTimeout(ctx, cfg.ConnectTimeout)
	defer cancel()

	if err := sqlDB.PingContext(pingCtx); err != nil {
		if closeErr := sqlDB.Close(); closeErr != nil {
			return nil, fmt.Errorf("连接 PostgreSQL 失败：%w；关闭连接池也失败：%v", err, closeErr)
		}
		return nil, fmt.Errorf("连接 PostgreSQL 失败：%w", err)
	}

	return db, nil
}

// Ping 检查 PostgreSQL 连接池是否可用，供基础设施探测和就绪检查复用。
func Ping(ctx context.Context, db *gorm.DB) error {
	if db == nil {
		return errors.New("数据库未初始化（PostgreSQL）")
	}

	sqlDB, err := db.DB()
	if err != nil {
		return fmt.Errorf("获取 PostgreSQL 连接池失败：%w", err)
	}
	if err := sqlDB.PingContext(ctx); err != nil {
		return fmt.Errorf("数据库不可用（PostgreSQL）：%w", err)
	}
	return nil
}
