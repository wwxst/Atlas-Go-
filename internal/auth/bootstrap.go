package auth

import (
	"context"
	"errors"
	"strings"
	"unicode/utf8"

	"golang.org/x/crypto/bcrypt"
	"gorm.io/gorm"
)

// BootstrapAdmin 创建新库的一号系统管理员。已有数据、错误序列和不合法凭据均拒绝，
// 不提供 HTTP 入口，不用它更改已有账号。事务由此入口显式控制。
func BootstrapAdmin(ctx context.Context, db *gorm.DB, username, nickname, password string) error {
	if strings.TrimSpace(username) != username || username == "" || utf8.RuneCountInString(username) > 20 || strings.TrimSpace(nickname) == "" || utf8.RuneCountInString(nickname) > 30 || strings.TrimSpace(password) == "" || !utf8.ValidString(password) || utf8.RuneCountInString(password) < 8 || utf8.RuneCountInString(password) > 24 || len(password) > 72 {
		return errors.New("管理员账号、昵称或密码不符合长度和格式要求")
	}
	hash, err := bcrypt.GenerateFromPassword([]byte(password), bcrypt.DefaultCost)
	if err != nil {
		return dep("生成管理员密码哈希失败", err)
	}
	return dep("初始化管理员失败（确认已执行 Goose 且系统账号表为空、身份序列待分配 ID 1）", db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		return (repository{db: tx}).bootstrapSystem(ctx, username, nickname, string(hash))
	}))
}
