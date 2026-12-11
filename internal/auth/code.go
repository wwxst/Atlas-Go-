package auth

import (
	"context"
	"crypto/rand"
	"errors"
	"math/big"
	"strconv"
	"time"

	"github.com/redis/go-redis/v9"
	"gorm.io/gorm"

	"github.com/wwxst/Atlas-Go-/internal/platform/apperr"
)

var (
	channelDisabled = apperr.New(400, 40010, "该登录方式暂不可用")
	codeDisabled    = apperr.New(400, 40011, "验证码功能暂不可用")
	codeTooFrequent = apperr.New(400, 40012, "验证码发送过于频繁")
	codeLimit       = apperr.New(400, 40013, "今日验证码发送次数已达上限")
	codeInvalid     = apperr.New(400, 40014, "验证码无效或已过期")
	registered      = apperr.New(400, 40015, "该手机号或邮箱已注册，请使用密码或登录验证码登录")
	notRegistered   = apperr.New(400, 40016, "该手机号或邮箱尚未注册")
	bound           = apperr.New(400, 40017, "该手机号或邮箱已被绑定")
	userDisabled    = apperr.New(403, 40303, "当前账号已被禁用")
)

type codeScene string

const (
	registerScene  codeScene = "register"
	loginScene     codeScene = "login"
	resetScene     codeScene = "reset_password"
	rebindOldScene codeScene = "rebind_old"
	rebindNewScene codeScene = "rebind_new"
)

// codeSender 是 Service 的外部投递边界，生产组装使用真实服务商。
type codeSender interface {
	send(context.Context, contact, string) error
}
type codeStore struct{ cache *redis.Client }

// 预留间隔和更新每日计数原子执行，异步或并发发送不能超出场景及目标配额。
// 保持与 Java 一致的 Redis 键名、有效期及发送失败不退额度的规则。
var reserveAndSaveCode = redis.NewScript(`
if redis.call('EXISTS', KEYS[1]) ~= 0 then return 1 end
local count = redis.call('INCR', KEYS[2])
if count == 1 then redis.call('EXPIRE', KEYS[2], ARGV[1]) end
if count > 10 then return 2 end
redis.call('SET', KEYS[1], '1', 'EX', 60)
redis.call('SET', KEYS[3], ARGV[2], 'EX', 300)
redis.call('DEL', KEYS[4])
return 0
`)

// 账号不匹配不是验证码输错，不应扣减签发对象的剩余尝试次数。
var consumeCode = redis.NewScript(`
local stored = redis.call('GET', KEYS[1])
if not stored then return 0 end
local owner = ARGV[2]
if owner ~= '' then
  local prefix = owner .. ':'
  if string.sub(stored, 1, #prefix) ~= prefix then return 0 end
  stored = string.sub(stored, #prefix + 1)
end
if stored == ARGV[1] then
  redis.call('DEL', KEYS[1], KEYS[2])
  return 1
end
local tries = redis.call('INCR', KEYS[2])
if tries == 1 then redis.call('EXPIRE', KEYS[2], 300) end
if tries >= 5 then redis.call('DEL', KEYS[1]) end
return 0
`)

func codeKey(s codeScene, c contact) string { return string(s) + ":" + c.column() + ":" + c.value }

// 当前部署窗口的上海自然日固定为 UTC+8，避免精简镜像依赖系统时区数据库。
var shanghai = time.FixedZone("Asia/Shanghai", 8*60*60)

// reserve 保持场景与目标配额不变；除注册外，验证码值绑定签发时的账号。
// 账号 ID 按十进制字符串处理，避免 Redis Lua 数字丢失 Snowflake 精度。
func (s codeStore) reserve(ctx context.Context, scene codeScene, c contact, accountID int64, code string, now time.Time) error {
	now = now.In(shanghai)
	end := time.Date(now.Year(), now.Month(), now.Day()+1, 0, 0, 0, 0, shanghai)
	suffix := codeKey(scene, c)
	keys := []string{"auth:code:lock:" + suffix, "auth:code:daily:" + c.column() + ":" + c.value + ":" + now.Format("20060102"), "auth:code:" + suffix, "auth:code:fail:" + suffix}
	if scene != registerScene {
		code = strconv.FormatInt(accountID, 10) + ":" + code
	}
	switch result, err := reserveAndSaveCode.Run(ctx, s.cache, keys, max(int64(end.Sub(now)/time.Second), 1), code).Int(); {
	case err != nil:
		return dep("Redis 保存验证码失败", err)
	case result == 0:
		return nil
	case result == 1:
		return codeTooFrequent
	case result == 2:
		return codeLimit
	default:
		return errors.New("验证码预留返回未知的 Redis 结果")
	}
}

func (s codeStore) consume(ctx context.Context, scene codeScene, c contact, accountID int64, code string) error {
	suffix := codeKey(scene, c)
	var owner string
	if scene != registerScene {
		owner = strconv.FormatInt(accountID, 10)
	}
	matched, err := consumeCode.Run(ctx, s.cache, []string{"auth:code:" + suffix, "auth:code:fail:" + suffix}, code, owner).Int()
	if err != nil {
		return dep("Redis 校验验证码失败", err)
	}
	if matched != 1 {
		return codeInvalid
	}
	return nil
}

func randomSixDigits() (string, error) {
	n, err := rand.Int(rand.Reader, big.NewInt(900000))
	if err != nil {
		return "", dep("生成随机数失败", err)
	}
	return strconv.FormatInt(100000+n.Int64(), 10), nil
}

func (s *Service) checkChannel(ctx context.Context, c contact, withCode bool) error {
	channels, err := s.accounts.channels(ctx)
	if err != nil {
		return dep("查询认证渠道配置失败", err)
	}
	return channelAvailable(channels, c, withCode)
}

func channelAvailable(channels map[string]bool, c contact, withCode bool) error {
	key := "auth." + c.column()
	if !channels[key+".enabled"] {
		return channelDisabled
	}
	if withCode && !channels[key+".code.enabled"] {
		return codeDisabled
	}
	return nil
}

// sendCode 检查渠道、使用场景和账号归属，仅通过资格检查后才占用额度并调用真实发送。
func (s *Service) sendCode(ctx context.Context, scene codeScene, c contact, p identity) error {
	if err := s.checkChannel(ctx, c, true); err != nil {
		return err
	}
	accountID := p.id
	if scene == rebindOldScene {
		if !c.belongsTo(p.user) {
			return apperr.New(400, 40000, "旧联系方式不属于当前账号")
		}
	} else {
		a, err := s.accounts.findUser(ctx, c, false)
		exists := err == nil
		if !exists && !errors.Is(err, gorm.ErrRecordNotFound) {
			return dep("检查验证码目标账号失败", err)
		}
		switch scene {
		case registerScene:
			if exists {
				return registered
			}
		case loginScene, resetScene:
			if !exists {
				return notRegistered
			}
			accountID = a.ID
		case rebindNewScene:
			if exists {
				return bound
			}
		}
	}
	code, err := randomSixDigits()
	if err != nil {
		return err
	}
	if err := s.codes.reserve(ctx, scene, c, accountID, code, time.Now()); err != nil {
		return err
	}
	return s.sender.send(ctx, c, code)
}
