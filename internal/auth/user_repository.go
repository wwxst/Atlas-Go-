package auth

import (
	"context"
	"errors"
	"regexp"
	"strings"
	"unicode"
	"unicode/utf8"

	"gorm.io/gorm/clause"

	"github.com/wwxst/Atlas-Go-/internal/platform/apperr"
)

type contact struct{ kind, value string }

const phone = "PHONE"
const email = "EMAIL"

var phoneFormat = regexp.MustCompile(`^1[0-9]{10}$`)
var emailFormat = regexp.MustCompile(`^[^@\s]+@[^@\s]+\.[^@\s]+$`)
var codeFormat = regexp.MustCompile(`^[0-9]{6}$`)

// normalizeContact 在请求边界使用相同的规范化值查询数据库、判断归属和生成 Redis key。
func normalizeContact(kind, value string) (contact, error) {
	value = strings.TrimSpace(value)
	switch kind {
	case phone:
		if !phoneFormat.MatchString(value) {
			return contact{}, apperr.New(400, 40000, "手机号格式不正确")
		}
	case email:
		value = strings.ToLower(value)
		if utf8.RuneCountInString(value) > 100 || !emailFormat.MatchString(value) || strings.ContainsFunc(value, unicode.IsControl) {
			return contact{}, apperr.New(400, 40000, "邮箱格式不正确")
		}
	default:
		return contact{}, badRequest
	}
	return contact{kind: kind, value: value}, nil
}

func (c contact) column() string {
	if c.kind == phone {
		return "phone"
	}
	return "email"
}

func (c contact) belongsTo(a userAccount) bool {
	stored := a.Email
	if c.kind == phone {
		stored = a.Phone
	}
	return stored != nil && *stored == c.value
}

func (r repository) findUser(ctx context.Context, c contact, lock bool) (userAccount, error) {
	var row userAccount
	q := r.db.WithContext(ctx).Table("user_account").Select("id", "phone", "email", "password", "status", "password_version").Where(clause.Eq{Column: c.column(), Value: c.value})
	if lock {
		q = q.Clauses(clause.Locking{Strength: "UPDATE"})
	}
	err := q.Take(&row).Error
	return row, err
}

func (r repository) lockUser(ctx context.Context, id int64) (userAccount, error) {
	var row userAccount
	err := r.db.WithContext(ctx).Table("user_account").Select("id", "phone", "email", "status", "password_version").Where("id = ?", id).Clauses(clause.Locking{Strength: "UPDATE"}).Take(&row).Error
	return row, err
}

// insertUser 只对展示号码冲突执行重试。联系方式冲突由 PostgreSQL 唯一约束保护。
func (r repository) insertUser(ctx context.Context, a userAccount) (bool, error) {
	result := r.db.WithContext(ctx).Table("user_account").Select("id", "user_no", "phone", "email", "password").Clauses(clause.OnConflict{Columns: []clause.Column{{Name: "user_no"}}, DoNothing: true}).Create(&a)
	return result.RowsAffected == 1, result.Error
}

// uniqueConflict 只识别 PostgreSQL 的标准唯一性冲突 SQLSTATE，不直接依赖驱动的连接或查询 API。
func uniqueConflict(err error) bool {
	var state interface{ SQLState() string }
	return errors.As(err, &state) && state.SQLState() == "23505"
}

// updateUser 只接收内部构建的已知列；时间戳交给数据库触发器。
func (r repository) updateUser(ctx context.Context, id int64, fields map[string]any) (bool, error) {
	result := r.db.WithContext(ctx).Table("user_account").Where("id = ?", id).Updates(fields)
	return result.RowsAffected == 1, result.Error
}

func (r repository) settings(ctx context.Context, keys []string) (map[string]string, error) {
	var rows []struct{ ConfigKey, ConfigValue string }
	if err := r.db.WithContext(ctx).Table("sys_config").Select("config_key", "config_value").Where("config_key IN ?", keys).Find(&rows).Error; err != nil {
		return nil, err
	}
	if len(rows) != len(keys) {
		return nil, errors.New("系统配置不完整")
	}
	values := make(map[string]string, len(rows))
	for _, row := range rows {
		values[row.ConfigKey] = row.ConfigValue
	}
	return values, nil
}

func (r repository) channels(ctx context.Context) (map[string]bool, error) {
	vals, err := r.settings(ctx, []string{"auth.phone.enabled", "auth.phone.code.enabled", "auth.email.enabled", "auth.email.code.enabled"})
	if err != nil {
		return nil, err
	}
	out := make(map[string]bool, len(vals))
	for k, v := range vals {
		switch strings.ToLower(strings.TrimSpace(v)) {
		case "true":
			out[k] = true
		case "false":
			out[k] = false
		default:
			return nil, errors.New("渠道开关不是布尔值")
		}
	}
	return out, nil
}
