// Package config 统一加载并校验服务配置。
package config

import (
	"encoding/base64"
	"errors"
	"fmt"
	"net/url"
	"os"
	"strings"
	"time"

	"github.com/spf13/viper"
)

// Config 是应用唯一的运行配置入口。
type Config struct {
	Server   ServerConfig   `mapstructure:"server"`
	Database DatabaseConfig `mapstructure:"database"`
	Redis    RedisConfig    `mapstructure:"redis"`
	Logging  LoggingConfig  `mapstructure:"logging"`
	Auth     AuthConfig     `mapstructure:"auth"`
	Storage  StorageConfig  `mapstructure:"storage"`
}

// StorageConfig 保存文件存储的运行参数。上传目录属于部署配置，不写入数据库。
type StorageConfig struct {
	UploadDir string `mapstructure:"upload_dir"`
}

// AuthConfig 保留旧 JWT 生命周期、登录保护上限和可显式配置的可信代理。
type AuthConfig struct {
	Secret         string        `mapstructure:"secret"`
	CredentialKey  string        `mapstructure:"credential_key"`
	Issuer         string        `mapstructure:"issuer"`
	AccessTTL      time.Duration `mapstructure:"access_ttl"`
	RefreshTTL     time.Duration `mapstructure:"refresh_ttl"`
	RateWindow     time.Duration `mapstructure:"rate_window"`
	MaxConcurrent  int           `mapstructure:"max_concurrent"`
	MaxByIP        int           `mapstructure:"max_by_ip"`
	MaxByAccount   int           `mapstructure:"max_by_account"`
	TrustedProxies []string      `mapstructure:"trusted_proxies"`
	DatacenterID   int64         `mapstructure:"datacenter_id"`
	WorkerID       int64         `mapstructure:"worker_id"`
}

// SigningKey 解码从部署环境注入的 HS256 密钥；错误不包含密钥原文。
func (a AuthConfig) SigningKey() ([]byte, error) {
	key, err := base64.StdEncoding.DecodeString(a.Secret)
	if err != nil {
		// 旧 Java 部署允许省略标准 Base64 的末尾填充，不更换实际签名密钥。
		key, err = base64.RawStdEncoding.DecodeString(a.Secret)
	}
	if err != nil || len(key) < 32 {
		return nil, errors.New("ATLAS_AUTH_SECRET 必须是解码后至少 32 字节的 Base64 密钥")
	}
	return key, nil
}

// ServerConfig 保存 HTTP 服务参数。
type ServerConfig struct {
	Address           string        `mapstructure:"address"`
	Mode              string        `mapstructure:"mode"`
	ReadHeaderTimeout time.Duration `mapstructure:"read_header_timeout"`
	IdleTimeout       time.Duration `mapstructure:"idle_timeout"`
	ShutdownTimeout   time.Duration `mapstructure:"shutdown_timeout"`
}

// DatabaseConfig 保存 PostgreSQL 连接池参数。
type DatabaseConfig struct {
	URL             string        `mapstructure:"url"`
	MaxOpenConns    int           `mapstructure:"max_open_conns"`
	MaxIdleConns    int           `mapstructure:"max_idle_conns"`
	ConnMaxLifetime time.Duration `mapstructure:"conn_max_lifetime"`
	ConnectTimeout  time.Duration `mapstructure:"connect_timeout"`
}

// RedisConfig 保存 Redis 连接参数。Addr 为空时表示当前环境不启用 Redis。
type RedisConfig struct {
	Addr         string        `mapstructure:"addr"`
	Password     string        `mapstructure:"password"`
	DB           int           `mapstructure:"db"`
	PoolSize     int           `mapstructure:"pool_size"`
	DialTimeout  time.Duration `mapstructure:"dial_timeout"`
	ReadTimeout  time.Duration `mapstructure:"read_timeout"`
	WriteTimeout time.Duration `mapstructure:"write_timeout"`
}

// LoggingConfig 保存结构化日志参数。
type LoggingConfig struct {
	Level     string `mapstructure:"level"`
	Format    string `mapstructure:"format"`
	AddSource bool   `mapstructure:"add_source"`
}

// Load 从可选 YAML 文件和 ATLAS_ 前缀环境变量加载配置，并在返回前完成校验。
// 环境变量优先级高于配置文件，敏感值建议只通过环境变量或密钥管理系统提供。
func Load() (Config, error) {
	v := viper.New()
	v.SetEnvPrefix("ATLAS")
	v.SetEnvKeyReplacer(strings.NewReplacer(".", "_"))
	v.AutomaticEnv()
	// 旧部署可继续使用原凭据加密密钥；显式 Atlas 配置优先。
	if err := v.BindEnv("auth.credential_key", "ATLAS_AUTH_CREDENTIAL_KEY", "STORAGE_ENCRYPTION_KEY"); err != nil {
		return Config{}, fmt.Errorf("绑定服务商凭据配置：%w", err)
	}
	setDefaults(v)

	configFile := strings.TrimSpace(os.Getenv("ATLAS_CONFIG_FILE"))
	if configFile != "" {
		v.SetConfigFile(configFile)
	} else {
		v.SetConfigName("config")
		v.SetConfigType("yaml")
		v.AddConfigPath("./configs")
		v.AddConfigPath(".")
	}

	if err := v.ReadInConfig(); err != nil {
		var notFound viper.ConfigFileNotFoundError
		if !errors.As(err, &notFound) || configFile != "" {
			return Config{}, fmt.Errorf("读取配置文件失败：%w", err)
		}
	}

	var cfg Config
	if err := v.Unmarshal(&cfg); err != nil {
		return Config{}, fmt.Errorf("解析配置失败：%w", err)
	}
	if err := cfg.Validate(); err != nil {
		return Config{}, err
	}

	return cfg, nil
}

