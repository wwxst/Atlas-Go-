package cache

import (
	"context"
	"net"
	"testing"
	"time"

	"github.com/wwxst/Atlas-Go-/internal/config"
)

// TestNewClientHonorsContextDeadline 验证 Redis 响应卡住时，客户端遵守调用方的 Context 截止时间。
func TestNewClientHonorsContextDeadline(t *testing.T) {
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("启动模拟 Redis 监听器失败：%v", err)
	}

	releaseServer := make(chan struct{})
	serverDone := make(chan struct{})
	connection := make(chan net.Conn, 1)
	go func() {
		defer close(serverDone)
		conn, err := listener.Accept()
		if err != nil {
			return
		}
		connection <- conn

		buffer := make([]byte, 128)
		_, _ = conn.Read(buffer)
		<-releaseServer
		_ = conn.Close()
	}()
	defer func() {
		close(releaseServer)
		_ = listener.Close()
		select {
		case conn := <-connection:
			_ = conn.Close()
		default:
		}
		<-serverDone
	}()

	ctx, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
	defer cancel()

	startedAt := time.Now()
	_, err = NewClient(ctx, config.RedisConfig{
		Addr:         listener.Addr().String(),
		DialTimeout:  time.Second,
		ReadTimeout:  3 * time.Second,
		WriteTimeout: time.Second,
	})
	elapsed := time.Since(startedAt)

	if err == nil {
		t.Fatal("Redis 未返回响应时应因 Context 截止时间而失败")
	}
	if elapsed > 1500*time.Millisecond {
		t.Fatalf("Redis 探测未及时遵守 Context 截止时间，耗时 %s", elapsed)
	}
}
