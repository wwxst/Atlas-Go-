package settings

import (
	"context"
	"encoding/json"
	"errors"
	"strconv"
	"sync"
	"testing"
	"time"

	"gorm.io/gorm"

	"github.com/wwxst/Atlas-Go-/internal/platform/apperr"
)

// testTemplateSettings 在同一个独占迁移库/真实鉴权生命周期验证 CRUD，不发短信或修改云端。
func testTemplateSettings(t *testing.T, ctx context.Context, db *gorm.DB, adminToken, userToken string, call settingsTestCall) {
	t.Helper()
	const path = "/api/sys-user/sms-templates"
	encode := func(input any) string {
		t.Helper()
		data, err := json.Marshal(input)
		if err != nil {
			t.Fatal(err)
		}
		return string(data)
	}
	decode := func(data json.RawMessage) Template {
		t.Helper()
		var saved Template
		if err := json.Unmarshal(data, &saved); err != nil || saved.ID < 1 {
			t.Fatal("模板响应未包含数据库生成的数字 ID")
		}
		if _, err := time.Parse("2006-01-02T15:04:05.999999999", saved.UpdatedAt); err != nil {
			t.Fatal("模板时间未遵循 UTC LocalDateTime 契约")
		}
		return saved
	}
	page := func(query string) TemplatePage {
		t.Helper()
		var result TemplatePage
		if err := json.Unmarshal(call("GET", path+query, adminToken, "", 200, 200), &result); err != nil || result.Records == nil {
			t.Fatal("分页响应必须含真实 records 数组")
		}
		return result
	}
	call("GET", path, "", "", 401, 40102)
	call("GET", path, userToken, "", 403, 40301)
	initial := page("")
	if initial.Total != 0 || initial.Page != 1 || initial.PageSize != 20 || len(initial.Records) != 0 {
		t.Fatal("模板测试只允许空模板库及既有默认分页")
	}
	enabled := true
	input := templateInput{Provider: "aliyun", Name: " Template A ", TemplateCode: " CODE_1 ", Kind: "verification", Content: " Code: ${code} ", Variables: []string{"code"}, ReviewStatus: "approved", Enabled: &enabled}
	call("POST", path, userToken, encode(input), 403, 40301)
	a := decode(call("POST", path, adminToken, encode(input), 200, 200))
	if a.Name != "Template A" || a.TemplateCode != "CODE_1" || a.Content != "Code: ${code}" || !a.Enabled || len(a.Variables) != 1 || a.Variables[0] != "code" {
		t.Fatal("新增模板没有保存规范化内容")
	}
	call("POST", path, adminToken, encode(input), 400, 40000)
	input.Provider, input.Name, input.Kind, input.ReviewStatus = "tencent", "Template B", "notification", "pending"
	input.Variables, enabled = []string{}, false
	b := decode(call("POST", path, adminToken, encode(input), 200, 200))
	if b.ID == a.ID || b.Enabled || b.Variables == nil || len(b.Variables) != 0 {
		t.Fatal("跨服务商同编号、false 或空变量列表未正确保存")
	}
	filtered := page("?keyword=code_1&provider=tencent&kind=notification&reviewStatus=pending")
	if filtered.Total != 1 || len(filtered.Records) != 1 || filtered.Records[0].ID != b.ID {
		t.Fatal("关键词大小写或组合筛选错误")
	}
	if result := page("?keyword=%25"); result.Total != 2 {
		t.Fatal("未保留旧 LIKE 通配符语义")
	}
	if result := page("?page=100"); result.Total != 2 || len(result.Records) != 0 {
		t.Fatal("越过末页应返回真实总数和空数组")
	}
	// 同一 SQL 的 LOCALTIMESTAMP 一致，强制制造并列时间后核对 id DESC 稳定排序。
	if err := db.WithContext(ctx).Table("sms_template").Where("id IN ?", []int64{a.ID, b.ID}).Update("name", gorm.Expr("name")).Error; err != nil {
		t.Fatal(err)
	}
	if result := page("?pageSize=1"); result.Total != 2 || len(result.Records) != 1 || result.Records[0].ID != b.ID {
		t.Fatal("模板排序未按更新时间及 ID 降序")
	}
	// 冲突更新必须保留原记录，不能改写为另一个平台已登记的编号。
	input.Provider = "aliyun"
	call("PUT", path+"/"+strconv.FormatInt(b.ID, 10), adminToken, encode(input), 400, 40000)
	if row, err := (templateRepository{db: db}).find(ctx, b.ID); err != nil || row.Provider != "tencent" || row.Enabled {
		t.Fatal("唯一冲突更新没有回滚")
	}
	input.TemplateCode, input.Name, input.Content = "CODE_2", " Updated ", " Updated content "
	a = decode(call("PUT", path+"/"+strconv.FormatInt(a.ID, 10), adminToken, encode(input), 200, 200))
	if a.Enabled || a.Name != "Updated" || a.Content != "Updated content" || len(a.Variables) != 0 || a.ReviewStatus != "pending" || a.Kind != "notification" {
		t.Fatal("模板编辑没有完整替换字段或未保存 false")
	}
	raw, err := (templateRepository{db: db}).find(ctx, a.ID)
	if err != nil || raw.UpdatedAt.Format("2006-01-02T15:04:05.999999999") != a.UpdatedAt {
		t.Fatal("返回时间不是数据库触发器的实际值")
	}
	// 真实故障触发器分别注入写错误和写后数据损坏，均必须使整个编辑事务回滚。
	if err := db.WithContext(ctx).Exec(`CREATE FUNCTION atlas_test_template_failure() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
  IF NEW.name = 'synthetic-write-failure' THEN
    RAISE EXCEPTION 'synthetic template write failure';
  END IF;
  IF NEW.name = 'synthetic-read-failure' THEN
    NEW.variables_json := '{';
  END IF;
  RETURN NEW;
END; $$`).Error; err != nil {
		t.Fatal("准备模板故障函数失败")
	}
	if err := db.WithContext(ctx).Exec(`CREATE TRIGGER atlas_test_template_failure BEFORE UPDATE ON sms_template FOR EACH ROW EXECUTE FUNCTION atlas_test_template_failure()`).Error; err != nil {
		t.Fatal("准备模板故障触发器失败")
	}
	for _, name := range []string{"synthetic-write-failure", "synthetic-read-failure"} {
		input.Name = name
		call("PUT", path+"/"+strconv.FormatInt(a.ID, 10), adminToken, encode(input), 500, 50000)
		row, err := (templateRepository{db: db}).find(ctx, a.ID)
		if err != nil || row.Name != "Updated" || row.VariablesJSON != "[]" {
			t.Fatal("写入或写后读取失败没有回滚模板")
		}
	}
	for _, sql := range []string{"DROP TRIGGER atlas_test_template_failure ON sms_template", "DROP FUNCTION atlas_test_template_failure()"} {
		if err := db.WithContext(ctx).Exec(sql).Error; err != nil {
			t.Fatal(err)
		}
	}
	if err := db.WithContext(ctx).Table("sms_template").Where("id = ?", b.ID).Update("variables_json", "{").Error; err != nil {
		t.Fatal(err)
	}
	call("GET", path, adminToken, "", 500, 50000)
	if err := db.WithContext(ctx).Table("sms_template").Where("id = ?", b.ID).Update("variables_json", "[]").Error; err != nil {
		t.Fatal(err)
	}
	// 保留历史通知种子及 FK 语义，不为第一阶段未实现的通知 API 添加桩。
	var notificationID int64
	if err := db.WithContext(ctx).Table("message_notification").Select("id").Order("id ASC").Limit(1).Scan(&notificationID).Error; err != nil || notificationID < 1 {
		t.Fatal("未找到必须保留的通知种子")
	}
	var beforeCount int64
	if err := db.WithContext(ctx).Table("message_notification").Count(&beforeCount).Error; err != nil {
		t.Fatal(err)
	}
	if err := db.WithContext(ctx).Table("message_notification").Where("id = ?", notificationID).Update("sms_template_id", a.ID).Error; err != nil {
		t.Fatal(err)
	}
	idPath := path + "/" + strconv.FormatInt(a.ID, 10)
	if data := call("DELETE", idPath, adminToken, "", 200, 200); string(data) != "null" {
		t.Fatal("删除成功必须返回 data:null")
	}
	var notification struct {
		SMSTemplateID *int64 `gorm:"column:sms_template_id"`
	}
	if err := db.WithContext(ctx).Table("message_notification").Select("sms_template_id").Where("id = ?", notificationID).Take(&notification).Error; err != nil || notification.SMSTemplateID != nil {
		t.Fatal("删除模板没有原子置空历史通知外键")
	}
	var afterCount int64
	if err := db.WithContext(ctx).Table("message_notification").Count(&afterCount).Error; err != nil || afterCount != beforeCount {
		t.Fatal("删除模板不应删除通知数据")
	}
	call("DELETE", idPath, adminToken, "", 400, 40000)
	input.Name = "Valid"
	call("PUT", idPath, adminToken, encode(input), 400, 40000)
	call("DELETE", path+"/"+strconv.FormatInt(b.ID, 10), adminToken, "", 200, 200)

	// 真实并发重复登记只允许一个提交成功，由 PostgreSQL 唯一约束兜底。
	service := NewTemplateService(db)
	input.TemplateCode = "CONCURRENT_CODE"
	start := make(chan struct{})
	results := make(chan error, 2)
	var wg sync.WaitGroup
	for range 2 {
		wg.Go(func() { <-start; _, err := service.save(ctx, 0, input, true); results <- err })
	}
	close(start)
	wg.Wait()
	close(results)
	success, duplicate := 0, 0
	for err := range results {
		var appErr *apperr.Error
		switch {
		case err == nil:
			success++
		case errors.As(err, &appErr) && appErr.Code == 40000:
			duplicate++
		default:
			t.Fatal("并发重复登记返回意外错误")
		}
	}
	if result := page(""); success != 1 || duplicate != 1 || result.Total != 1 || len(result.Records) != 1 {
		t.Fatal("并发唯一性约束未保持一个有效模板")
	}
}
