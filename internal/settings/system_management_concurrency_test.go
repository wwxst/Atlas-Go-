package settings

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"golang.org/x/crypto/bcrypt"
	"gorm.io/gorm"
)

// testConcurrentSystemRevocation 用持锁事务先阻塞两个真实 HTTP 写入，再验证没有丢失版本递增。
func testConcurrentSystemRevocation(t *testing.T, ctx context.Context, db *gorm.DB, router http.Handler, token string, id int64, target string) {
	t.Helper()
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	blocker := db.WithContext(ctx).Begin()
	if blocker.Error != nil {
		t.Fatal("开启账号行锁测试事务失败")
	}
	var wg sync.WaitGroup
	defer func() {
		_ = blocker.Rollback().Error
		cancel()
		wg.Wait()
	}()
	var pid int
	if err := blocker.Raw("SELECT pg_backend_pid()").Scan(&pid).Error; err != nil {
		t.Fatal("获取账号持锁事务失败")
	}
	var lockedID int64
	if err := blocker.Raw("SELECT id FROM sys_user WHERE id = ? FOR UPDATE", id).Scan(&lockedID).Error; err != nil || lockedID != id {
		t.Fatal("未锁定目标测试账号")
	}
	const password = "isolated-concurrent"
	results := make(chan *httptest.ResponseRecorder, 2)
	for _, operation := range []struct{ path, body string }{{"/status", `{"status":0}`}, {"/password", `{"password":"` + password + `"}`}} {
		wg.Go(func() {
			req := httptest.NewRequestWithContext(ctx, http.MethodPatch, target+operation.path, strings.NewReader(operation.body))
			req.Header.Set("Authorization", "Bearer "+token)
			req.Header.Set("Content-Type", "application/json")
			w := httptest.NewRecorder()
			router.ServeHTTP(w, req)
			results <- w
		})
	}
	waitForPostgresWaiters(t, ctx, db, pid)
	if err := blocker.Commit().Error; err != nil {
		t.Fatal("释放测试账号行锁失败")
	}
	wg.Wait()
	close(results)
	for w := range results {
		var response struct {
			Code      int
			Msg, Data json.RawMessage
		}
		if err := json.Unmarshal(w.Body.Bytes(), &response); err != nil || w.Code != 200 || response.Code != 200 || string(response.Msg) != "null" || string(response.Data) != "null" {
			t.Fatalf("并发写状态和重置密码应都成功，收到 HTTP/业务码 %d/%d", w.Code, response.Code)
		}
	}
	var state struct {
		Status      int
		AuthVersion int64
		Password    string
	}
	if err := db.WithContext(ctx).Table("sys_user").Select("status", "auth_version", "password").Where("id = ?", id).Take(&state).Error; err != nil || state.Status != 0 || state.AuthVersion != 6 || bcrypt.CompareHashAndPassword([]byte(state.Password), []byte(password)) != nil {
		t.Fatal("并发状态写入及密码重置应各递增一次版本，并同时持久化目标字段")
	}
}
