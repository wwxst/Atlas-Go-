// Package settings 实现管理端系统配置，不承担认证或外部消息投递。
package settings

import (
	"context"
	"errors"
	"strconv"
	"strings"

	"gorm.io/gorm"

	"github.com/wwxst/Atlas-Go-/internal/platform/apperr"
)

const (
	phoneMaster = "auth.phone.enabled"
	phoneCode   = "auth.phone.code.enabled"
	emailMaster = "auth.email.enabled"
	emailCode   = "auth.email.code.enabled"
)

// Channels 是既有管理端四个布尔开关的响应，不把数据库行直接暴露给 HTTP。
type Channels struct {
	PhoneEnabled     bool `json:"phoneEnabled"`
	PhoneCodeEnabled bool `json:"phoneCodeEnabled"`
	EmailEnabled     bool `json:"emailEnabled"`
	EmailCodeEnabled bool `json:"emailCodeEnabled"`
}

// Service 负责配置业务规则和显式事务边界。
type Service struct{ db *gorm.DB }

// NewService 复用应用已创建的 GORM 连接，不创建额外数据库访问体系。
func NewService(db *gorm.DB) *Service { return &Service{db: db} }

// Channels 每次读取数据库，避免配置缓存延迟或把缺失配置当成关闭。
func (s *Service) Channels(ctx context.Context) (Channels, error) {
	values, err := (repository{db: s.db}).load(ctx, []string{phoneMaster, phoneCode, emailMaster, emailCode}, false)
	if err != nil {
		return Channels{}, err
	}
	return channelsFrom(values)
}

func channelsFrom(values map[string]string) (Channels, error) {
	var out Channels
	for _, field := range []struct {
		key string
		dst *bool
	}{{phoneMaster, &out.PhoneEnabled}, {phoneCode, &out.PhoneCodeEnabled}, {emailMaster, &out.EmailEnabled}, {emailCode, &out.EmailCodeEnabled}} {
		value, err := booleanValue(values, field.key)
		if err != nil {
			return Channels{}, err
		}
		*field.dst = value
	}
	return out, nil
}

func booleanValue(values map[string]string, key string) (bool, error) {
	switch strings.ToLower(strings.TrimSpace(values[key])) {
	case "true":
		return true, nil
	case "false":
		return false, nil
	default:
		return false, errors.New("认证渠道配置缺失或格式错误")
	}
}

// updateChannel 的 channel 只能是 HTTP 边界确认的 phone 或 email。
// 固定顺序锁定两个总开关，保证并发各关闭一个渠道时至少有一个事务被拒绝。
func (s *Service) updateChannel(ctx context.Context, channel string, enabled, codeEnabled bool) error {
	return s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		r := repository{db: tx}
		values, err := r.load(ctx, []string{emailMaster, phoneMaster}, true)
		if err != nil {
			return err
		}
		phoneOn, err := booleanValue(values, phoneMaster)
		if err != nil {
			return err
		}
		emailOn, err := booleanValue(values, emailMaster)
		if err != nil {
			return err
		}
		master, code := phoneMaster, phoneCode
		if channel == "phone" {
			phoneOn = enabled
		} else {
			emailOn = enabled
			master, code = emailMaster, emailCode
		}
		if !phoneOn && !emailOn {
			return apperr.New(400, 40018, "手机号和邮箱不能同时关闭")
		}
		if err := r.update(ctx, master, strconv.FormatBool(enabled)); err != nil {
			return err
		}
		return r.update(ctx, code, strconv.FormatBool(codeEnabled))
	})
}
