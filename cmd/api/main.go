// Package main 是 Atlas Go 后端 HTTP 服务的启动入口。
package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"github.com/wwxst/Atlas-Go-/internal/app"
	"github.com/wwxst/Atlas-Go-/internal/auth"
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
	args := os.Args[1:]
	var password string
	if len(args) != 0 {
		if len(args) != 3 || args[0] != "bootstrap-admin" {
			return errors.New("用法：atlas-api [bootstrap-admin <用户名> <昵称>]；初始化密码由安全的标准输入提供")
		}
		info, err := os.Stdin.Stat()
		if err != nil {
			return fmt.Errorf("检查密码输入失败：%w", err)
		}
		if info.Mode()&os.ModeCharDevice != 0 {
			return errors.New("请从受控密钥工具将密码传入标准输入，不在终端直接输入")
		}
		input, err := io.ReadAll(io.LimitReader(os.Stdin, 75))
		if err != nil {
			return errors.New("读取密码失败")
		}
		password = strings.TrimSuffix(strings.TrimSuffix(string(input), "\n"), "\r")
		if len(input) == 75 || strings.ContainsAny(password, "\r\n\x00") {
			return errors.New("标准输入须为单行管理员密码")
		}
	}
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
	if len(args) != 0 {
		if err := auth.BootstrapAdmin(startupCtx, application.DB, args[1], args[2], password); err != nil {
			return err
		}
		application.Logger.Info("初始管理员已创建", "id", 1)
		return nil
	}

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
