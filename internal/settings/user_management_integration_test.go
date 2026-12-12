package settings

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"github.com/redis/go-redis/v9"
	"gorm.io/gorm"

	"github.com/wwxst/Atlas-Go-/internal/auth"
)

// testManagedUsers 复用阶段 D 的独占迁移库和真实会话，验证普通用户管理的对外边界。
func testManagedUsers(t *testing.T, ctx context.Context, db *gorm.DB, cache *redis.Client, adminToken, userToken string, call settingsTestCall) {
	t.Helper()
	const path = "/api/sys-user/users"
	const accountID int64 = 9007199254740993
	const accountPath = path + "/9007199254740993"
	const disabledID int64 = 42
	const disabledPath = path + "/42"
	const timestampLayout = "2006-01-02T15:04:05.999999999"
	var original struct {
		Password        string
		PasswordVersion int64
		CreatedAt       time.Time
	}
	if err := db.WithContext(ctx).Table("user_account").Select("password", "password_version", "created_at").Where("id = ?", accountID).Take(&original).Error; err != nil {
		t.Fatal("读取测试账号初始状态失败")
	}
	if err := db.WithContext(ctx).Table("user_account").Create(map[string]any{
		"id": disabledID, "user_no": "222222", "phone": "13900139000", "email": "occupied@example.invalid", "nickname": "Disabled Profile", "status": 0, "created_at": original.CreatedAt,
	}).Error; err != nil {
		t.Fatal("准备同时间停用账号失败")
	}
	// 即使 Redis 有活动标记，从库读取的停用账号仍应显示离线。
	if err := cache.Set(ctx, "auth:presence:USER:42", "1", time.Minute).Err(); err != nil {
		t.Fatal("准备停用账号在线标记失败")
	}
	type record struct {
		ID, UserNo, CreatedAt, UpdatedAt string
		Phone, Email, Nickname, Avatar   *string
		Status                           int
		Online                           bool
	}
	decode := func(data json.RawMessage) record {
		t.Helper()
		var user record
		var fields map[string]json.RawMessage
		if err := json.Unmarshal(data, &user); err != nil || user.ID == "" {
			t.Fatal("用户管理响应未返回字符串 ID")
		}
		if err := json.Unmarshal(data, &fields); err != nil || len(fields) != 10 {
			t.Fatal("用户管理响应字段不符合既有契约")
		}
		if fields["password"] != nil || fields["passwordVersion"] != nil {
			t.Fatal("用户管理响应泄露密码字段")
		}
		return user
	}
	page := func(query string, total int, number, size int) []record {
		t.Helper()
		var data struct {
			Total, Page, PageSize int
			Records               []json.RawMessage
		}
		if err := json.Unmarshal(call("GET", path+query, adminToken, "", 200, 200), &data); err != nil || data.Total != total || data.Page != number || data.PageSize != size || data.Records == nil {
			t.Fatal("用户列表分页结构或总数错误")
		}
		rows := make([]record, len(data.Records))
		for i, item := range data.Records {
			rows[i] = decode(item)
		}
		return rows
	}
	call("GET", path, "", "", 401, 40102)
	call("GET", path, userToken, "", 403, 40301)
	call("PUT", accountPath, userToken, `{"nickname":"Rejected","email":"channel@example.invalid"}`, 403, 40301)
	call("GET", "/api/user/me", userToken, "", 200, 200)
	rows := page("", 2, 1, 10)
	if len(rows) != 2 || rows[0].ID != "9007199254740993" || !rows[0].Online || rows[1].ID != "42" || rows[1].Online || rows[1].Status != 0 {
		t.Fatal("默认倒序、身份精度或在线状态错误")
	}
	rows = page("?createdAtOrder=asc&pageSize=1", 2, 1, 1)
	if len(rows) != 1 || rows[0].ID != "42" {
		t.Fatal("相同创建时间应按 ID 同向排序")
	}
	rows = page("?createdAtOrder=asc&page=2&pageSize=1", 2, 2, 1)
	if len(rows) != 1 || rows[0].ID != "9007199254740993" {
		t.Fatal("第二页应按偏移返回下一条记录")
	}
	rows = page("?keyword=139001&status=0", 1, 1, 10)
	if len(rows) != 1 || rows[0].ID != "42" {
		t.Fatal("关键词应匹配手机号")
	}
	rows = page("?keyword=dIsAbLeD&status=0", 1, 1, 10)
	if len(rows) != 1 || rows[0].ID != "42" {
		t.Fatal("昵称大小写不敏感搜索/状态筛选错误")
	}
	if rows := page("?keyword=139001&status=1", 0, 1, 10); len(rows) != 0 {
		t.Fatal("关键词/状态交集应返回空数组")
	}
	if rows := page("?page=2147483647&pageSize=100", 2, 2147483647, 100); len(rows) != 0 {
		t.Fatal("合法大页码不得因 offset 溢出返回首页记录")
	}
	// 配置切片结束时至少一个渠道可能关闭；编辑资料既不读取渠道设置，也不走验证码发送。
	call("PUT", accountPath, adminToken, `{"nickname":"Rejected","phone":"13900139000","email":null}`, 400, 40017)
	call("PUT", accountPath, adminToken, `{"nickname":"Rejected","email":"OCCUPIED@example.invalid"}`, 400, 40017)
	rows = page("?keyword=channel%40example.invalid", 1, 1, 10)
	if len(rows) != 1 || rows[0].Nickname != nil || rows[0].Phone != nil {
		t.Fatal("联系方式冲突不应保存部分字段")
	}
	call("PUT", path+"/999999", adminToken, `{"nickname":"Absent","email":"new@example.invalid"}`, 400, 40000)
	input := `{"nickname":" Edited Profile ","phone":" 13800138000 ","email":null,"status":0,"passwordVersion":99}`
	for range 2 {
		changed := decode(call("PUT", accountPath, adminToken, input, 200, 200))
		if changed.ID != "9007199254740993" || changed.Nickname == nil || *changed.Nickname != "Edited Profile" || changed.Phone == nil || *changed.Phone != "13800138000" || changed.Email != nil || changed.Avatar != nil || changed.UserNo != "111111" || changed.Status != 1 || !changed.Online || changed.CreatedAt != original.CreatedAt.Format(timestampLayout) {
			t.Fatal("编辑未完整替换允许字段，或更新了不允许编辑的字段")
		}
		var saved struct {
			Password        string
			PasswordVersion int64
			UpdatedAt       time.Time
		}
		if err := db.WithContext(ctx).Table("user_account").Select("password", "password_version", "updated_at").Where("id = ?", accountID).Take(&saved).Error; err != nil || saved.Password != original.Password || saved.PasswordVersion != original.PasswordVersion || changed.UpdatedAt != saved.UpdatedAt.Format(timestampLayout) {
			t.Fatal("编辑响应未反映真实数据库时间，或改动了密码/版本")
		}
	}
	changed := decode(call("PUT", disabledPath, adminToken, `{"nickname":" Renamed ","phone":" ","email":" NEW@EXAMPLE.INVALID "}`, 200, 200))
	if changed.Status != 0 || changed.Online || changed.Phone != nil || changed.Email == nil || *changed.Email != "new@example.invalid" {
		t.Fatal("停用账号编辑或联系方式清空/规范化不正确")
	}
	// 加速真实 Redis 活动 TTL 到期；仍有效的用户会话不能使没有活动标记的列表项在线。
	const presence = "auth:presence:USER:9007199254740993"
	if ok, err := cache.PExpire(ctx, presence, time.Millisecond).Result(); err != nil || !ok {
		t.Fatal("未找到经过认证的活动状态")
	}
	waitCtx, cancel := context.WithTimeout(ctx, time.Second)
	defer cancel()
	tick := time.NewTicker(5 * time.Millisecond)
	defer tick.Stop()
waitForExpiry:
	for {
		select {
		case <-waitCtx.Done():
			t.Fatal("测试 Redis 活动状态没有按期过期")
		case <-tick.C:
			n, err := cache.Exists(waitCtx, presence).Result()
			if err != nil {
				t.Fatal("检查真实活动 TTL 失败")
			}
			if n == 0 {
				break waitForExpiry
			}
		}
	}
	rows = page("?keyword=111111&status=1", 1, 1, 10)
	if len(rows) != 1 || rows[0].Online {
		t.Fatal("活动状态过期后必须显示离线")
	}
	// 单账号编辑必须区分缺键和类型错误；列表的 MGET 在这两种情况下都会返回空元素。
	if _, err := cache.TxPipelined(ctx, func(p redis.Pipeliner) error {
		p.RPush(ctx, presence, "synthetic-wrong-type")
		p.Expire(ctx, presence, time.Minute)
		return nil
	}); err != nil {
		t.Fatal("准备在线键类型错误失败")
	}
	call("PUT", accountPath, adminToken, `{"nickname":"Unexpected update","email":"new-profile@example.invalid"}`, 500, 50000)
	rows = page("?keyword=111111", 1, 1, 10)
	if len(rows) != 1 || rows[0].Nickname == nil || *rows[0].Nickname != "Edited Profile" || rows[0].Phone == nil || *rows[0].Phone != "13800138000" || rows[0].Email != nil {
		t.Fatal("在线键类型错误必须回滚资料更新")
	}
	if err := cache.Del(ctx, presence, "auth:presence:USER:42").Err(); err != nil {
		t.Fatal("清理合成活动标记失败")
	}
}