// Validate 检查配置是否完整、取值是否合理。
func (c Config) Validate() error {
	if strings.TrimSpace(c.Server.Address) == "" {
		return errors.New("server.address 不能为空")
	}
	if c.Server.Mode != "debug" && c.Server.Mode != "release" && c.Server.Mode != "test" {
		return errors.New("server.mode 只允许 debug、release 或 test")
	}
	if c.Server.ReadHeaderTimeout <= 0 || c.Server.IdleTimeout <= 0 || c.Server.ShutdownTimeout <= 0 {
		return errors.New("HTTP 超时配置必须大于零")
	}

	if strings.TrimSpace(c.Database.URL) == "" {
		return errors.New("database.url 未配置，请设置 ATLAS_DATABASE_URL")
	}
	parsedURL, err := url.Parse(c.Database.URL)
	if err != nil || (parsedURL.Scheme != "postgres" && parsedURL.Scheme != "postgresql") || parsedURL.Hostname() == "" {
		return errors.New("database.url 必须是有效的 PostgreSQL 连接串")
	}
	if c.Database.MaxOpenConns < 1 || c.Database.MaxIdleConns < 0 || c.Database.MaxIdleConns > c.Database.MaxOpenConns {
		return errors.New("数据库连接池参数不合法")
	}
	if c.Database.ConnectTimeout <= 0 || c.Database.ConnMaxLifetime <= 0 {
		return errors.New("数据库超时和连接生命周期必须大于零")
	}

	if strings.TrimSpace(c.Redis.Addr) == "" {
		return errors.New("redis.addr 未配置，请设置 ATLAS_REDIS_ADDR")
	}
	if c.Redis.DB < 0 || c.Redis.PoolSize < 0 {
		return errors.New("redis DB 和连接池参数不能为负数")
	}
	if c.Redis.DialTimeout <= 0 || c.Redis.ReadTimeout <= 0 || c.Redis.WriteTimeout <= 0 {
		return errors.New("redis 超时配置必须大于零")
	}

	if _, err := c.Auth.SigningKey(); err != nil {
		return err
	}
	if strings.TrimSpace(c.Auth.Issuer) == "" || c.Auth.AccessTTL < time.Second || c.Auth.RefreshTTL < c.Auth.AccessTTL || c.Auth.RateWindow < time.Second {
		return errors.New("认证签发者、Token 有效期或登录限流窗口配置不合法")
	}
	if c.Auth.MaxConcurrent < 1 || c.Auth.MaxConcurrent > 1024 || c.Auth.MaxByIP < 1 || c.Auth.MaxByAccount < 1 {
		return errors.New("登录保护并发或请求次数配置不合法")
	}
	if c.Auth.DatacenterID < 0 || c.Auth.DatacenterID > 31 || c.Auth.WorkerID < 0 || c.Auth.WorkerID > 31 {
		return errors.New("雪花 ID 节点编号须在 0 到 31 之间")
	}

	if strings.TrimSpace(c.Storage.UploadDir) == "" {
		return errors.New("storage.upload_dir 不能为空，请设置 ATLAS_STORAGE_UPLOAD_DIR")
	}

	switch strings.ToLower(c.Logging.Level) {
	case "debug", "info", "warn", "error":
	default:
		return errors.New("logging.level 只允许 debug、info、warn 或 error")
	}
	switch strings.ToLower(c.Logging.Format) {
	case "json", "text":
	default:
		return errors.New("logging.format 只允许 json 或 text")
	}

	return nil
}

func setDefaults(v *viper.Viper) {
	v.SetDefault("server.address", ":8080")
	v.SetDefault("server.mode", "debug")
	v.SetDefault("server.read_header_timeout", 5*time.Second)
	v.SetDefault("server.idle_timeout", 60*time.Second)
	v.SetDefault("server.shutdown_timeout", 10*time.Second)

	v.SetDefault("database.url", "")
	v.SetDefault("database.max_open_conns", int32(20))
	v.SetDefault("database.max_idle_conns", int32(2))
	v.SetDefault("database.conn_max_lifetime", 30*time.Minute)
	v.SetDefault("database.connect_timeout", 5*time.Second)

	v.SetDefault("redis.addr", "")
	v.SetDefault("redis.password", "")
	v.SetDefault("redis.db", 0)
	v.SetDefault("redis.pool_size", 10)
	v.SetDefault("redis.dial_timeout", 3*time.Second)
	v.SetDefault("redis.read_timeout", 3*time.Second)
	v.SetDefault("redis.write_timeout", 3*time.Second)

	// Go 使用可解析的时长格式；30 天表示 720 小时。
	v.SetDefault("auth.secret", "")
	v.SetDefault("auth.credential_key", "")
	v.SetDefault("auth.issuer", "web-project")
	v.SetDefault("auth.access_ttl", 30*time.Minute)
	v.SetDefault("auth.refresh_ttl", 30*24*time.Hour)
	v.SetDefault("auth.rate_window", time.Minute)
	v.SetDefault("auth.max_concurrent", 8)
	v.SetDefault("auth.max_by_ip", 60)
	v.SetDefault("auth.max_by_account", 20)
	v.SetDefault("auth.trusted_proxies", []string{})
	v.SetDefault("auth.datacenter_id", 0)
	v.SetDefault("auth.worker_id", 0)

	v.SetDefault("storage.upload_dir", "")

	v.SetDefault("logging.level", "info")
	v.SetDefault("logging.format", "json")
	v.SetDefault("logging.add_source", false)
}
