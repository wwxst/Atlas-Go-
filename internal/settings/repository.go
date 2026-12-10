package settings

import (
	"context"
	"errors"
	"fmt"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

type repository struct{ db *gorm.DB }

// load 只读取明确指定的配置键；锁顺序统一按配置键排序，避免交叉更新死锁。
func (r repository) load(ctx context.Context, keys []string, lock bool) (map[string]string, error) {
	var rows []struct{ ConfigKey, ConfigValue string }
	q := r.db.WithContext(ctx).Table("sys_config").Select("config_key", "config_value").Where("config_key IN ?", keys).Order("config_key ASC")
	if lock {
		q = q.Clauses(clause.Locking{Strength: "UPDATE"})
	}
	if err := q.Find(&rows).Error; err != nil {
		return nil, fmt.Errorf("读取系统设置失败：%w", err)
	}
	values := make(map[string]string, len(rows))
	for _, row := range rows {
		values[row.ConfigKey] = row.ConfigValue
	}
	return values, nil
}

// update 不插入缺失配置，写入行数异常必须让 Service 的整个事务回滚。
func (r repository) update(ctx context.Context, key, value string) error {
	result := r.db.WithContext(ctx).Table("sys_config").Where("config_key = ?", key).Update("config_value", value)
	if result.Error != nil {
		return fmt.Errorf("写入系统设置失败：%w", result.Error)
	}
	if result.RowsAffected != 1 {
		return errors.New("系统设置未写入预期记录")
	}
	return nil
}
