package auth

import (
	"context"
	"errors"
	"time"

	"gorm.io/gorm"
)

// systemAccount 映射既有表，认证只查询当前用例需要的列。
type systemAccount struct {
	ID                           int64
	Username, Nickname, Password string
	Status                       int
	AuthVersion                  int64
}

// userAccount 的普通用户主键只在数据库内是数字，对外响应另行映射。
type userAccount struct {
	ID                                       int64
	UserNo                                   string
	Password, Phone, Email, Nickname, Avatar *string
	Status                                   int
	PasswordVersion                          int64
	CreatedAt                                time.Time `gorm:"autoCreateTime:false"` // 由数据库 UTC 会话填充，不能使用应用主机的本地时钟。
}

type repository struct{ db *gorm.DB }

func (r repository) findSystem(ctx context.Context, username string) (systemAccount, error) {
	var row systemAccount
	err := r.db.WithContext(ctx).Table("sys_user").Select("id", "password", "status", "auth_version").Where("LOWER(username) = LOWER(?)", username).Take(&row).Error
	return row, err
}

func (r repository) currentSystem(ctx context.Context, id int64) (systemAccount, error) {
	var row systemAccount
	err := r.db.WithContext(ctx).Table("sys_user").Select("id", "username", "nickname", "status", "auth_version").Where("id = ?", id).Take(&row).Error
	return row, err
}

func (r repository) currentUser(ctx context.Context, id int64) (userAccount, error) {
	var row userAccount
	err := r.db.WithContext(ctx).Table("user_account").Select("id", "user_no", "phone", "email", "nickname", "avatar", "status", "password_version", "created_at").Where("id = ?", id).Take(&row).Error
	return row, err
}

// bootstrapSystem 在 Service 的事务中锁定空账号表，防止两个初始化同时成功。
// 使用数据库现有身份序列，不给已有账号覆盖密码，也不擅自重设序列。
func (r repository) bootstrapSystem(ctx context.Context, username, nickname, hashed string) error {
	db := r.db.WithContext(ctx)
	if err := db.Exec("LOCK TABLE sys_user IN SHARE ROW EXCLUSIVE MODE").Error; err != nil {
		return err
	}
	var count int64
	if err := db.Table("sys_user").Count(&count).Error; err != nil {
		return err
	}
	if count != 0 {
		return errors.New("系统账号表非空，不允许初始化")
	}
	// 已合并的空库迁移创建这个身份序列；先核对状态避免失败路径仍调用 nextval。
	var sequence struct {
		LastValue int64
		IsCalled  bool
	}
	if err := db.Raw("SELECT last_value, is_called FROM public.sys_user_id_seq").Scan(&sequence).Error; err != nil {
		return err
	}
	if sequence.IsCalled || sequence.LastValue != 1 {
		return errors.New("身份序列未处于初始状态")
	}
	row := systemAccount{Username: username, Nickname: nickname, Password: hashed}
	if err := db.Table("sys_user").Select("username", "nickname", "password").Create(&row).Error; err != nil {
		return err
	}
	if row.ID != 1 {
		return errors.New("初始账号未分配到 ID 1，已取消写入；请核对空库及身份序列")
	}
	return nil
}
