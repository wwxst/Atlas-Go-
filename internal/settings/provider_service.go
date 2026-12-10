package settings

import (
	"context"
	"errors"
	"strconv"
	"strings"

	"gorm.io/gorm"

	"github.com/wwxst/Atlas-Go-/internal/platform/apperr"
	"github.com/wwxst/Atlas-Go-/internal/platform/credential"
)

const (
	smsProviderKey = "auth.sms.provider"
	aliyunPrefix   = "auth.sms.aliyun."
	tencentPrefix  = "auth.sms.tencent."
	smtpPrefix     = "auth.email.smtp."
)

// ProviderService 负责登录服务商配置及密钥保留，不发送短信/邮件，也不验证云端凭据。
// 配置与认证发送端共用既有 sys_config 键和部署加密密钥，不增加缓存。
type ProviderService struct {
	db     *gorm.DB
	cipher credential.Cipher
}

// NewProviderService 显式注入现有数据库和凭据密钥；未配置密钥时仍允许查询普通配置。
func NewProviderService(db *gorm.DB, key string) *ProviderService {
	return &ProviderService{db: db, cipher: credential.Cipher{Key: key}}
}

// LoginSettings 保留旧管理端的登录方式及当前短信服务商字段。
type LoginSettings struct {
	PhoneLoginEnabled bool   `json:"phoneLoginEnabled"`
	EmailLoginEnabled bool   `json:"emailLoginEnabled"`
	SMSProvider       string `json:"smsProvider"`
}

// AliyunSettings 只返回普通配置和密钥填写状态，不暴露明文或密文。
type AliyunSettings struct {
	AccessKeyID               string `json:"accessKeyId"`
	SignName                  string `json:"signName"`
	TemplateCode              string `json:"templateCode"`
	AccessKeySecretConfigured bool   `json:"accessKeySecretConfigured"`
	Configured                bool   `json:"configured"`
}

// TencentSettings 的 configured 表示必填配置已填写，不代表已完成云端投递验收。
type TencentSettings struct {
	SecretID            string `json:"secretId"`
	SDKAppID            string `json:"sdkAppId"`
	SignName            string `json:"signName"`
	TemplateID          string `json:"templateId"`
	Region              string `json:"region"`
	SecretKeyConfigured bool   `json:"secretKeyConfigured"`
	Configured          bool   `json:"configured"`
}

// EmailSettings 不含密码；旧 NONE 配置可以读取以便修正，但不能视为可用。
type EmailSettings struct {
	Host               string `json:"host"`
	Port               int    `json:"port"`
	Username           string `json:"username"`
	FromAddress        string `json:"fromAddress"`
	FromName           string `json:"fromName"`
	Security           string `json:"security"`
	PasswordConfigured bool   `json:"passwordConfigured"`
	Configured         bool   `json:"configured"`
}

func (s *ProviderService) loginSettings(ctx context.Context) (LoginSettings, error) {
	values, err := (repository{db: s.db}).load(ctx, []string{phoneMaster, emailMaster, smsProviderKey}, false)
	if err != nil {
		return LoginSettings{}, err
	}
	phone, err := booleanValue(values, phoneMaster)
	if err != nil {
		return LoginSettings{}, err
	}
	email, err := booleanValue(values, emailMaster)
	if err != nil {
		return LoginSettings{}, err
	}
	if !validSMSProvider(values[smsProviderKey]) {
		return LoginSettings{}, errors.New("短信服务商配置缺失或格式错误")
	}
	return LoginSettings{phone, email, values[smsProviderKey]}, nil
}

// updateLoginSettings 与单渠道接口使用同一总开关锁顺序，然后才锁服务商行。
// 保留验证码开关；可覆盖旧非法总开关值，但不能补种缺失行。
func (s *ProviderService) updateLoginSettings(ctx context.Context, input LoginSettings) (LoginSettings, error) {
	err := s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		r := repository{db: tx}
		if _, err := loadProviderValues(ctx, r, []string{emailMaster, phoneMaster}, true); err != nil {
			return err
		}
		if _, err := loadProviderValues(ctx, r, []string{smsProviderKey}, true); err != nil {
			return err
		}
		if !input.PhoneLoginEnabled && !input.EmailLoginEnabled {
			return apperr.New(400, 40018, "手机号和邮箱不能同时关闭")
		}
		for _, field := range []struct{ key, value string }{
			{emailMaster, strconv.FormatBool(input.EmailLoginEnabled)},
			{phoneMaster, strconv.FormatBool(input.PhoneLoginEnabled)},
			{smsProviderKey, input.SMSProvider},
		} {
			if err := r.update(ctx, field.key, field.value); err != nil {
				return err
			}
		}
		return nil
	})
	return input, err
}

