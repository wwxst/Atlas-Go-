package auth

import (
	"context"
	"errors"

	"golang.org/x/crypto/bcrypt"
	"gorm.io/gorm"

	"github.com/wwxst/Atlas-Go-/internal/platform/apperr"
)

// loginUser 支持密码或验证码二选一，渠道总开关同时约束两种方式。
func (s *Service) loginUser(ctx context.Context, ip string, c contact, password, code string) (TokenPair, error) {
	if err := s.login.limit(ctx, ip, "USER:"+c.kind+":"+c.value); err != nil {
		return TokenPair{}, err
	}
	channels, err := s.accounts.channels(ctx)
	if err != nil {
		return TokenPair{}, dep("查询认证渠道配置失败", err)
	}
	if err := channelAvailable(channels, c, false); err != nil {
		return TokenPair{}, err
	}
	var a userAccount
	if password == "" {
		// 在消费验证码前锁定当前联系方式所属账号，避免与换绑或管理端改号交错。
		err = s.accounts.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
			var lookupErr error
			a, lookupErr = userForLogin(ctx, repository{db: tx}, c, true)
			if lookupErr != nil {
				return lookupErr
			}
			if err := channelAvailable(channels, c, true); err != nil {
				return err
			}
			return s.codes.consume(ctx, loginScene, c, a.ID, code)
		})
		if err != nil {
			return TokenPair{}, userTxError("校验登录验证码失败", err)
		}
	} else {
		a, err = userForLogin(ctx, s.accounts, c, false)
		if err != nil {
			return TokenPair{}, err
		}
		if a.Password == nil {
			return TokenPair{}, invalidCredentials
		}
		if err := s.login.matches(password, *a.Password); err != nil {
			return TokenPair{}, err
		}
	}
	return s.createSession(ctx, User, a.ID, a.PasswordVersion)
}

func userForLogin(ctx context.Context, r repository, c contact, lock bool) (userAccount, error) {
	a, err := r.findUser(ctx, c, lock)
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return userAccount{}, invalidCredentials
	}
	if err != nil {
		return userAccount{}, dep("查询普通用户失败", err)
	}
	if a.Status != 1 {
		return userAccount{}, userDisabled
	}
	return a, nil
}

// registerUser 校验资格并一次性消费注册验证码。在数据库提交前创建会话；Redis 故障会回滚账号写入。
// 数据库提交失败时不会将 Token 返回，残留会话也无法在未提交的账号上通过鉴权。
func (s *Service) registerUser(ctx context.Context, c contact, code, password string) (TokenPair, error) {
	if err := s.checkChannel(ctx, c, true); err != nil {
		return TokenPair{}, err
	}
	_, err := s.accounts.findUser(ctx, c, false)
	if err == nil {
		return TokenPair{}, registered
	}
	if !errors.Is(err, gorm.ErrRecordNotFound) {
		return TokenPair{}, dep("查询注册目标失败", err)
	}
	if err := s.codes.consume(ctx, registerScene, c, 0, code); err != nil {
		return TokenPair{}, err
	}
	var a userAccount
	if c.kind == phone {
		a.Phone = &c.value
	} else {
		a.Email = &c.value
	}
	if password != "" {
		hash, err := hashPassword(password)
		if err != nil {
			return TokenPair{}, err
		}
		a.Password = &hash
	}
	a.ID, err = s.ids.next(ctx)
	if err != nil {
		return TokenPair{}, err
	}
	var pair TokenPair
	err = s.accounts.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		r := repository{db: tx}
		for range 5 {
			number, err := randomSixDigits()
			if err != nil {
				return err
			}
			a.UserNo = number
			inserted, err := r.insertUser(ctx, a)
			if err != nil {
				return dep("写入注册账号失败", err)
			}
			if inserted {
				pair, err = s.createSession(ctx, User, a.ID, 0)
				return err
			}
		}
		return errors.New("无法分配唯一用户号码")
	})
	if err != nil {
		// 事务回滚后再确认联系方式冲突；Snowflake 主键冲突不能冒充已注册。
		if uniqueConflict(err) {
			if _, findErr := s.accounts.findUser(ctx, c, false); findErr == nil {
				return TokenPair{}, registered
			}
		}
		return TokenPair{}, userTxError("提交注册失败", err)
	}
	return pair, nil
}

