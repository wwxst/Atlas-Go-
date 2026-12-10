package auth

import (
	"context"
	"crypto/hmac"
	"crypto/sha1"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/wwxst/Atlas-Go-/internal/platform/credential"
)

// providerSender 从数据库快照读取真实发送配置，不向第三方转发请求或允许重定向。
type providerSender struct {
	accounts  repository
	cipher    credential.Cipher
	http      *http.Client
	smtpRoots *x509.CertPool // 默认系统根证书；隔离测试使用本地 CA。
}

func newProviderSender(r repository, key string) providerSender {
	return providerSender{accounts: r, cipher: credential.Cipher{Key: key}, http: &http.Client{
		Timeout:       5 * time.Second,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}}
}

func (s providerSender) send(ctx context.Context, c contact, code string) error {
	if c.kind == email {
		return s.sendEmail(ctx, c.value, code)
	}
	values, err := s.accounts.settings(ctx, []string{"auth.sms.provider"})
	if err != nil {
		return dep("读取短信服务商配置失败", err)
	}
	switch values["auth.sms.provider"] {
	case "aliyun":
		return s.sendAliyun(ctx, c.value, code)
	case "tencent":
		return s.sendTencent(ctx, c.value, code)
	default:
		return errors.New("短信服务商未配置或未知")
	}
}

func (s providerSender) sendEmail(ctx context.Context, target, code string) error {
	cfg, err := s.providerSettings(ctx, "auth.email.smtp.", "password", "host", "port", "username", "from-address", "from-name", "security")
	if err != nil {
		return err
	}
	return dep("SMTP 邮件发送失败", deliverSMTP(ctx, cfg, target, code, s.smtpRoots))
}

// providerSettings 读取既有 sys_config 键，返回所需字段及已解密的单个发送密钥。
func (s providerSender) providerSettings(ctx context.Context, prefix, encrypted string, keys ...string) (map[string]string, error) {
	query := make([]string, 0, len(keys)+1)
	for _, k := range keys {
		query = append(query, prefix+k)
	}
	query = append(query, prefix+encrypted)
	values, err := s.accounts.settings(ctx, query)
	if err != nil {
		return nil, dep("读取验证码发送配置失败", err)
	}
	out := make(map[string]string, len(values))
	for k, v := range values {
		if strings.TrimSpace(v) == "" {
			return nil, errors.New("验证码发送配置不完整")
		}
		out[strings.TrimPrefix(k, prefix)] = v
	}
	out[encrypted], err = s.cipher.Decrypt(out[encrypted])
	if err != nil {
		return nil, err
	}
	return out, nil
}

func aliyunEncode(s string) string          { return strings.ReplaceAll(url.QueryEscape(s), "+", "%20") }
func aliyunValues(values url.Values) string { return strings.ReplaceAll(values.Encode(), "+", "%20") }

// sendAliyun 发送固定 SendSms RPC。HMAC-SHA1 用于匹配服务商的 RPC 签名协议，不用于密码。
func (s providerSender) sendAliyun(ctx context.Context, phoneNumber, code string) error {
	cfg, err := s.providerSettings(ctx, "auth.sms.aliyun.", "access-key-secret", "access-key-id", "sign-name", "login-template-code")
	if err != nil {
		return err
	}
	params := url.Values{
		"AccessKeyId": {cfg["access-key-id"]}, "Action": {"SendSms"}, "Format": {"JSON"}, "PhoneNumbers": {phoneNumber},
		"RegionId": {"cn-hangzhou"}, "SignatureMethod": {"HMAC-SHA1"}, "SignatureNonce": {sessionID()}, "SignatureVersion": {"1.0"},
		"Timestamp": {time.Now().UTC().Format("2006-01-02T15:04:05Z")}, "Version": {"2017-05-25"},
		"SignName": {cfg["sign-name"]}, "TemplateCode": {cfg["login-template-code"]}, "TemplateParam": {`{"code":"` + code + `"}`},
	}
	mac := hmac.New(sha1.New, []byte(cfg["access-key-secret"]+"&"))
	_, _ = mac.Write([]byte("POST&%2F&" + aliyunEncode(aliyunValues(params))))
	params.Set("Signature", base64.StdEncoding.EncodeToString(mac.Sum(nil)))
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, "https://dysmsapi.aliyuncs.com/", strings.NewReader(aliyunValues(params)))
	if err != nil {
		return dep("构造阿里云短信请求失败", err)
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded;charset=utf-8")
	var result struct{ Code string }
	if err := s.decodeProviderResponse(req, &result); err != nil {
		return dep("阿里云短信请求失败", err)
	}
	if result.Code != "OK" {
		return errors.New("阿里云未接受短信请求")
	}
	return nil
}

