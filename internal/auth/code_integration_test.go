package auth

import (
	"errors"
	"os"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/redis/go-redis/v9"
)

// TestCodeStoreIntegration 在真实 Redis 中验证验证码间隔、独立场景、每日额度、五次错误及原子消费。
func TestCodeStoreIntegration(t *testing.T) {
	addr := os.Getenv("ATLAS_TEST_REDIS_ADDR")
	if addr == "" {
		t.Skip("需要独占测试 Redis")
	}
	rdb := redis.NewClient(&redis.Options{Addr: addr, DB: 13})
	t.Cleanup(func() {
		if err := rdb.Close(); err != nil {
			t.Error(err)
		}
	})
	ctx := t.Context()
	if err := rdb.Ping(ctx).Err(); err != nil {
		t.Fatal("测试 Redis 不可用")
	}
	store := codeStore{cache: rdb}
	target := contact{kind: email, value: sessionID() + "@example.invalid"}
	const code = "432198"
	const owner int64 = 9007199254740993
	now := time.Date(2026, 12, 10, 12, 0, 0, 0, shanghai)
	if err := store.reserve(ctx, loginScene, target, owner, code, now); err != nil {
		t.Fatal(err)
	}
	if err := store.reserve(ctx, loginScene, target, owner, code, now); !errors.Is(err, codeTooFrequent) {
		t.Fatal("同一场景短时间内应拒绝重复发送")
	}
	key := codeKey(loginScene, target)
	if ttl, err := rdb.TTL(ctx, "auth:code:lock:"+key).Result(); err != nil || ttl < 55*time.Second || ttl > time.Minute {
		t.Fatal("发送锁 TTL 不正确")
	}
	// 相邻的 Snowflake ID 也不能共用验证码，且错误账号不能消耗签发对象的尝试次数。
	for range 5 {
		if err := store.consume(ctx, loginScene, target, owner-1, code); !errors.Is(err, codeInvalid) {
			t.Fatal("验证码应只对签发时的账号有效")
		}
	}
	var success, failed atomic.Int32
	var group sync.WaitGroup
	for range 8 {
		group.Go(func() {
			err := store.consume(ctx, loginScene, target, owner, code)
			if err == nil {
				success.Add(1)
			} else if !errors.Is(err, codeInvalid) {
				failed.Add(1)
			}
		})
	}
	group.Wait()
	if success.Load() != 1 || failed.Load() != 0 {
		t.Fatal("并发验证码消费应恰好成功一次")
	}
	for i := 0; i < 9; i++ {
		// 缩短测试等待只清理本用例持有的发送锁，不清理日计数或验证码。
		suffix := codeKey(resetScene, target)
		if err := rdb.Del(ctx, "auth:code:lock:"+suffix).Err(); err != nil {
			t.Fatal(err)
		}
		if err := store.reserve(ctx, resetScene, target, owner, code, now); err != nil {
			t.Fatal(err)
		}
	}
	if err := store.reserve(ctx, registerScene, target, 0, code, now); !errors.Is(err, codeLimit) {
		t.Fatal("日额度必须跨场景累计且不能超过 10 次")
	}
	for range 5 {
		if err := store.consume(ctx, resetScene, target, owner, "111111"); !errors.Is(err, codeInvalid) {
			t.Fatal("错误验证码未按业务错误拒绝")
		}
	}
	if err := store.consume(ctx, resetScene, target, owner, code); !errors.Is(err, codeInvalid) {
		t.Fatal("验证码累计五次错误后必须失效")
	}
	// Shanghai 午夜切换日配额；同一场景发送锁仍按独立 TTL 管理。
	if err := store.reserve(ctx, registerScene, target, 0, code, now.Add(12*time.Hour)); err != nil {
		t.Fatal("上海自然日切换后日额度未独立")
	}
	if err := store.consume(ctx, registerScene, target, 0, code); err != nil {
		t.Fatal("注册验证码不应要求一个尚未创建的账号")
	}
	// 切换前的无归属旧值不能作重置凭据；保持旧键名不意味着接受无归属的旧值。
	if err := rdb.Set(ctx, "auth:code:"+codeKey(resetScene, target), code, 5*time.Minute).Err(); err != nil {
		t.Fatal(err)
	}
	if err := store.consume(ctx, resetScene, target, owner, code); !errors.Is(err, codeInvalid) {
		t.Fatal("不能消费未绑定账号的重置验证码")
	}
}
