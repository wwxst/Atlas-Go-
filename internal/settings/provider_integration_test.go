package settings

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	"gorm.io/gorm"

	"github.com/wwxst/Atlas-Go-/internal/platform/apperr"
	"github.com/wwxst/Atlas-Go-/internal/platform/credential"
)

// providerTestKey 仅用于可丢弃测试库的合成凭据，不访问任何外部服务。
const providerTestKey = "AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA="

type settingsTestCall func(method, path, token, body string, status, code int) json.RawMessage

// testProviderSettings 复用渠道测试的独占数据库、真实会话及 HTTP 生命周期，避免配置跨用例污染。
func testProviderSettings(t *testing.T, ctx context.Context, db *gorm.DB, adminToken, userToken string, call settingsTestCall) {
	t.Helper()
	service := NewProviderService(db, providerTestKey)
	r := repository{db: db}
	read := func(key string) string {
		t.Helper()
		values, err := r.load(ctx, []string{key}, false)
		if err != nil {
			t.Fatal("读取测试配置失败")
		}
		v, ok := values[key]
		if !ok {
			t.Fatal("测试配置行缺失")
		}
		return v
	}
	encode := func(input any) string {
		t.Helper()
		b, err := json.Marshal(input)
		if err != nil {
			t.Fatal("编码合成配置失败")
		}
		return string(b)
	}
	const loginPath = "/api/sys-user/login-settings"
	call("GET", loginPath, "", "", 401, 40102)
	call("GET", loginPath, userToken, "", 403, 40301)
	phoneCodeBefore, emailCodeBefore := read(phoneCode), read(emailCode)
	// 上文渠道用例已关闭 phone 总开关和两个验证码开关；本接口不得重置验证码开关。
	call("PUT", loginPath, adminToken, `{"phoneLoginEnabled":true,"emailLoginEnabled":false,"smsProvider":"tencent"}`, 200, 200)
	var login LoginSettings
	if err := json.Unmarshal(call("GET", loginPath, adminToken, "", 200, 200), &login); err != nil || !login.PhoneLoginEnabled || login.EmailLoginEnabled || login.SMSProvider != "tencent" || read(phoneCode) != phoneCodeBefore || read(emailCode) != emailCodeBefore {
		t.Fatal("登录设置没有即时生效，或错误修改了验证码开关")
	}
	call("PUT", loginPath, adminToken, `{"phoneLoginEnabled":false,"emailLoginEnabled":false,"smsProvider":"aliyun"}`, 400, 40018)
	if read(phoneMaster) != "true" || read(emailMaster) != "false" || read(smsProviderKey) != "tencent" {
		t.Fatal("拒绝全关时未保留配置")
	}
	if err := r.update(ctx, smsProviderKey, "broken"); err != nil {
		t.Fatal(err)
	}
	call("GET", loginPath, adminToken, "", 500, 50000)
	call("PUT", loginPath, adminToken, `{"phoneLoginEnabled":true,"emailLoginEnabled":true,"smsProvider":"aliyun"}`, 200, 200)

	for _, spec := range []struct {
		path, key, field, flag string
		input                  map[string]any
	}{
		{"/api/sys-user/login-providers/sms/aliyun", aliyunPrefix + "access-key-secret", "accessKeySecret", "accessKeySecretConfigured", map[string]any{"accessKeyId": " synthetic-id ", "signName": " Atlas ", "templateCode": " SMS_TEST "}},
		{"/api/sys-user/login-providers/sms/tencent", tencentPrefix + "secret-key", "secretKey", "secretKeyConfigured", map[string]any{"secretId": " synthetic-id ", "sdkAppId": " 1400000000 ", "signName": " Atlas ", "templateId": " 1 ", "region": "ap-guangzhou"}},
		{"/api/sys-user/login-providers/email", smtpPrefix + "password", "password", "passwordConfigured", map[string]any{"host": "smtp.example.invalid", "port": 465, "username": " sender ", "fromAddress": "sender@example.invalid", "fromName": " Atlas ", "security": "STARTTLS"}},
	} {
		check := func(data json.RawMessage, configured bool) {
			t.Helper()
			var response map[string]any
			if err := json.Unmarshal(data, &response); err != nil || response[spec.flag] != configured || response["configured"] != configured {
				t.Fatal("服务商配置标志或响应不正确")
			}
			if _, exists := response[spec.field]; exists {
				t.Fatal("配置响应包含秘密字段")
			}
			if strings.Contains(string(data), "synthetic-secret") || strings.Contains(string(data), read(spec.key)) && read(spec.key) != "" {
				t.Fatal("响应泄露候选密钥或密文")
			}
			if configured && response["signName"] != nil && response["signName"] != "Atlas" {
				t.Fatal("保存时未规范化普通配置")
			}
		}
		check(call("GET", spec.path, adminToken, "", 200, 200), false)
		spec.input[spec.field] = ""
		call("PUT", spec.path, userToken, encode(spec.input), 403, 40301)
		call("PUT", spec.path, "", encode(spec.input), 401, 40102)
		call("PUT", spec.path, adminToken, encode(spec.input), 400, 40000)
		spec.input[spec.field] = "  synthetic-secret  "
		check(call("PUT", spec.path, adminToken, encode(spec.input), 200, 200), true)
		first := read(spec.key)
		plaintext, err := (credential.Cipher{Key: providerTestKey}).Decrypt(first)
		if err != nil || plaintext != spec.input[spec.field] || first == plaintext {
			t.Fatal("数据库未保存兼容密文，或密码首尾空白被错误剥离")
		}
		check(call("GET", spec.path, adminToken, "", 200, 200), true)
		// 相同候选密钥应生成不同 nonce；空白保留必须保持锁内已有密文不变。
		check(call("PUT", spec.path, adminToken, encode(spec.input), 200, 200), true)
		second := read(spec.key)
		if first == second {
			t.Fatal("重复加密未使用新随机 nonce")
		}
		spec.input[spec.field] = " \t "
		check(call("PUT", spec.path, adminToken, encode(spec.input), 200, 200), true)
		if read(spec.key) != second {
			t.Fatal("空白密钥没有保留已有密文")
		}
	}

	// 无部署密钥时新秘密不得写入普通字段；已有密文留空保留及 GET 不要求解密。
	secret := "synthetic-replacement"
	input := aliyunUpdate{AccessKeyID: "replacement", AccessKeySecret: &secret, SignName: "New", TemplateCode: "SMS_NEW"}
	oldID, oldSecret := read(aliyunPrefix+"access-key-id"), read(aliyunPrefix+"access-key-secret")
	for _, key := range []string{"", "invalid-base64"} {
		bad := NewProviderService(db, key)
		if _, err := bad.updateAliyun(ctx, input); err == nil {
			t.Fatal("非法部署密钥未阻止保存")
		}
		if _, err := bad.aliyunSettings(ctx); err != nil {
			t.Fatal("查询配置不应依赖部署解密密钥")
		}
	}
	if read(aliyunPrefix+"access-key-id") != oldID || read(aliyunPrefix+"access-key-secret") != oldSecret {
		t.Fatal("加密失败写入了部分配置")
	}

	// 只在可丢弃库注入真实晚期写失败，验证前面的普通字段与密文更新全部回滚。
	if err := db.WithContext(ctx).Exec(`CREATE FUNCTION atlas_test_reject_settings() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
  IF OLD.config_key = 'auth.sms.aliyun.sign-name' THEN
    RAISE EXCEPTION 'synthetic settings write failure';
  END IF;
  RETURN NEW;
END; $$`).Error; err != nil {
		t.Fatal("创建测试故障函数失败")
	}
	if err := db.WithContext(ctx).Exec(`CREATE TRIGGER atlas_test_reject_settings BEFORE UPDATE ON sys_config FOR EACH ROW EXECUTE FUNCTION atlas_test_reject_settings()`).Error; err != nil {
		t.Fatal("创建测试故障触发器失败")
	}
	call("PUT", "/api/sys-user/login-providers/sms/aliyun", adminToken, encode(input), 500, 50000)
	if read(aliyunPrefix+"access-key-id") != oldID || read(aliyunPrefix+"access-key-secret") != oldSecret {
		t.Fatal("后续更新失败时普通字段和密钥没有全部回滚")
	}
	if err := db.WithContext(ctx).Exec(`DROP TRIGGER atlas_test_reject_settings ON sys_config; DROP FUNCTION atlas_test_reject_settings()`).Error; err != nil {
		t.Fatal("移除测试故障注入失败")
	}

	// 缺失行不得被 upsert 修补；GET 和 PUT 都必须如实失败。
	missing := aliyunPrefix + "login-template-code"
	oldTemplate := read(missing)
	if err := db.WithContext(ctx).Exec("DELETE FROM sys_config WHERE config_key = ?", missing).Error; err != nil {
		t.Fatal(err)
	}
	call("GET", "/api/sys-user/login-providers/sms/aliyun", adminToken, "", 500, 50000)
	call("PUT", "/api/sys-user/login-providers/sms/aliyun", adminToken, encode(input), 500, 50000)
	if read(aliyunPrefix+"access-key-id") != oldID {
		t.Fatal("缺失配置行时写入了候选字段")
	}
	if err := db.WithContext(ctx).Table("sys_config").Create(map[string]any{"config_key": missing, "config_value": oldTemplate}).Error; err != nil {
		t.Fatal(err)
	}
	// 旧 NONE 不再算已配置，不静默改库；非法端口值须返回服务器错误。
	if err := r.update(ctx, smtpPrefix+"security", "NONE"); err != nil {
		t.Fatal(err)
	}
	var email EmailSettings
	if err := json.Unmarshal(call("GET", "/api/sys-user/login-providers/email", adminToken, "", 200, 200), &email); err != nil || email.Configured || email.Security != "NONE" || !email.PasswordConfigured {
		t.Fatal("旧明文 SMTP 配置必须展示为不可用")
	}
	if err := r.update(ctx, smtpPrefix+"port", "broken"); err != nil {
		t.Fatal(err)
	}
	call("GET", "/api/sys-user/login-providers/email", adminToken, "", 500, 50000)
	if err := r.update(ctx, smtpPrefix+"port", "465"); err != nil {
		t.Fatal(err)
	}
	if err := r.update(ctx, smtpPrefix+"security", "SSL"); err != nil {
		t.Fatal(err)
	}
	testProviderLockOrder(t, ctx, db, service)
}

