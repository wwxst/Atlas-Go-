package auth

import (
	"bufio"
	"context"
	"io"
	"net"
	"slices"
	"strings"
	"testing"
	"time"
)

// TestSMTPRejectsNone 确认旧明文配置在拨号前被拒绝，而不是因网络错误偶然失败。
func TestSMTPRejectsNone(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	cfg := smtpSecuritySettings("1", "NONE")
	err := deliverSMTP(ctx, cfg, "receiver@example.invalid", "432198", nil)
	if err == nil || err.Error() != "SMTP 必须配置 SSL 或 STARTTLS" {
		t.Fatal("NONE 配置应在网络操作前被明确拒绝")
	}
}

// TestSMTPRequiresSTARTTLS 使用实际环回连接，确认无扩展或升级失败时不发送认证和邮件。
func TestSMTPRequiresSTARTTLS(t *testing.T) {
	for _, advertise := range []bool{false, true} {
		name := "未声明扩展"
		if advertise {
			name = "拒绝加密升级"
		}
		t.Run(name, func(t *testing.T) {
			listener, err := net.ListenTCP("tcp4", &net.TCPAddr{IP: net.IPv4(127, 0, 0, 1)})
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = listener.Close() })
			if err := listener.SetDeadline(time.Now().Add(3 * time.Second)); err != nil {
				t.Fatal(err)
			}
			commands := make(chan []string, 1)
			go func() { commands <- captureRejectedSTARTTLS(listener, advertise) }()
			_, port, err := net.SplitHostPort(listener.Addr().String())
			if err != nil {
				t.Fatal(err)
			}
			ctx, cancel := context.WithTimeout(t.Context(), 4*time.Second)
			defer cancel()
			if err := deliverSMTP(ctx, smtpSecuritySettings(port, "STARTTLS"), "receiver@example.invalid", "432198", nil); err == nil {
				t.Fatal("未建立 TLS 不能报告发送成功")
			}
			select {
			case got := <-commands:
				if !slices.Contains(got, "EHLO") || (advertise && !slices.Contains(got, "STARTTLS")) {
					t.Fatalf("未实际执行预期的 SMTP 协商：%v", got)
				}
				for _, verb := range got {
					switch verb {
					case "EHLO", "HELO", "STARTTLS", "QUIT":
					default:
						t.Fatal("未建立 TLS 时不得发送认证或邮件命令")
					}
				}
			case <-ctx.Done():
				t.Fatal("未在期限内观察到 SMTP 协商结束")
			}
		})
	}
}

func smtpSecuritySettings(port, security string) map[string]string {
	return map[string]string{"host": "127.0.0.1", "port": port, "username": "fixture", "password": "synthetic-fixture", "from-address": "sender@example.invalid", "from-name": "Atlas", "security": security}
}

// captureRejectedSTARTTLS 模拟不能升级的中继；只保存命令名，不保存凭据或邮件参数。
func captureRejectedSTARTTLS(listener *net.TCPListener, advertise bool) []string {
	conn, err := listener.Accept()
	if err != nil {
		return nil
	}
	defer func() { _ = conn.Close() }()
	if err := conn.SetDeadline(time.Now().Add(3 * time.Second)); err != nil {
		return nil
	}
	if _, err := io.WriteString(conn, "220 fixture ESMTP\r\n"); err != nil {
		return nil
	}
	var commands []string
	reader := bufio.NewScanner(conn)
	for reader.Scan() {
		verb, _, _ := strings.Cut(reader.Text(), " ")
		commands = append(commands, verb)
		reply := "250 fixture\r\n"
		switch verb {
		case "EHLO":
			reply = "250-fixture\r\n250 AUTH PLAIN\r\n"
			if advertise {
				reply = "250-fixture\r\n250-STARTTLS\r\n250 AUTH PLAIN\r\n"
			}
		case "HELO":
		case "STARTTLS":
			reply = "454 TLS not available\r\n"
		case "QUIT":
			reply = "221 Bye\r\n"
		default:
			return commands
		}
		if _, err := io.WriteString(conn, reply); err != nil || verb == "QUIT" {
			return commands
		}
	}
	return commands
}
