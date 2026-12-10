package settings

import (
	"context"
	"encoding/json"
	"net/http"
	"strconv"
	"testing"
	"time"

	"github.com/redis/go-redis/v9"
	"golang.org/x/crypto/bcrypt"
	"gorm.io/gorm"

	"github.com/wwxst/Atlas-Go-/internal/auth"
)

const managedSystemsPath = "/api/sys-user/sys-users"
const managedSystemsAuthPath = "/api/sys-user/auth"
const renamedSystemUsername = "Renamed " // 末尾是必须保留的 U+00A0。

type systemManagementRecord struct {
	ID                                       int64
	Username, Nickname, CreatedAt, UpdatedAt string
	Avatar                                   *string
	Status                                   int
	Online                                   bool
}

func decodeSystemManagementRecord(t *testing.T, raw json.RawMessage) systemManagementRecord {
	t.Helper()
	var record systemManagementRecord
	if err := json.Unmarshal(raw, &record); err != nil || record.ID < 1 || record.CreatedAt == "" || record.UpdatedAt == "" {
		t.Fatal("系统账号响应必须包含数字 ID 和实际数据库时间")
	}
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(raw, &fields); err != nil || len(fields) != 8 {
		t.Fatal("系统账号响应字段不符合契约")
	}
	for _, field := range []string{"id", "username", "nickname", "avatar", "status", "online", "createdAt", "updatedAt"} {
		if fields[field] == nil {
			t.Fatalf("缺少展示字段 %s", field)
		}
	}
	return record
}