// testProviderLockOrder 用真实阻塞事务与 pg_blocking_pids 观察两个入口等待同一总开关锁，
// 再释放锁验证它们都完成且不能全关；不靠 goroutine 启动时刻推断事务已经重叠。
func testProviderLockOrder(t *testing.T, ctx context.Context, db *gorm.DB, service *ProviderService) {
	t.Helper()
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	channels := NewService(db)
	if _, err := service.updateLoginSettings(ctx, LoginSettings{true, true, "aliyun"}); err != nil {
		t.Fatal(err)
	}
	blocker := db.WithContext(ctx).Begin()
	if blocker.Error != nil {
		t.Fatal("开启行锁观察事务失败")
	}
	defer func() { _ = blocker.Rollback().Error }()
	var pid int
	if err := blocker.Raw("SELECT pg_backend_pid()").Scan(&pid).Error; err != nil {
		t.Fatal(err)
	}
	if _, err := loadProviderValues(ctx, repository{db: blocker}, []string{emailMaster, phoneMaster}, true); err != nil {
		t.Fatal(err)
	}
	results := make(chan error, 2)
	var wg sync.WaitGroup
	defer func() {
		// 失败退出也先释放锁、取消 I/O 并回收两个测试 goroutine。
		_ = blocker.Rollback().Error
		cancel()
		wg.Wait()
	}()
	wg.Go(func() { results <- channels.updateChannel(ctx, "phone", false, false) })
	wg.Go(func() {
		_, err := service.updateLoginSettings(ctx, LoginSettings{true, false, "tencent"})
		results <- err
	})
	waitForPostgresWaiters(t, ctx, db, pid)
	if err := blocker.Commit().Error; err != nil {
		t.Fatal("释放测试行锁失败")
	}
	wg.Wait()
	close(results)
	for err := range results {
		var appErr *apperr.Error
		if err != nil && (!errors.As(err, &appErr) || appErr.Code != 40018) {
			t.Fatal("交叉入口并发更新发生错误或死锁")
		}
	}
	state, err := channels.Channels(ctx)
	if err != nil || !state.PhoneEnabled && !state.EmailEnabled {
		t.Fatal("交叉入口修改后两个渠道被同时关闭")
	}
}

