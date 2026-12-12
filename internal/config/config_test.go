package config

import (
	"bytes"
	"crypto/rand"
	"encoding/base64"
	"os"
	"path/filepath"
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
			MaxOpenConns:    20,
			MaxIdleConns:    2,
			ConnMaxLifetime: 30 * time.Minute,
			ConnectTimeout:  5 * time.Second,
		},
		Redis:   RedisConfig{Addr: "127.0.0.1:6379", PoolSize: 10, DialTimeout: time.Second, ReadTimeout: time.Second, WriteTimeout: time.Second},
		Auth:    AuthConfig{Secret: testSecret(), Issuer: "web-project", AccessTTL: time.Minute, RefreshTTL: time.Hour, RateWindow: time.Minute, MaxConcurrent: 8, MaxByIP: 60, MaxByAccount: 20},
		Storage: StorageConfig{UploadDir: filepath.Join(os.TempDir(), "atlas-upload-test")},
		Logging: LoggingConfig{Level: "info", Format: "json"},
	}
}

func testSecret() string {
	key := make([]byte, 32)
	_, _ = rand.Read(key)
	return base64.StdEncoding.EncodeToString(key)
}

// TestSigningKeyLegacyBase64 验证同一旧签名密钥有无填充均解码为原始字节。
func TestSigningKeyLegacyBase64(t *testing.T) {
	want := bytes.Repeat([]byte{0xfb}, 32)
	for _, encoding := range []*base64.Encoding{base64.StdEncoding, base64.RawStdEncoding} {
		cfg := AuthConfig{Secret: encoding.EncodeToString(want)}
		got, err := cfg.SigningKey()
		if err != nil || !bytes.Equal(got, want) {
			t.Fatal("Base64 填充差异不应改变签名密钥")
		}
	}
	for _, encoded := range []string{"invalid=", base64.RawStdEncoding.EncodeToString(want[:31])} {
		if _, err := (AuthConfig{Secret: encoded}).SigningKey(); err == nil {
			t.Fatal("无效格式或过短密钥不能通过")
		}
	}
}

func TestConfigValidateRequiresAuthDependencies(t *testing.T) {
	cfg := validConfig()
	cfg.Auth.Secret = ""
	if err := cfg.Validate(); err == nil {
		t.Fatal("缺少 JWT 密钥应停止启动")
	}
	cfg = validConfig()
	cfg.Redis.Addr = ""
	if err := cfg.Validate(); err == nil {
		t.Fatal("缺少 Redis 地址应停止启动")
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
		t.Fatal("最大空闲连接数大于最大打开连接数时应返回错误")
	}
}

// TestLoadRejectsMissingExplicitConfigFile 验证显式指定的配置文件不存在时必须报错，不能静默回退到默认配置。
func TestLoadRejectsMissingExplicitConfigFile(t *testing.T) {
	t.Setenv("ATLAS_CONFIG_FILE", filepath.Join(t.TempDir(), "missing.yaml"))
	t.Setenv("ATLAS_DATABASE_URL", "postgres://atlas:secret@localhost:5432/atlas?sslmode=disable")

	if _, err := Load(); err == nil {
		t.Fatal("显式指定的配置文件不存在时应返回错误")
	}
}

// TestLoadEnvironmentOverridesConfigFile 验证环境变量优先级高于 YAML 配置文件。
func TestLoadEnvironmentOverridesConfigFile(t *testing.T) {
	configPath := filepath.Join(t.TempDir(), "config.yaml")
	configContent := []byte("database:\n  url: postgres://file-user:file-pass@localhost:5432/file_db?sslmode=disable\nredis:\n  addr: file-redis:6379\n")
	if err := os.WriteFile(configPath, configContent, 0o600); err != nil {
		t.Fatalf("写入测试配置文件失败：%v", err)
	}

	t.Setenv("ATLAS_CONFIG_FILE", configPath)
	t.Setenv("ATLAS_DATABASE_URL", "postgres://env-user:env-pass@localhost:5432/env_db?sslmode=disable")
	t.Setenv("ATLAS_REDIS_ADDR", "127.0.0.1:6379")
	t.Setenv("ATLAS_AUTH_SECRET", testSecret())
	t.Setenv("ATLAS_STORAGE_UPLOAD_DIR", t.TempDir())

	cfg, err := Load()
	if err != nil {
		t.Fatalf("加载测试配置失败：%v", err)
	}
	if cfg.Database.URL != "postgres://env-user:env-pass@localhost:5432/env_db?sslmode=disable" {
		t.Fatalf("环境变量应覆盖配置文件，实际连接串为 %q", cfg.Database.URL)
	}
	if cfg.Redis.Addr != "127.0.0.1:6379" {
		t.Fatalf("环境变量应覆盖 Redis 地址，实际地址为 %q", cfg.Redis.Addr)
	}
}
