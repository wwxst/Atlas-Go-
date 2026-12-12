package auth

import (
	"context"
	"errors"
	"time"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

// managedSystem 只映射列表和资料回显所需的列，不读取密码或认证版本。
type managedSystem struct {
	ID                   int64
	Username, Nickname   string
	AvatarFileID         *int64
	Status               int
	CreatedAt, UpdatedAt time.Time
}

const managedSystemColumns = "id, username, nickname, avatar_file_id, status, created_at, updated_at"

func (r repository) managedSystemFilters(ctx context.Context, query accountListQuery) *gorm.DB {
	q := r.db.WithContext(ctx).Table("sys_user")
	if query.keyword != "" {
		// 绑定参数保留旧端 LIKE 通配符语义，不把搜索字符串拼到 SQL 中。
		pattern := "%" + query.keyword + "%"
		q = q.Where("(username ILIKE ? OR nickname ILIKE ?)", pattern, pattern)
	}
	if query.status != nil {
		q = q.Where("status = ?", *query.status)
	}
	return q
}

func (r repository) pageManagedSystems(ctx context.Context, query accountListQuery) (int64, []managedSystem, error) {
	var total int64
	if err := r.managedSystemFilters(ctx, query).Count(&total).Error; err != nil {
		return 0, nil, dep("统计系统用户失败", err)
	}
	offset := int64(query.page-1) * int64(query.size)
	if offset >= total {
		return total, nil, nil
	}
	// 未选择时间排序时沿用旧管理端的主键升序，而非普通用户的时间倒序。
	order := "id ASC"
	switch query.order {
	case "asc":
		order = "created_at ASC, id ASC"
	case "desc":
		order = "created_at DESC, id DESC"
	}
	var rows []managedSystem
	err := r.managedSystemFilters(ctx, query).Select(managedSystemColumns).Order(order).Offset(int(offset)).Limit(query.size).Find(&rows).Error
	return total, rows, dep("读取系统用户分页失败", err)
}

func (r repository) managedSystemByID(ctx context.Context, id int64) (managedSystem, error) {
	return r.managedSystemByIDLocked(ctx, id, false)
}

func (r repository) managedSystemByIDLocked(ctx context.Context, id int64, lock bool) (managedSystem, error) {
	var row managedSystem
	query := r.db.WithContext(ctx).Table("sys_user").Select(managedSystemColumns).Where("id = ?", id)
	if lock {
		query = query.Clauses(clause.Locking{Strength: "UPDATE"})
	}
	err := query.Take(&row).Error
	return row, dep("读取已保存的系统用户资料失败", err)
}

// deleteManagedSystem 只删除账号行；头像文件由用例在提交成功后单独清理。
func (r repository) deleteManagedSystem(ctx context.Context, id int64) (bool, error) {
	result := r.db.WithContext(ctx).Table("sys_user").Where("id = ?", id).Delete(&managedSystem{})
	return result.RowsAffected == 1, result.Error
}

var errManagedUsernameConflict = errors.New("系统用户名唯一索引冲突")

func (r repository) insertManagedSystem(ctx context.Context, row systemAccount) (int64, error) {
	// 仅忽略用户名索引冲突；若恢复后的 identity 撞到主键，必须如实报告数据库故障。
	// 版本、主键及时间使用数据库默认值，状态 0 或 1 显式写入。
	result := r.db.WithContext(ctx).Table("sys_user").Select("username", "nickname", "password", "status").
		Clauses(clause.OnConflict{Columns: []clause.Column{{Name: "(LOWER(username))", Raw: true}}, DoNothing: true}).Create(&row)
	if result.Error == nil && result.RowsAffected == 0 {
		return 0, errManagedUsernameConflict
	}
	return row.ID, result.Error
}

// updateManagedSystem 接收用例构造的列。需要撤销凭据时在同一条 UPDATE 中递增版本，
// 不做读后加一，以免并发状态或密码操作丢失一次失效。
func (r repository) updateManagedSystem(ctx context.Context, id int64, fields map[string]any, revoke bool) (bool, error) {
	if revoke {
		fields["auth_version"] = gorm.Expr("auth_version + 1")
	}
	result := r.db.WithContext(ctx).Table("sys_user").Where("id = ?", id).Updates(fields)
	return result.RowsAffected == 1, result.Error
}