// waitForPostgresWaiters 只有观察到两个真实事务被同一持锁者阻塞后才返回。
func waitForPostgresWaiters(t *testing.T, ctx context.Context, db *gorm.DB, pid int) {
	t.Helper()
	deadline := time.NewTimer(5 * time.Second)
	defer deadline.Stop()
	ticker := time.NewTicker(10 * time.Millisecond)
	defer ticker.Stop()
	for {
		// 间接等待者可能先被另一个等待者阻挡，再递归追溯到本事务。
		var count int64
		err := db.WithContext(ctx).Raw(`WITH RECURSIVE waiting(pid) AS (
 SELECT pid FROM pg_stat_activity WHERE ? = ANY(pg_blocking_pids(pid))
 UNION
 SELECT a.pid FROM pg_stat_activity a JOIN waiting w ON w.pid = ANY(pg_blocking_pids(a.pid))
) SELECT count(*) FROM waiting`, pid).Scan(&count).Error
		if err != nil {
			t.Fatal("观察数据库锁等待失败")
		}
		if count >= 2 {
			return
		}
		select {
		case <-ctx.Done():
			t.Fatal("等待两个真实事务重叠超时")
		case <-deadline.C:
			t.Fatal("两个入口没有同时等待测试行锁")
		case <-ticker.C:
		}
	}
}