func hmac256(key []byte, value string) []byte {
	m := hmac.New(sha256.New, key)
	_, _ = m.Write([]byte(value))
	return m.Sum(nil)
}

// sendTencent 按 TC3 规范对固定域名和实际请求体签名，只接受服务商确认的单条投递。
func (s providerSender) sendTencent(ctx context.Context, phoneNumber, code string) error {
	cfg, err := s.providerSettings(ctx, "auth.sms.tencent.", "secret-key", "secret-id", "sdk-app-id", "sign-name", "login-template-id", "region")
	if err != nil {
		return err
	}
	switch cfg["region"] {
	case "ap-guangzhou", "ap-shanghai", "ap-beijing", "ap-chengdu", "ap-hongkong", "ap-singapore":
	default:
		return errors.New("腾讯云短信地域配置不支持")
	}
	body, err := json.Marshal(map[string]any{"PhoneNumberSet": []string{"+86" + phoneNumber}, "SmsSdkAppId": cfg["sdk-app-id"], "SignName": cfg["sign-name"], "TemplateId": cfg["login-template-id"], "TemplateParamSet": []string{code}})
	if err != nil {
		return dep("编码腾讯云短信请求失败", err)
	}
	const host = "sms.tencentcloudapi.com"
	const contentType = "application/json; charset=utf-8"
	const headers = "content-type;host"
	now := time.Now().UTC()
	timestamp := strconv.FormatInt(now.Unix(), 10)
	day := now.Format("2006-01-02")
	scope := day + "/sms/tc3_request"
	canonical := "POST\n/\n\ncontent-type:" + contentType + "\nhost:" + host + "\n\n" + headers + "\n" + digest(string(body))
	toSign := "TC3-HMAC-SHA256\n" + timestamp + "\n" + scope + "\n" + digest(canonical)
	key := hmac256(hmac256(hmac256([]byte("TC3"+cfg["secret-key"]), day), "sms"), "tc3_request")
	signature := hex.EncodeToString(hmac256(key, toSign))
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, "https://"+host+"/", strings.NewReader(string(body)))
	if err != nil {
		return dep("构造腾讯云短信请求失败", err)
	}
	req.Header.Set("Authorization", "TC3-HMAC-SHA256 Credential="+cfg["secret-id"]+"/"+scope+", SignedHeaders="+headers+", Signature="+signature)
	req.Header.Set("Content-Type", contentType)
	req.Header.Set("X-TC-Action", "SendSms")
	req.Header.Set("X-TC-Version", "2021-01-11")
	req.Header.Set("X-TC-Timestamp", timestamp)
	req.Header.Set("X-TC-Region", cfg["region"])
	var result struct {
		Response struct {
			Error         *json.RawMessage
			SendStatusSet []struct{ Code string }
		}
	}
	if err := s.decodeProviderResponse(req, &result); err != nil {
		return dep("腾讯云短信请求失败", err)
	}
	if result.Response.Error != nil || len(result.Response.SendStatusSet) != 1 || result.Response.SendStatusSet[0].Code != "Ok" {
		return errors.New("腾讯云未接受短信请求")
	}
	return nil
}

func (s providerSender) decodeProviderResponse(req *http.Request, dst any) error {
	response, err := s.http.Do(req)
	if err != nil {
		return err
	}
	defer func() { _ = response.Body.Close() }()
	if response.StatusCode != http.StatusOK {
		return errors.New("短信服务 HTTP 状态异常")
	}
	return json.NewDecoder(io.LimitReader(response.Body, 64<<10)).Decode(dst)
}