func validSMSProvider(value string) bool { return value == "aliyun" || value == "tencent" }

func validTencentRegion(value string) bool {
	switch value {
	case "ap-guangzhou", "ap-shanghai", "ap-beijing", "ap-chengdu", "ap-hongkong", "ap-singapore":
		return true
	default:
		return false
	}
}

// providerKeys 仅展开本模块固定字段，不接受 HTTP 输入作为 SQL 配置键。
func providerKeys(prefix string, fields ...string) []string {
	keys := make([]string, len(fields))
	for i, field := range fields {
		keys[i] = prefix + field
	}
	return keys
}

func aliyunKeys() []string {
	return providerKeys(aliyunPrefix, "access-key-id", "access-key-secret", "sign-name", "login-template-code")
}

func tencentKeys() []string {
	return providerKeys(tencentPrefix, "secret-id", "secret-key", "sdk-app-id", "sign-name", "login-template-id", "region")
}

func smtpKeys() []string {
	return providerKeys(smtpPrefix, "host", "port", "username", "password", "from-address", "from-name", "security")
}

// loadProviderValues 区分空白种子值与缺失行；空白可表示未配置，缺行是服务器故障。
func loadProviderValues(ctx context.Context, r repository, keys []string, lock bool) (map[string]string, error) {
	values, err := r.load(ctx, keys, lock)
	if err != nil {
		return nil, err
	}
	for _, key := range keys {
		if _, ok := values[key]; !ok {
			return nil, errors.New("登录服务商配置记录缺失")
		}
	}
	return values, nil
}

// saveProvider 仅复用三个凭据表单共同的原子保存规则，不隐藏 Repository 事务。
// keys/secretKey/fields 由本模块固定调用方提供；secret 是未经 trim 的候选密码。
// 空白保留锁内当前密文；非空重新加密，任何写入失败都回滚全部字段。
func (s *ProviderService) saveProvider(ctx context.Context, keys []string, secretKey, secret string, fields map[string]string) (map[string]string, error) {
	var saved map[string]string
	err := s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		r := repository{db: tx}
		values, err := loadProviderValues(ctx, r, keys, true)
		if err != nil {
			return err
		}
		encrypted := values[secretKey]
		if strings.TrimSpace(secret) != "" {
			encrypted, err = s.cipher.Encrypt(secret)
			if err != nil {
				return err
			}
		}
		if strings.TrimSpace(encrypted) == "" {
			return apperr.New(400, 40000, "首次配置必须填写服务商密钥或 SMTP 密码")
		}
		for _, key := range keys {
			value := fields[key]
			if key == secretKey {
				value = encrypted
			}
			if err := r.update(ctx, key, value); err != nil {
				return err
			}
			values[key] = value
		}
		saved = values
		return nil
	})
	return saved, err
}

func (s *ProviderService) aliyunSettings(ctx context.Context) (AliyunSettings, error) {
	v, err := loadProviderValues(ctx, repository{db: s.db}, aliyunKeys(), false)
	if err != nil {
		return AliyunSettings{}, err
	}
	return aliyunFrom(v), nil
}

func aliyunFrom(v map[string]string) AliyunSettings {
	out := AliyunSettings{AccessKeyID: v[aliyunPrefix+"access-key-id"], SignName: v[aliyunPrefix+"sign-name"], TemplateCode: v[aliyunPrefix+"login-template-code"], AccessKeySecretConfigured: filled(v[aliyunPrefix+"access-key-secret"])}
	out.Configured = out.AccessKeySecretConfigured && filled(out.AccessKeyID, out.SignName, out.TemplateCode)
	return out
}

