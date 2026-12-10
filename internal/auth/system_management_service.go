package auth

import (
	"context"
	"errors"
	"net/http"
	"strconv"

	"gorm.io/gorm"

	"github.com/wwxst/Atlas-Go-/internal/platform/apperr"
)

// systemManagementService 负责管理端系统用户用例；认证仍由既有 Session 和版本校验负责。
type systemManagementService struct {
	accounts repository
	sessions sessionStore
}

type managedSystemView struct {
	ID        int64   `json:"id"`
	Username  string  `json:"username"`
	Nickname  string  `json:"nickname"`
	Avatar    *string `json:"avatar"`
	Status    int     `json:"status"`
	Online    bool    `json:"online"`
	CreatedAt string  `json:"createdAt"`
	UpdatedAt string  `json:"updatedAt"`
}

type managedSystemPage struct {
	Total    int64               `json:"total"`
	Page     int                 `json:"page"`
	PageSize int                 `json:"pageSize"`
	Records  []managedSystemView `json:"records"`
}

func (row managedSystem) view(online bool) managedSystemView {
	result := managedSystemView{
		ID: row.ID, Username: row.Username, Nickname: row.Nickname, Status: row.Status, Online: online,
		CreatedAt: row.CreatedAt.Format(managedUserTimeLayout), UpdatedAt: row.UpdatedAt.Format(managedUserTimeLayout),
	}
	// 保留已关联头像的 URL 契约；这里只展示已有引用，不执行文件操作。
	if row.AvatarFileID != nil {
		url := "/files/" + strconv.FormatInt(*row.AvatarFileID, 10)
		result.Avatar = &url
	}
	return result
}

func (s systemManagementService) page(ctx context.Context, query accountListQuery) (managedSystemPage, error) {
	total, rows, err := s.accounts.pageManagedSystems(ctx, query)
	if err != nil {
		return managedSystemPage{}, err
	}
	ids := make([]int64, 0, len(rows))
	for _, row := range rows {
		if row.Status == 1 {
			ids = append(ids, row.ID)
		}
	}
	online, err := s.sessions.onlineIDs(ctx, System, ids)
	if err != nil {
		return managedSystemPage{}, err
	}
	page := managedSystemPage{Total: total, Page: query.page, PageSize: query.size, Records: make([]managedSystemView, 0, len(rows))}
	for _, row := range rows {
		page.Records = append(page.Records, row.view(online[row.ID]))
	}
	return page, nil
}

var managedSystemNotFound = apperr.New(http.StatusBadRequest, 40000, "系统用户不存在")

func (s systemManagementService) create(ctx context.Context, profile systemAccount, password string) (managedSystemView, error) {
	// bcrypt 不占用数据库事务或写锁；明文只用于计算哈希。
	hashed, err := hashPassword(password)
	if err != nil {
		return managedSystemView{}, err
	}
	profile.Password = hashed
	return s.saveProfile(ctx, 0, profile)
}

// saveProfile 的 id 为 0 时创建；正 ID 只替换用户名和昵称。
// 写入、回读数据库实际值及在线状态属于同一用例，任一步失败都回滚。
func (s systemManagementService) saveProfile(ctx context.Context, id int64, profile systemAccount) (managedSystemView, error) {
	var result managedSystemView
	err := s.accounts.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		r := repository{db: tx}
		var err error
		if id == 0 {
			id, err = r.insertManagedSystem(ctx, profile)
		} else {
			var updated bool
			updated, err = r.updateManagedSystem(ctx, id, map[string]any{"username": profile.Username, "nickname": profile.Nickname}, false)
			// 编辑不写主键；当前表唯一可冲突的编辑字段是用户名。
			if uniqueConflict(err) {
				return apperr.Wrap(err, http.StatusBadRequest, 40000, "用户名已存在")
			}
			if err == nil && !updated {
				return managedSystemNotFound
			}
		}
		if errors.Is(err, errManagedUsernameConflict) {
			return apperr.Wrap(err, http.StatusBadRequest, 40000, "用户名已存在")
		}
		if err != nil {
			return err
		}
		row, err := r.managedSystemByID(ctx, id)
		if err != nil {
			return err
		}
		var online bool
		if row.Status == 1 {
			online, err = s.sessions.isOnline(ctx, System, row.ID)
			if err != nil {
				return err
			}
		}
		result = row.view(online)
		return nil
	})
	return result, dep("保存系统用户资料事务失败", err)
}

func (s systemManagementService) changeStatus(ctx context.Context, id int64, status int) error {
	if id == 1 && status == 0 {
		return apperr.New(http.StatusBadRequest, 40000, "不能停用初始超级管理员")
	}
	// 旧端即使重复提交同一状态，也撤销操作前的所有凭据。
	return s.updateAndRevoke(ctx, id, map[string]any{"status": status})
}

func (s systemManagementService) resetPassword(ctx context.Context, id int64, password string) error {
	hashed, err := hashPassword(password)
	if err != nil {
		return err
	}
	return s.updateAndRevoke(ctx, id, map[string]any{"password": hashed})
}

// updateAndRevoke 单条语句原子写入状态或密码及认证版本；旧 Redis Session 不能再通过版本检查。
func (s systemManagementService) updateAndRevoke(ctx context.Context, id int64, fields map[string]any) error {
	updated, err := s.accounts.updateManagedSystem(ctx, id, fields, true)
	if err != nil {
		return dep("变更系统用户凭据失败", err)
	}
	if !updated {
		return managedSystemNotFound
	}
	return nil
}