func hashPassword(password string) (string, error) {
	hash, err := bcrypt.GenerateFromPassword([]byte(password), bcrypt.DefaultCost)
	return string(hash), dep("生成密码哈希失败", err)
}

func userTxError(operation string, err error) error {
	var appErr *apperr.Error
	if errors.As(err, &appErr) {
		return err
	}
	return dep(operation, err)
}

// resetUserPassword 在同一行锁内核对联系方式归属、消费验证码并更新密码版本。
// 已登录用例以 p 约束实际账号及版本，匿名找回用例允许重置已停用账号但不会使之重新启用。
func (s *Service) resetUserPassword(ctx context.Context, p *identity, c contact, code, password string) error {
	if err := s.checkChannel(ctx, c, true); err != nil {
		return err
	}
	err := s.accounts.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		r := repository{db: tx}
		var a userAccount
		var err error
		if p == nil {
			a, err = r.findUser(ctx, c, true)
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return notRegistered
			}
		} else {
			a, err = activeLockedAccount(ctx, r, *p)
			if err == nil && !c.belongsTo(a) {
				return apperr.New(400, 40000, "该联系方式不属于当前账号")
			}
		}
		if err != nil {
			return err
		}
		if err := s.codes.consume(ctx, resetScene, c, a.ID, code); err != nil {
			return err
		}
		hash, err := hashPassword(password)
		if err != nil {
			return err
		}
		return writeUser(ctx, r, a.ID, map[string]any{"password": hash, "password_version": gorm.Expr("password_version + 1")})
	})
	return userTxError("更新用户密码失败", err)
}

func activeLockedAccount(ctx context.Context, r repository, p identity) (userAccount, error) {
	a, err := r.lockUser(ctx, p.id)
	if errors.Is(err, gorm.ErrRecordNotFound) || (err == nil && (a.Status != 1 || a.PasswordVersion != p.version)) {
		return a, invalidLogin
	}
	return a, err
}

func writeUser(ctx context.Context, r repository, id int64, fields map[string]any) error {
	updated, err := r.updateUser(ctx, id, fields)
	if err != nil {
		return err
	}
	if !updated {
		return invalidLogin
	}
	return nil
}

// updateProfile 不修改联系方式或凭据；行锁避免登录态变化后继续更新。
func (s *Service) updateProfile(ctx context.Context, p identity, nickname string, avatar *string) error {
	err := s.accounts.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		r := repository{db: tx}
		if _, err := activeLockedAccount(ctx, r, p); err != nil {
			return err
		}
		return writeUser(ctx, r, p.id, map[string]any{"nickname": nickname, "avatar": avatar})
	})
	return userTxError("更新个人资料失败", err)
}

// rebindUser 先验证旧验证码，再核对新联系方式未被他人占用，最后验证新验证码。
// PostgreSQL 唯一约束兜住并发占用；事务回滚不会恢复已消费的验证码。
func (s *Service) rebindUser(ctx context.Context, p identity, old, newContact contact, oldCode, newCode string) error {
	if err := s.checkChannel(ctx, old, true); err != nil {
		return err
	}
	if err := s.checkChannel(ctx, newContact, true); err != nil {
		return err
	}
	err := s.accounts.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		r := repository{db: tx}
		a, err := activeLockedAccount(ctx, r, p)
		if err != nil {
			return err
		}
		if !old.belongsTo(a) {
			return apperr.New(400, 40000, "该联系方式不属于当前账号")
		}
		if err := s.codes.consume(ctx, rebindOldScene, old, p.id, oldCode); err != nil {
			return err
		}
		owner, err := r.findUser(ctx, newContact, false)
		if err == nil && owner.ID != p.id {
			return bound
		}
		if err != nil && !errors.Is(err, gorm.ErrRecordNotFound) {
			return err
		}
		if err := s.codes.consume(ctx, rebindNewScene, newContact, p.id, newCode); err != nil {
			return err
		}
		err = writeUser(ctx, r, p.id, map[string]any{newContact.column(): newContact.value})
		if uniqueConflict(err) {
			return bound
		}
		return err
	})
	return userTxError("换绑联系方式失败", err)
}
