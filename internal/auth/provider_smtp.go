package auth

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"mime"
	"mime/quotedprintable"
	"net"
	"net/mail"
	"net/smtp"
	"strconv"
	"strings"
	"time"
)

// deliverSMTP 使用已配置的传输模式。SSL 和 STARTTLS 均验证主机名，不能失败后回落到明文。
// 整个发送过程受请求取消和超时约束；拒绝旧配置中的明文 NONE 模式。
func deliverSMTP(ctx context.Context, cfg map[string]string, target, code string, roots *x509.CertPool) error {
	port, err := strconv.Atoi(cfg["port"])
	if err != nil || port < 1 || port > 65535 {
		return errors.New("SMTP 端口不合法")
	}
	from, err := mail.ParseAddress(cfg["from-address"])
	if err != nil || from.Address != cfg["from-address"] || strings.ContainsAny(cfg["from-name"], "\r\n") {
		return errors.New("SMTP 发件人格式不合法")
	}
	to, err := mail.ParseAddress(target)
	if err != nil || to.Address != target {
		return errors.New("邮箱目标格式不合法")
	}
	host, security := cfg["host"], cfg["security"]
	if security != "SSL" && security != "STARTTLS" {
		return errors.New("SMTP 必须配置 SSL 或 STARTTLS")
	}
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	dialer := &net.Dialer{}
	address := net.JoinHostPort(host, strconv.Itoa(port))
	tlsConfig := &tls.Config{ServerName: host, MinVersion: tls.VersionTLS12, RootCAs: roots}
	var conn net.Conn
	if security == "SSL" {
		conn, err = (&tls.Dialer{NetDialer: dialer, Config: tlsConfig}).DialContext(ctx, "tcp", address)
	} else {
		conn, err = dialer.DialContext(ctx, "tcp", address)
	}
	if err != nil {
		return err
	}
	defer func() { _ = conn.Close() }()
	stop := context.AfterFunc(ctx, func() { _ = conn.Close() })
	defer stop()
	if deadline, ok := ctx.Deadline(); ok {
		if err := conn.SetDeadline(deadline); err != nil {
			return err
		}
	}
	client, err := smtp.NewClient(conn, host)
	if err != nil {
		return err
	}
	if security == "STARTTLS" {
		if err := client.StartTLS(tlsConfig); err != nil {
			return err
		}
	}
	if err := client.Auth(&providerSMTPAuth{host: host, username: cfg["username"], password: cfg["password"]}); err != nil {
		return err
	}
	if err := client.Mail(from.Address); err != nil {
		return err
	}
	if err := client.Rcpt(to.Address); err != nil {
		return err
	}
	// 中文正文以 quoted-printable 发送，兼容不声明 8BITMIME 的 TLS 邮件中继。
	var body strings.Builder
	encoder := quotedprintable.NewWriter(&body)
	if _, err := encoder.Write([]byte("您的验证码为：" + code + "。验证码 5 分钟内有效，请勿向他人泄露。\r\n")); err != nil {
		return err
	}
	if err := encoder.Close(); err != nil {
		return err
	}
	from.Name = cfg["from-name"]
	message := "From: " + from.String() + "\r\nTo: " + to.String() + "\r\nSubject: " + mime.QEncoding.Encode("UTF-8", "Atlas 邮箱验证码") + "\r\nDate: " + time.Now().Format(time.RFC1123Z) + "\r\nMIME-Version: 1.0\r\nContent-Type: text/plain; charset=UTF-8\r\nContent-Transfer-Encoding: quoted-printable\r\n\r\n" + body.String()
	writer, err := client.Data()
	if err != nil {
		return err
	}
	if _, err := writer.Write([]byte(message)); err != nil {
		return err
	}
	// 只有收到 DATA 的最终接受响应才报告发送成功。
	if err := writer.Close(); err != nil {
		return err
	}
	// SMTP 已接受投递，QUIT 失败不改变已确认的投递结果。
	_ = client.Quit()
	return nil
}

type providerSMTPAuth struct {
	host, username, password string
	step                     int
}

func (a *providerSMTPAuth) Start(server *smtp.ServerInfo) (string, []byte, error) {
	if server.Name != a.host || !server.TLS {
		return "", nil, errors.New("SMTP 不允许在当前连接发送凭据")
	}
	for _, mechanism := range server.Auth {
		if strings.EqualFold(mechanism, "PLAIN") {
			return "PLAIN", []byte("\x00" + a.username + "\x00" + a.password), nil
		}
	}
	for _, mechanism := range server.Auth {
		if strings.EqualFold(mechanism, "LOGIN") {
			a.step = 1
			return "LOGIN", nil, nil
		}
	}
	return "", nil, errors.New("SMTP 服务未提供支持的认证方式")
}

func (a *providerSMTPAuth) Next(_ []byte, more bool) ([]byte, error) {
	if !more {
		return nil, nil
	}
	switch a.step {
	case 1:
		a.step = 2
		return []byte(a.username), nil
	case 2:
		a.step = 0
		return []byte(a.password), nil
	default:
		return nil, errors.New("SMTP 认证挑战不符合预期")
	}
}
