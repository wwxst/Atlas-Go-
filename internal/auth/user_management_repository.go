package auth

import (
	"context"
	"time"

	"gorm.io/gorm"
)

// managedUser 只包含管理列表和编辑响应允许读取的列，不加载密码或版本。
type managedUser struct {
	ID                             int64
	UserNo                         string
	Phone, Email, Nickname, Avatar *string
	Status                         int
	CreatedAt, UpdatedAt           time.Time
}

const managedUserColumns = "id, user_no, phone, email, nickname, avatar, status, created_at, updated_at"

type managedUserQuery struct {
	page, size int
	keyword    string
	status     *int
	ascending  bool
}

func (r repository) managedUserFilters(ctx context.Context, query managedUserQuery) *gorm.DB {
	q := r.db.WithContext(ctx).Table("user_account")
	if query.keyword != "" {
		// 参数化保留旧端通配符语义；不把关键词拼到 SQL 中。
		pattern := "%" + query.keyword + "%"
		q = q.Where("(user_no ILIKE ? OR phone LIKE ? OR email ILIKE ? OR nickname ILIKE ?)", pattern, pattern, pattern, pattern)
	}
	if query.status != nil {
		q = q.Where("status = ?", *query.status)
	}
	return q
}

// pageManagedUsers 以固定的时间和主键同向排序；使用 int64 offset 保留 Java 的长整型计算。
func (r repository) pageManagedUsers(ctx context.Context, query managedUserQuery) (int64, []managedUser, error) {
	var total int64
	if err := r.managedUserFilters(ctx, query).Count(&total).Error; err != nil {
		return 0, nil, dep("统计普通用户失败", err)
	}
	offset := int64(query.page-1) * int64(query.size)
	if offset >= total {
		return total, nil, nil
	}
	order := "created_at DESC, id DESC"
	if query.ascending {
		order = "created_at ASC, id ASC"
	}
	var rows []managedUser
	// offset 仅在小于总数时分页。GORM Offset 使用 int；生产 Windows/Linux 架构为 64 位。
	err := r.managedUserFilters(ctx, query).Select(managedUserColumns).Order(order).Offset(int(offset)).Limit(query.size).Find(&rows).Error
	return total, rows, dep("读取普通用户分页失败", err)
}

func (r repository) managedUserByID(ctx context.Context, id int64) (managedUser, error) {
	var row managedUser
	err := r.db.WithContext(ctx).Table("user_account").Select(managedUserColumns).Where("id = ?", id).Take(&row).Error
	return row, dep("读取已更新的普通用户资料失败", err)
}