// testManagedSystems 用实际 HTTP 会话、迁移后的 identity 和 Redis 活动键验证管理边界。
func testManagedSystems(t *testing.T, ctx context.Context, db *gorm.DB, cache *redis.Client, router http.Handler, adminToken, userToken string, call settingsTestCall) {
	t.Helper()
	const path = managedSystemsPath
	const initialPassword = " isolated-system-pass "
	const createBody = `{"username":" Operator ","nickname":" Operations ","password":"` + initialPassword + `","status":1}`
	call("GET", path, "", "", 401, 40102)
	call("GET", path, userToken, "", 403, 40301)
	call("POST", path, userToken, createBody, 403, 40301)
	call("PUT", path+"/1", userToken, `{"username":"forbidden","nickname":"Forbidden"}`, 403, 40301)
	call("PATCH", path+"/1/status", userToken, `{"status":0}`, 403, 40301)
	call("PATCH", path+"/1/password", userToken, `{"password":"not-used-password"}`, 403, 40301)
	active := decodeSystemManagementRecord(t, call("POST", path, adminToken, createBody, 200, 200))
	inactive := decodeSystemManagementRecord(t, call("POST", path, adminToken, `{"username":"Dormant","nickname":"Inactive Profile","password":"isolated-disabled","status":0}`, 200, 200))
	if active.ID != 2 || active.Username != "Operator" || active.Nickname != "Operations" || active.Status != 1 || active.Online || active.Avatar != nil || inactive.ID != 3 || inactive.Status != 0 || inactive.Online {
		t.Fatal("创建未保留 identity、归一化资料、初始状态或空头像")
	}
	activePath := path + "/" + strconv.FormatInt(active.ID, 10)
	inactivePath := path + "/" + strconv.FormatInt(inactive.ID, 10)
	const presence = "auth:presence:SYS_USER:2"
	const inactivePresence = "auth:presence:SYS_USER:3"
	// 合成历史资料：同一较早创建时间和已有头像引用。这里只验 URL 契约，不模拟文件服务。
	if err := db.WithContext(ctx).Exec("UPDATE sys_user SET created_at = TIMESTAMP '2000-01-01 00:00:00.123456', avatar_file_id = 123 WHERE id IN (?, ?)", active.ID, inactive.ID).Error; err != nil {
		t.Fatal("准备历史测试资料失败")
	}
	if err := cache.Set(ctx, inactivePresence, "1", time.Minute).Err(); err != nil {
		t.Fatal("准备停用账号的活动标志失败")
	}
	call("POST", managedSystemsAuthPath+"/login", "", `{"username":"Dormant","password":"isolated-disabled"}`, 403, 40302)
	call("POST", managedSystemsAuthPath+"/login", "", `{"username":"operator","password":"isolated-system-pass"}`, 401, 40101)
	pair := managedSystemsLogin(t, call, "operator", initialPassword)
	page := func(query string, total, number, size int) []systemManagementRecord {
		t.Helper()
		var data struct {
			Total, Page, PageSize int
			Records               []json.RawMessage
		}
		if err := json.Unmarshal(call("GET", path+query, adminToken, "", 200, 200), &data); err != nil || data.Total != total || data.Page != number || data.PageSize != size || data.Records == nil {
			t.Fatal("系统账号分页结构或总数错误")
		}
		rows := make([]systemManagementRecord, len(data.Records))
		for i, row := range data.Records {
			rows[i] = decodeSystemManagementRecord(t, row)
		}
		return rows
	}
	rows := page("", 3, 1, 10)
	if len(rows) != 3 || rows[0].ID != 1 || rows[1].ID != active.ID || !rows[1].Online || rows[1].Avatar == nil || *rows[1].Avatar != "/files/123" || rows[2].ID != inactive.ID || rows[2].Online {
		t.Fatal("系统用户默认顺序、头像引用或在线状态错误")
	}
	rows = page("?createdAtOrder=asc&page=2&pageSize=1", 3, 2, 1)
	if len(rows) != 1 || rows[0].ID != inactive.ID {
		t.Fatal("升序分页未按创建时间、主键排序")
	}
	rows = page("?createdAtOrder=desc", 3, 1, 10)
	if len(rows) != 3 || rows[0].ID != 1 || rows[1].ID != inactive.ID || rows[2].ID != active.ID {
		t.Fatal("降序时同一创建时间未按主键倒序")
	}
	rows = page("?keyword=pRoFiLe&status=0", 1, 1, 10)
	if len(rows) != 1 || rows[0].ID != inactive.ID {
		t.Fatal("昵称模糊搜索与状态筛选错误")
	}
	if rows := page("?keyword=oPeRaToR&status=0", 0, 1, 10); len(rows) != 0 {
		t.Fatal("不匹配状态的搜索不能返回记录")
	}
	if rows := page("?page=2147483647&pageSize=100", 3, 2147483647, 100); len(rows) != 0 {
		t.Fatal("大页码未返回空数组")
	}
	// 空隔离库已分配 ID 1–3；下一次创建在线回显故障时，不能留下新账号。
	const newPresence = "auth:presence:SYS_USER:4"
	if _, err := cache.TxPipelined(ctx, func(p redis.Pipeliner) error {
		p.RPush(ctx, newPresence, "synthetic-wrong-type")
		p.Expire(ctx, newPresence, time.Minute)
		return nil
	}); err != nil {
		t.Fatal("准备创建回显故障失败")
	}
	call("POST", path, adminToken, `{"username":"rollback","nickname":"Not created","password":"isolated-rollback","status":1}`, 500, 50000)
	if rows := page("?keyword=rollback", 0, 1, 10); len(rows) != 0 {
		t.Fatal("在线查询故障后不应保存新账号")
	}
	if err := cache.Del(ctx, newPresence).Err(); err != nil {
		t.Fatal("清理创建测试的活动标记失败")
	}
	call("POST", path, adminToken, `{"username":"operator","nickname":"Duplicate","password":"isolated-duplicate","status":1}`, 400, 40000)
	call("PUT", activePath, adminToken, `{"username":"DORMANT","nickname":"Not saved"}`, 400, 40000)
	call("PUT", path+"/999999", adminToken, `{"username":"absent","nickname":"Absent"}`, 400, 40000)
	if _, err := cache.TxPipelined(ctx, func(p redis.Pipeliner) error {
		p.Del(ctx, presence)
		p.RPush(ctx, presence, "synthetic-wrong-type")
		p.Expire(ctx, presence, time.Minute)
		return nil
	}); err != nil {
		t.Fatal("准备活动键类型错误失败")
	}
	call("PUT", activePath, adminToken, `{"username":"not-saved","nickname":"Not saved"}`, 500, 50000)
	rows = page("?keyword=operator", 1, 1, 10)
	if len(rows) != 1 || rows[0].Nickname != "Operations" {
		t.Fatal("写后在线查询故障必须回滚，冲突也不能部分更新资料")
	}
	if err := cache.Del(ctx, presence, inactivePresence).Err(); err != nil {
		t.Fatal("清理合成活动标记失败")
	}
	call("GET", managedSystemsAuthPath+"/me", pair.AccessToken, "", 200, 200)
	changed := decodeSystemManagementRecord(t, call("PUT", activePath, adminToken, `{"username":" Renamed  ","nickname":" Edited ","status":0,"password":"must-not-change","authVersion":99,"avatarFileId":999}`, 200, 200))
	if changed.ID != active.ID || changed.Username != renamedSystemUsername || changed.Nickname != "Edited" || changed.Status != 1 || !changed.Online || changed.Avatar == nil || *changed.Avatar != "/files/123" || changed.CreatedAt != "2000-01-01T00:00:00.123456" {
		t.Fatal("编辑修改了不允许变更的字段、旧用户名中的非 ASCII 空格，或未回显实际资料")
	}
	rows = page("?keyword=%20Renamed%C2%A0%20", 1, 1, 10)
	if len(rows) != 1 || rows[0].ID != active.ID {
		t.Fatal("系统用户列表未按旧端规则保留关键词中的不换行空格")
	}
	if rows := page("?keyword=Dormant%C2%A0", 0, 1, 10); len(rows) != 0 {
		t.Fatal("关键词中的不换行空格不能被折叠为无空格匹配")
	}
	var saved struct {
		Password    string
		AuthVersion int64
		UpdatedAt   time.Time
	}
	if err := db.WithContext(ctx).Table("sys_user").Select("password", "auth_version", "updated_at").Where("id = ?", active.ID).Take(&saved).Error; err != nil || saved.AuthVersion != 0 || changed.UpdatedAt != saved.UpdatedAt.Format("2006-01-02T15:04:05.999999999") || bcrypt.CompareHashAndPassword([]byte(saved.Password), []byte(initialPassword)) != nil {
		t.Fatal("编辑不应改密码或版本，响应必须回显数据库更新时间")
	}
	changed = decodeSystemManagementRecord(t, call("PUT", inactivePath, adminToken, `{"username":"Dormant","nickname":"Edited Disabled"}`, 200, 200))
	if changed.Status != 0 || changed.Online || changed.Nickname != "Edited Disabled" {
		t.Fatal("应允许编辑停用账号且保持离线")
	}
	testManagedSystemRevocation(t, ctx, db, router, adminToken, pair, active.ID, activePath, initialPassword, call)
	// 模拟导入显式 ID 后序列落后，不改序列本身；未重复的用户名遇到主键碰撞应报依赖错误。
	if err := db.WithContext(ctx).Exec(`INSERT INTO sys_user (id, username, nickname, password, status)
SELECT (SELECT last_value + 1 FROM sys_user_id_seq), 'imported-fixture', 'Imported fixture', password, 0 FROM sys_user WHERE id = ?`, active.ID).Error; err != nil {
		t.Fatal("准备主键冲突测试资料失败")
	}
	call("POST", path, adminToken, `{"username":"unused","nickname":"New profile","password":"isolated-unused","status":1}`, 500, 50000)
	if rows := page("?keyword=unused", 0, 1, 10); len(rows) != 0 {
		t.Fatal("主键冲突后不应保存账号")
	}
	t.Log("系统用户管理：真实 PostgreSQL/Redis 分页、表单、事务回滚与 Access/Refresh 失效验证完成")
	t.Log("系统用户管理：确认真实行锁下的并发撤销及主键冲突分类通过")
}

