// Package main 是 Atlas Go 后端 HTTP 服务的启动入口。
package main

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/wwxst/Atlas-Go-/internal/app"
	"github.com/wwxst/Atlas-Go-/internal/config"
)

func main() {
	if err := run(); err != nil {
		fmt.Fprintf(os.Stderr, "Atlas Go 后端启动或运行失败：%v\n", err)
		os.Exit(1)
	}
}

// run 负责加载配置、初始化应用、启动 HTTP 服务并处理优雅关闭。
func run() error {
	cfg, err := config.Load()
	if err != nil {
		return fmt.Errorf("加载配置失败：%w", err)
	}

	startupCtx, startupCancel := context.WithTimeout(context.Background(), cfg.Database.ConnectTimeout+cfg.Redis.DialTimeout+5*time.Second)
	defer startupCancel()

	application, err := app.New(startupCtx, cfg)
	if err != nil {
		return fmt.Errorf("初始化应用失败：%w", err)
	}
	defer application.Close()

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	serverErr := make(chan error, 1)
	go func() {
		err := application.HTTP.ListenAndServe()
		if errors.Is(err, http.ErrServerClosed) {
			serverErr <- nil
			return
		}
		serverErr <- err
	}()

	application.Logger.Info("Atlas Go 后端已启动", "address", cfg.Server.Address)

	select {
	case err := <-serverErr:
		if err != nil {
			return fmt.Errorf("HTTP 服务异常退出：%w", err)
		}
	case <-ctx.Done():
		shutdownCtx, cancel := context.WithTimeout(context.Background(), cfg.Server.ShutdownTimeout)
		defer cancel()
		if err := application.HTTP.Shutdown(shutdownCtx); err != nil {
			return fmt.Errorf("HTTP 服务优雅关闭失败：%w", err)
		}
		application.Logger.Info("Atlas Go 后端已停止")
	}

	return nil
}