func (s *ProviderService) updateAliyun(ctx context.Context, input aliyunUpdate) (AliyunSettings, error) {
	v, err := s.saveProvider(ctx, aliyunKeys(), aliyunPrefix+"access-key-secret", *input.AccessKeySecret, map[string]string{
		aliyunPrefix + "access-key-id": strings.TrimSpace(input.AccessKeyID), aliyunPrefix + "sign-name": strings.TrimSpace(input.SignName), aliyunPrefix + "login-template-code": strings.TrimSpace(input.TemplateCode),
	})
	if err != nil {
		return AliyunSettings{}, err
	}
	return aliyunFrom(v), nil
}

func (s *ProviderService) tencentSettings(ctx context.Context) (TencentSettings, error) {
	v, err := loadProviderValues(ctx, repository{db: s.db}, tencentKeys(), false)
	if err != nil {
		return TencentSettings{}, err
	}
	return tencentFrom(v), nil
}

func tencentFrom(v map[string]string) TencentSettings {
	out := TencentSettings{SecretID: v[tencentPrefix+"secret-id"], SDKAppID: v[tencentPrefix+"sdk-app-id"], SignName: v[tencentPrefix+"sign-name"], TemplateID: v[tencentPrefix+"login-template-id"], Region: v[tencentPrefix+"region"], SecretKeyConfigured: filled(v[tencentPrefix+"secret-key"])}
	out.Configured = out.SecretKeyConfigured && filled(out.SecretID, out.SDKAppID, out.SignName, out.TemplateID) && validTencentRegion(out.Region)
	return out
}

func (s *ProviderService) updateTencent(ctx context.Context, input tencentUpdate) (TencentSettings, error) {
	v, err := s.saveProvider(ctx, tencentKeys(), tencentPrefix+"secret-key", *input.SecretKey, map[string]string{
		tencentPrefix + "secret-id": strings.TrimSpace(input.SecretID), tencentPrefix + "sdk-app-id": strings.TrimSpace(input.SDKAppID), tencentPrefix + "sign-name": strings.TrimSpace(input.SignName), tencentPrefix + "login-template-id": strings.TrimSpace(input.TemplateID), tencentPrefix + "region": input.Region,
	})
	if err != nil {
		return TencentSettings{}, err
	}
	return tencentFrom(v), nil
}

func (s *ProviderService) emailSettings(ctx context.Context) (EmailSettings, error) {
	v, err := loadProviderValues(ctx, repository{db: s.db}, smtpKeys(), false)
	if err != nil {
		return EmailSettings{}, err
	}
	return emailFrom(v)
}

func emailFrom(v map[string]string) (EmailSettings, error) {
	port, err := strconv.Atoi(v[smtpPrefix+"port"])
	if err != nil {
		return EmailSettings{}, errors.New("SMTP 端口配置格式错误")
	}
	out := EmailSettings{Host: v[smtpPrefix+"host"], Port: port, Username: v[smtpPrefix+"username"], FromAddress: v[smtpPrefix+"from-address"], FromName: v[smtpPrefix+"from-name"], Security: v[smtpPrefix+"security"], PasswordConfigured: filled(v[smtpPrefix+"password"])}
	out.Configured = out.PasswordConfigured && filled(out.Host, out.Username, out.FromAddress, out.FromName) && port >= 1 && port <= 65535 && (out.Security == "SSL" || out.Security == "STARTTLS")
	return out, nil
}

func (s *ProviderService) updateEmail(ctx context.Context, input emailUpdate) (EmailSettings, error) {
	v, err := s.saveProvider(ctx, smtpKeys(), smtpPrefix+"password", *input.Password, map[string]string{
		smtpPrefix + "host": strings.TrimSpace(input.Host), smtpPrefix + "port": strconv.Itoa(input.Port), smtpPrefix + "username": strings.TrimSpace(input.Username), smtpPrefix + "from-address": strings.TrimSpace(input.FromAddress), smtpPrefix + "from-name": strings.TrimSpace(input.FromName), smtpPrefix + "security": input.Security,
	})
	if err != nil {
		return EmailSettings{}, err
	}
	return emailFrom(v)
}

func filled(values ...string) bool {
	for _, value := range values {
		if strings.TrimSpace(value) == "" {
			return false
		}
	}
	return true
}
