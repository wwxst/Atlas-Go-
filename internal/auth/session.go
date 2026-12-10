package auth

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"strconv"
	"time"

	"github.com/redis/go-redis/v9"
)

// sessionData 精确保留 Java Redis 会话的数字账号 ID 及两个可空版本字段。
type sessionData struct {
	AccountID       int64  `json:"accountId"`
	PasswordVersion *int64 `json:"passwordVersion"`
	AuthVersion     *int64 `json:"authVersion"`
}

func (s sessionData) version(kind AccountType) *int64 {
	return credentials{PasswordVersion: s.PasswordVersion, AuthVersion: s.AuthVersion}.version(kind)
}

type sessionStore struct{ cache *redis.Client }

func sessionKey(kind AccountType, id string) string { return "auth:session:" + string(kind) + ":" + id }

func (s sessionStore) put(ctx context.Context, kind AccountType, id string, data sessionData, ttl time.Duration) error {
	value, err := json.Marshal(data)
	if err != nil {
		return err
	}
	ok, err := s.cache.SetNX(ctx, sessionKey(kind, id), value, ttl).Result()
	if err != nil {
		return err
	}
	if !ok {
		return errors.New("会话 ID 意外重复")
	}
	return nil
}

func (s sessionStore) get(ctx context.Context, kind AccountType, id string) (sessionData, error) {
	var data sessionData
	value, err := s.cache.Get(ctx, sessionKey(kind, id)).Bytes()
	if errors.Is(err, redis.Nil) {
		return data, nil
	}
	if err != nil {
		return data, err
	}
	if err := json.Unmarshal(value, &data); err != nil {
		return data, err
	}
	return data, nil
}

func (s sessionStore) delete(ctx context.Context, kind AccountType, id string) error {
	return s.cache.Del(ctx, sessionKey(kind, id)).Err()
}

func presenceKey(kind AccountType, id int64) string {
	return "auth:presence:" + string(kind) + ":" + strconv.FormatInt(id, 10)
}

func (s sessionStore) touch(ctx context.Context, kind AccountType, id int64) error {
	return s.cache.Set(ctx, presenceKey(kind, id), "1", 3*time.Minute).Err()
}

// 登录窗口从首次请求开始计时；计数和 TTL 原子提交，避免并发留下永久封禁。
var loginWindow = redis.NewScript(`
local function increment(key)
  local n = redis.call('INCR', key)
  if n == 1 then redis.call('EXPIRE', key, ARGV[1]) end
  return n
end
local ip = increment(KEYS[1])
local account = increment(KEYS[2])
if ip > tonumber(ARGV[2]) or account > tonumber(ARGV[3]) then return 0 end
return 1
`)

func digest(value string) string {
	b := sha256.Sum256([]byte(value))
	return hex.EncodeToString(b[:])
}