// testManagedUserStatus 验证旧 Access 和 Refresh 在停用、再启用后都失效，只有新登录可用。
func testManagedUserStatus(t *testing.T, ctx context.Context, db *gorm.DB, adminToken string, old auth.TokenPair, password string, call settingsTestCall) {
	t.Helper()
	const accountID int64 = 9007199254740993
	const statusPath = "/api/sys-user/users/9007199254740993/status"
	const loginPath = "/api/user/auth/login"
	const refreshPath = "/api/user/auth/refresh"
	const mePath = "/api/user/me"
	body := func(fields map[string]string) string {
		t.Helper()
		encoded, err := json.Marshal(fields)
		if err != nil {
			t.Fatal("编码合成认证请求失败")
		}
		return string(encoded)
	}
	if old.AccessToken == "" || old.RefreshToken == "" {
		t.Fatal("未取得停用前的双 Token")
	}
	oldRefresh := body(map[string]string{"refreshToken": old.RefreshToken})
	// 上一组资料测试将邮箱换绑成了手机号；重新打开手机号渠道，避免把渠道关闭误判成账号停用。
	call("PUT", "/api/sys-user/auth-channels/phone", adminToken, `{"enabled":true,"codeEnabled":false}`, 200, 200)
	login := body(map[string]string{"targetType": "PHONE", "target": "13800138000", "password": password})
	call("POST", loginPath, "", login, 200, 200)
	call("GET", mePath, old.AccessToken, "", 200, 200)
	call("POST", refreshPath, "", oldRefresh, 200, 200)
	call("PATCH", statusPath, "", `{"status":0}`, 401, 40102)
	call("PATCH", statusPath, old.AccessToken, `{"status":0}`, 403, 40301)
	call("PATCH", "/api/sys-user/users/999999/status", adminToken, `{"status":0}`, 400, 40000)
	version := func(status int) int64 {
		t.Helper()
		var state struct {
			Status          int
			PasswordVersion int64
		}
		if err := db.WithContext(ctx).Table("user_account").Select("status", "password_version").Where("id = ?", accountID).Take(&state).Error; err != nil || state.Status != status {
			t.Fatal("普通用户实际状态与管理操作不符")
		}
		return state.PasswordVersion
	}
	before := version(1)
	for _, status := range []int{0, 0, 1} {
		payload := `{"status":0}`
		if status == 1 {
			payload = `{"status":1}`
		}
		if got := call("PATCH", statusPath, adminToken, payload, 200, 200); string(got) != "null" {
			t.Fatal("更新状态成功应返回 data:null")
		}
		before++
		if version(status) != before {
			t.Fatal("状态更新没有在数据库中同步推进凭据版本")
		}
		call("GET", mePath, old.AccessToken, "", 401, 40102)
		call("POST", refreshPath, "", oldRefresh, 401, 40104)
		if status == 0 {
			call("POST", loginPath, "", login, 403, 40303)
		}
	}
	var fresh auth.TokenPair
	if err := json.Unmarshal(call("POST", loginPath, "", login, 200, 200), &fresh); err != nil || fresh.AccessToken == "" || fresh.RefreshToken == "" {
		t.Fatal("启用后新登录未返回双 Token")
	}
	var user struct{ ID string }
	if err := json.Unmarshal(call("GET", mePath, fresh.AccessToken, "", 200, 200), &user); err != nil || user.ID != "9007199254740993" {
		t.Fatal("新凭据没有指向重新启用的账号")
	}
	call("POST", refreshPath, "", body(map[string]string{"refreshToken": fresh.RefreshToken}), 200, 200)
}