func managedSystemsLogin(t *testing.T, call settingsTestCall, username, password string) auth.TokenPair {
	t.Helper()
	body, err := json.Marshal(map[string]string{"username": username, "password": password})
	if err != nil {
		t.Fatal("编码合成账号登录请求失败")
	}
	var pair auth.TokenPair
	if err := json.Unmarshal(call("POST", managedSystemsAuthPath+"/login", "", string(body), 200, 200), &pair); err != nil || pair.AccessToken == "" || pair.RefreshToken == "" {
		t.Fatal("测试系统用户未签发会话")
	}
	return pair
}

// 状态写入和重置密码在真实认证链上撤销 Access 与 Refresh，而不仅检查数据库字段。
func testManagedSystemRevocation(t *testing.T, ctx context.Context, db *gorm.DB, router http.Handler, adminToken string, pair auth.TokenPair, id int64, target, password string, call settingsTestCall) {
	t.Helper()
	assertNull := func(data json.RawMessage) {
		t.Helper()
		if string(data) != "null" {
			t.Fatal("状态和密码操作成功必须返回 data:null")
		}
	}
	assertCredentials := func(tokens auth.TokenPair, valid bool) {
		t.Helper()
		body := `{"refreshToken":` + strconv.Quote(tokens.RefreshToken) + `}`
		if valid {
			call("GET", managedSystemsAuthPath+"/me", tokens.AccessToken, "", 200, 200)
			call("POST", managedSystemsAuthPath+"/refresh", "", body, 200, 200)
			return
		}
		call("GET", managedSystemsAuthPath+"/me", tokens.AccessToken, "", 401, 40102)
		call("POST", managedSystemsAuthPath+"/refresh", "", body, 401, 40104)
	}
	call("PATCH", managedSystemsPath+"/1/status", adminToken, `{"status":0}`, 400, 40000)
	// ID 1 的拒绝不能撤销正在使用的管理员会话。
	call("GET", managedSystemsAuthPath+"/me", adminToken, "", 200, 200)
	call("PATCH", managedSystemsPath+"/999999/status", adminToken, `{"status":1}`, 400, 40000)
	call("PATCH", managedSystemsPath+"/999999/password", adminToken, `{"password":"isolated-absent"}`, 400, 40000)
	assertCredentials(pair, true)
	assertNull(call("PATCH", target+"/status", adminToken, `{"status":1}`, 200, 200))
	assertCredentials(pair, false)
	beforeDisable := managedSystemsLogin(t, call, renamedSystemUsername, password)
	assertNull(call("PATCH", target+"/status", adminToken, `{"status":0}`, 200, 200))
	assertCredentials(beforeDisable, false)
	loginWithOldPassword := `{"username":` + strconv.Quote(renamedSystemUsername) + `,"password":` + strconv.Quote(password) + `}`
	call("POST", managedSystemsAuthPath+"/login", "", loginWithOldPassword, 403, 40302)
	assertNull(call("PATCH", target+"/status", adminToken, `{"status":1}`, 200, 200))
	assertCredentials(beforeDisable, false)
	beforeReset := managedSystemsLogin(t, call, renamedSystemUsername, password)
	call("PATCH", target+"/password", adminToken, `{"password":"`+"bad\xff-password"+`"}`, 400, 40000)
	call("PATCH", target+"/password", adminToken, `{"password":"synthetic-\uD800-pass"}`, 400, 40000)
	assertCredentials(beforeReset, true)
	const newPassword = " isolated-system-reset "
	assertNull(call("PATCH", target+"/password", adminToken, `{"password":"`+newPassword+`"}`, 200, 200))
	assertCredentials(beforeReset, false)
	call("POST", managedSystemsAuthPath+"/login", "", loginWithOldPassword, 401, 40101)
	beforeConcurrent := managedSystemsLogin(t, call, renamedSystemUsername, newPassword)
	assertCredentials(beforeConcurrent, true)
	var state struct {
		Status      int
		AuthVersion int64
	}
	if err := db.WithContext(ctx).Table("sys_user").Select("status", "auth_version").Where("id = ?", id).Take(&state).Error; err != nil || state.Status != 1 || state.AuthVersion != 4 {
		t.Fatal("三次状态写入和一次重置应各递增一次认证版本")
	}
	testConcurrentSystemRevocation(t, ctx, db, router, adminToken, id, target)
	assertCredentials(beforeConcurrent, false)
}
