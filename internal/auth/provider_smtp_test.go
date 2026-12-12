package auth

import (
	"bufio"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"io"
	"math/big"
	"mime/quotedprintable"
	"net"
	"net/mail"
	"strings"
	"testing"
	"time"
)

// TestSMTPEncryptedDelivery 对实际本地 TLS 连接验证证书检查、SMTP 接收和明文拒绝。
func TestSMTPEncryptedDelivery(t *testing.T) {
	for _, mode := range []string{"SSL", "STARTTLS"} {
		t.Run(mode, func(t *testing.T) { testSMTPMode(t, mode) })
	}
}

func testSMTPMode(t *testing.T, mode string) {
	t.Helper()
	listener, messages, roots := smtpFixture(t, mode == "STARTTLS")
	_, port, err := net.SplitHostPort(listener.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	settings := map[string]string{"host": "127.0.0.1", "port": port, "username": "fixture", "password": "synthetic-fixture", "from-address": "sender@example.invalid", "from-name": "Atlas", "security": mode}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := deliverSMTP(ctx, settings, "receiver@example.invalid", "432198", nil); err == nil {
		t.Fatal("未受信证书不能被接受")
	}
	if err := deliverSMTP(ctx, settings, "receiver@example.invalid", "432198", roots); err != nil {
		t.Fatal(err)
	}
	select {
	case message := <-messages:
		if message.recipient != "receiver@example.invalid" {
			t.Fatal("SMTP 信封没有使用指定收件地址")
		}
		if !strings.Contains(readFixtureMailBody(t, message.data), "您的验证码为：432198") {
			t.Fatal("SMTP DATA 未包含预期验证码")
		}
	case <-ctx.Done():
		t.Fatal("SMTP 接收超时")
	}
	settings["security"] = "NONE"
	if err := deliverSMTP(ctx, settings, "receiver@example.invalid", "432198", roots); err == nil {
		t.Fatal("不能在明文 SMTP 发送")
	}
}

// readFixtureMailBody 验证 7 位传输格式后，返回邮件客户端解码得到的正文。
func readFixtureMailBody(t *testing.T, raw string) string {
	t.Helper()
	msg, err := mail.ReadMessage(strings.NewReader(raw))
	if err != nil || msg.Header.Get("Content-Transfer-Encoding") != "quoted-printable" {
		t.Fatal("邮件没有使用可解码的 7 位正文编码")
	}
	body, err := io.ReadAll(quotedprintable.NewReader(msg.Body))
	if err != nil {
		t.Fatal("邮件正文解码失败")
	}
	return string(body)
}

type fixtureMail struct {
	recipient string // SMTP RCPT TO，不使用邮件正文中的 To 头推断投递目标。
	data      string
}

// smtpFixture 是隔离的测试 SMTP 接收方，足以验证真实 TCP、AUTH 和 DATA 边界；不会投递外部消息。
func smtpFixture(t *testing.T, startTLS bool) (net.Listener, <-chan fixtureMail, *x509.CertPool) {
	t.Helper()
	public, private, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	cert := &x509.Certificate{SerialNumber: big.NewInt(1), Subject: pkix.Name{CommonName: "Atlas SMTP fixture"}, NotBefore: time.Now().Add(-time.Minute), NotAfter: time.Now().Add(time.Hour), IPAddresses: []net.IP{net.ParseIP("127.0.0.1")}, ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth}, KeyUsage: x509.KeyUsageDigitalSignature}
	der, err := x509.CreateCertificate(rand.Reader, cert, cert, public, private)
	if err != nil {
		t.Fatal(err)
	}
	trusted, err := x509.ParseCertificate(der)
	if err != nil {
		t.Fatal(err)
	}
	roots := x509.NewCertPool()
	roots.AddCert(trusted)
	config := &tls.Config{Certificates: []tls.Certificate{{Certificate: [][]byte{der}, PrivateKey: private}}, MinVersion: tls.VersionTLS12}
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	messages := make(chan fixtureMail, 8)
	done := make(chan struct{})
	t.Cleanup(func() { _ = listener.Close(); <-done })
	go func() {
		defer close(done)
		for {
			conn, err := listener.Accept()
			if err != nil {
				return
			}
			serveFixtureSMTP(conn, messages, config, startTLS)
		}
	}()
	return listener, messages, roots
}

func serveFixtureSMTP(conn net.Conn, messages chan<- fixtureMail, config *tls.Config, startTLS bool) {
	defer func() { _ = conn.Close() }()
	if err := conn.SetDeadline(time.Now().Add(6 * time.Second)); err != nil {
		return
	}
	encrypted, authenticated := !startTLS, false
	var recipient string
	if encrypted {
		conn = tls.Server(conn, config)
	}
	reader := bufio.NewReader(conn)
	if _, err := io.WriteString(conn, "220 fixture ESMTP\r\n"); err != nil {
		return
	}
	for {
		line, err := reader.ReadString('\n')
		if err != nil {
			return
		}
		response := "250 OK\r\n"
		switch {
		case strings.HasPrefix(line, "EHLO "):
			response = "250-fixture\r\n250 STARTTLS\r\n"
			if encrypted {
				response = "250-fixture\r\n250 AUTH PLAIN\r\n"
			}
		case line == "STARTTLS\r\n" && !encrypted:
			if _, err := io.WriteString(conn, "220 TLS ready\r\n"); err != nil {
				return
			}
			secure := tls.Server(conn, config)
			if err := secure.Handshake(); err != nil {
				return
			}
			conn = secure
			reader = bufio.NewReader(conn)
			encrypted = true
			continue
		case strings.HasPrefix(line, "AUTH PLAIN "):
			if !encrypted {
				return
			}
			authenticated = true
			response = "235 OK\r\n"
		case line == "QUIT\r\n":
			_, _ = io.WriteString(conn, "221 Bye\r\n")
			return
		case strings.HasPrefix(line, "MAIL FROM:"):
			recipient = ""
		case strings.HasPrefix(line, "RCPT TO:<"):
			address, ok := strings.CutSuffix(strings.TrimPrefix(line, "RCPT TO:<"), ">\r\n")
			if !authenticated || !ok || address == "" || recipient != "" {
				response = "550 fixture expects exactly one recipient\r\n"
			} else {
				recipient = address
			}
		case line == "DATA\r\n":
			if !authenticated || recipient == "" {
				return
			}
			if _, err := io.WriteString(conn, "354 Continue\r\n"); err != nil {
				return
			}
			var msg strings.Builder
			for {
				body, err := reader.ReadString('\n')
				if err != nil {
					return
				}
				if body == ".\r\n" {
					break
				}
				msg.WriteString(body)
			}
			if strings.IndexFunc(msg.String(), func(r rune) bool { return r > 127 }) >= 0 {
				response = "554 relay requires 7-bit DATA\r\n"
			} else {
				messages <- fixtureMail{recipient: recipient, data: msg.String()}
			}
		}
		if _, err := io.WriteString(conn, response); err != nil {
			return
		}
	}
}
