package config

import (
	"testing"
	"time"
)

func validConfig() Config {
	return Config{
		Server: ServerConfig{
			Address:           ":8080",
			Mode:              "test",
			ReadHeaderTimeout: 5 * time.Second,
			IdleTimeout:       60 * time.Second,
			ShutdownTimeout:   10 * time.Second,
		},
		Database: DatabaseConfig{
			URL:             "postgres://atlas:secret@localhost:5432/atlas?sslmode=disable",
			MaxOpenConns:        20,
			MaxIdleConns:        2,
			ConnMaxLifetime: 30 * time.Minute,
			ConnectTimeout:  5 * time.Second,
		},
		Redis:   RedisConfig{PoolSize: 10},
		Logging: LoggingConfig{Level: "info", Format: "json"},
	}
}

func TestConfigValidateAcceptsValidConfig(t *testing.T) {
	if err := validConfig().Validate(); err != nil {
		t.Fatalf("有效配置不应校验失败：%v", err)
	}
}

func TestConfigValidateRequiresPostgresURL(t *testing.T) {
	cfg := validConfig()
	cfg.Database.URL = ""
	if err := cfg.Validate(); err == nil {
		t.Fatal("数据库连接串为空时应返回错误")
	}
}

func TestConfigValidateRejectsNonPostgresURL(t *testing.T) {
	cfg := validConfig()
	cfg.Database.URL = "mysql://localhost:3306/atlas"
	if err := cfg.Validate(); err == nil {
		t.Fatal("非 PostgreSQL 连接串应被拒绝")
	}
}

func TestConfigValidateRejectsInvalidPoolRange(t *testing.T) {
	cfg := validConfig()
	cfg.Database.MaxIdleConns = 30
	if err := cfg.Validate(); err == nil {
		t.Fatal("最小连接数大于最大连接数时应返回错误")
	}
}
