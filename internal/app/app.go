// Package app 负责显式组装 Atlas Go 后端的基础设施和 HTTP 服务。
package app

import (
	"context"
	"fmt"
	"log/slog"
	"net/http"

	"github.com/redis/go-redis/v9"
	"gorm.io/gorm"

	"github.com/wwxst/Atlas-Go-/internal/auth"
	"github.com/wwxst/Atlas-Go-/internal/config"
	"github.com/wwxst/Atlas-Go-/internal/platform/cache"
	"github.com/wwxst/Atlas-Go-/internal/platform/database"
	"github.com/wwxst/Atlas-Go-/internal/platform/healthcheck"
	"github.com/wwxst/Atlas-Go-/internal/platform/httpserver"
	"github.com/wwxst/Atlas-Go-/internal/platform/logging"
	"github.com/wwxst/Atlas-Go-/internal/settings"
	"github.com/wwxst/Atlas-Go-/internal/storage"
)

// App 持有应用运行期间使用的资源。资源的创建和关闭都在这里集中管理。
type App struct {
	HTTP   *http.Server
	DB     *gorm.DB
	Redis  *redis.Client
	Logger *slog.Logger
}

// New 使用显式构造函数组装应用，不使用反射或自动依赖注入框架。
func New(ctx context.Context, cfg config.Config) (*App, error) {
	key, err := cfg.Auth.SigningKey()
	if err != nil {
		return nil, err
	}
	if cfg.Redis.Addr == "" {
		return nil, fmt.Errorf("认证服务缺少 Redis 地址")
	}
	logger, err := logging.New(cfg.Logging)
	if err != nil {
		return nil, fmt.Errorf("初始化日志失败：%w", err)
	}

	db, err := database.New(ctx, cfg.Database)
	if err != nil {
		return nil, fmt.Errorf("初始化 PostgreSQL 失败：%w", err)
	}

	redisClient, err := cache.NewClient(ctx, cfg.Redis)
	if err != nil {
		closeDatabase(db, logger)
		return nil, fmt.Errorf("初始化 Redis 客户端失败：%w", err)
	}

	readinessChecker := healthcheck.New(db, redisClient)
	router := httpserver.New(cfg.Server, logger, readinessChecker.Check)
	if err := router.SetTrustedProxies(cfg.Auth.TrustedProxies); err != nil {
		application := App{DB: db, Redis: redisClient, Logger: logger}
		application.Close()
		return nil, fmt.Errorf("配置可信代理失败：%w", err)
	}
	storageService, err := storage.NewService(db, cfg.Storage.UploadDir, cfg.Auth.CredentialKey, logger)
	if err != nil {
		application := App{DB: db, Redis: redisClient, Logger: logger}
		application.Close()
		return nil, fmt.Errorf("初始化文件存储失败：%w", err)
	}
	authHandler := auth.Register(router, auth.NewService(db, redisClient, cfg.Auth, key, logger), logger)
	systemGroup := router.Group("/api/sys-user", authHandler.Require(auth.System))
	authHandler.RegisterUserManagement(systemGroup)
	authHandler.RegisterSystemManagement(systemGroup, storageService)
	settings.Register(systemGroup, settings.NewService(db), logger)
	settings.RegisterProviders(systemGroup, settings.NewProviderService(db, cfg.Auth.CredentialKey), logger)
	settings.RegisterTemplates(systemGroup, settings.NewTemplateService(db), logger)
	storage.Register(systemGroup, storageService, logger)
	storage.RegisterPublic(router, storageService, logger)
	httpServer := &http.Server{
		Addr:              cfg.Server.Address,
		Handler:           router,
		ReadHeaderTimeout: cfg.Server.ReadHeaderTimeout,
		IdleTimeout:       cfg.Server.IdleTimeout,
	}

	return &App{HTTP: httpServer, DB: db, Redis: redisClient, Logger: logger}, nil
}

// Close 释放 Redis 和 PostgreSQL 连接。
func (a *App) Close() {
	if a.Redis != nil {
		if err := a.Redis.Close(); err != nil {
			a.Logger.Error("关闭 Redis 连接失败", "error", err)
		}
	}
	if a.DB != nil {
		closeDatabase(a.DB, a.Logger)
	}
}

func closeDatabase(db *gorm.DB, logger *slog.Logger) {
	sqlDB, err := db.DB()
	if err != nil {
		logger.Error("获取 PostgreSQL 连接池失败", "error", err)
		return
	}
	if err := sqlDB.Close(); err != nil {
		logger.Error("关闭 PostgreSQL 连接失败", "error", err)
	}
}
