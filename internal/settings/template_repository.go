package settings

import (
	"context"
	"fmt"
	"time"

	"gorm.io/gorm"
)

// templateRow 只在持久化层使用；时间由现有数据库默认值/触发器维护，禁止宿主时钟覆盖。
type templateRow struct {
	ID            int64 `gorm:"primaryKey;autoIncrement"`
	Provider      string
	Name          string
	TemplateCode  string
	Kind          string
	Content       string
	VariablesJSON string `gorm:"column:variables_json"`
	ReviewStatus  string
	Enabled       bool
	UpdatedAt     time.Time `gorm:"autoUpdateTime:false"`
}

type templateRepository struct{ db *gorm.DB }

// filtered 使用绑定参数保留旧端 LIKE 通配符语义；动态排序不取自 HTTP 输入。
func (r templateRepository) filtered(ctx context.Context, query templateQuery) *gorm.DB {
	q := r.db.WithContext(ctx).Table("sms_template")
	if query.Keyword != "" {
		pattern := "%" + query.Keyword + "%"
		q = q.Where("(LOWER(name) LIKE LOWER(?) OR LOWER(template_code) LIKE LOWER(?))", pattern, pattern)
	}
	for _, filter := range []struct{ column, value string }{{"provider", query.Provider}, {"kind", query.Kind}, {"review_status", query.ReviewStatus}} {
		if filter.value != "" {
			q = q.Where(filter.column+" = ?", filter.value)
		}
	}
	return q
}

func (r templateRepository) page(ctx context.Context, query templateQuery) (int64, []templateRow, error) {
	var total int64
	if err := r.filtered(ctx, query).Count(&total).Error; err != nil {
		return 0, nil, fmt.Errorf("统计短信模板失败：%w", err)
	}
	rows := make([]templateRow, 0)
	err := r.filtered(ctx, query).Select("id", "provider", "name", "template_code", "kind", "content", "variables_json", "review_status", "enabled", "updated_at").
		Order("updated_at DESC, id DESC").Offset((query.Page - 1) * query.PageSize).Limit(query.PageSize).Find(&rows).Error
	if err != nil {
		return 0, nil, fmt.Errorf("查询短信模板失败：%w", err)
	}
	return total, rows, nil
}

func (r templateRepository) find(ctx context.Context, id int64) (templateRow, error) {
	var row templateRow
	err := r.db.WithContext(ctx).Table("sms_template").Where("id = ?", id).Take(&row).Error
	return row, err
}

func (r templateRepository) insert(ctx context.Context, row *templateRow) error {
	// ID 由 PostgreSQL identity 返回；更新时间交给数据库，不调用 AutoMigrate。
	return r.db.WithContext(ctx).Table("sms_template").Omit("UpdatedAt").Create(row).Error
}

func (r templateRepository) update(ctx context.Context, id int64, row templateRow) (bool, error) {
	result := r.db.WithContext(ctx).Table("sms_template").Where("id = ?", id).Updates(map[string]any{
		"provider": row.Provider, "name": row.Name, "template_code": row.TemplateCode, "kind": row.Kind,
		"content": row.Content, "variables_json": row.VariablesJSON, "review_status": row.ReviewStatus, "enabled": row.Enabled,
	})
	return result.RowsAffected == 1, result.Error
}

func (r templateRepository) delete(ctx context.Context, id int64) (bool, error) {
	// 历史 message_notification 外键的 ON DELETE SET NULL 由数据库原子维护，不删除通知行。
	result := r.db.WithContext(ctx).Exec("DELETE FROM sms_template WHERE id = ?", id)
	return result.RowsAffected == 1, result.Error
}
