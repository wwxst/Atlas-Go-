package auth

import (
	"context"
	"net/http"
	"strconv"

	"gorm.io/gorm"

	"github.com/wwxst/Atlas-Go-/internal/platform/apperr"
)

// userManagementService 负责普通用户资料、状态及对应的凭据失效。
type userManagementService struct {
	accounts repository
	sessions sessionStore
}

type managedUserView struct {
	ID        string  `json:"id"`
	UserNo    string  `json:"userNo"`
	Phone     *string `json:"phone"`
	Email     *string `json:"email"`
	Nickname  *string `json:"nickname"`
	Avatar    *string `json:"avatar"`
	Status    int     `json:"status"`
	Online    bool    `json:"online"`
	CreatedAt string  `json:"createdAt"`
	UpdatedAt string  `json:"updatedAt"`
}

type managedUserPage struct {
	Total    int64             `json:"total"`
	Page     int               `json:"page"`
	PageSize int               `json:"pageSize"`
	Records  []managedUserView `json:"records"`
}

const managedUserTimeLayout = "2006-01-02T15:04:05.999999999"

func (row managedUser) view(online bool) managedUserView {
	// 账号 ID 不经过浮点数；UTC 时间沿用旧 LocalDateTime 响应，无时区后缀。
	return managedUserView{
		ID: strconv.FormatInt(row.ID, 10), UserNo: row.UserNo, Phone: row.Phone, Email: row.Email,
		Nickname: row.Nickname, Avatar: row.Avatar, Status: row.Status, Online: online,
		CreatedAt: row.CreatedAt.Format(managedUserTimeLayout), UpdatedAt: row.UpdatedAt.Format(managedUserTimeLayout),
	}
}

func (s userManagementService) page(ctx context.Context, query managedUserQuery) (managedUserPage, error) {
	total, rows, err := s.accounts.pageManagedUsers(ctx, query)
	if err != nil {
		return managedUserPage{}, err
	}
	ids := make([]int64, 0, len(rows))
	for _, row := range rows {
		if row.Status == 1 {
			ids = append(ids, row.ID)
		}
	}
	online, err := s.sessions.onlineIDs(ctx, User, ids)
	if err != nil {
		return managedUserPage{}, err
	}
	page := managedUserPage{Total: total, Page: query.page, PageSize: query.size, Records: make([]managedUserView, 0, len(rows))}
	for _, row := range rows {
		page.Records = append(page.Records, row.view(online[row.ID]))
	}
	return page, nil
}

type managedUserEdit struct {
	nickname     string
	phone, email *string
}

// edit 事务内完整替换管理端允许的三个字段；唯一性由已有约束兜底。
// 重读实际持久化值；和旧端一致，响应的在线查询失败时同样回滚，不返回伪成功。
func (s userManagementService) edit(ctx context.Context, id int64, input managedUserEdit) (managedUserView, error) {
	var result managedUserView
	err := s.accounts.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		r := repository{db: tx}
		updated, err := r.updateUser(ctx, id, map[string]any{"nickname": input.nickname, "phone": input.phone, "email": input.email})
		if uniqueConflict(err) {
			return apperr.Wrap(err, http.StatusBadRequest, 40017, "该手机号或邮箱已被绑定")
		}
		if err != nil {
			return dep("更新普通用户资料失败", err)
		}
		if !updated {
			return apperr.New(http.StatusBadRequest, 40000, "用户不存在")
		}
		row, err := r.managedUserByID(ctx, id)
		if err != nil {
			return err
		}
		var online bool
		if row.Status == 1 {
			online, err = s.sessions.isOnline(ctx, User, row.ID)
			if err != nil {
				return err
			}
		}
		result = row.view(online)
		return nil
	})
	// 提交阶段的驱动报错也可能包含资料字段；保留错误链供 HTTP 映射，不直接记录原文。
	return result, dep("保存普通用户资料事务失败", err)
}

// changeStatus 沿用旧端的状态写入语义。状态和凭据版本同一次更新提交，避免启用后旧会话复活。
func (s userManagementService) changeStatus(ctx context.Context, id int64, status int) error {
	updated, err := s.accounts.updateUser(ctx, id, map[string]any{
		"status": status, "password_version": gorm.Expr("password_version + 1"),
	})
	if err != nil {
		return dep("更新普通用户状态失败", err)
	}
	if !updated {
		return apperr.New(http.StatusBadRequest, 40000, "用户不存在")
	}
	return nil
}
