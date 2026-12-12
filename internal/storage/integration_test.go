package storage

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"image"
	"image/color"
	"image/png"
	"io"
	"log/slog"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"sync"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"gorm.io/gorm"

	"github.com/wwxst/Atlas-Go-/internal/auth"
	"github.com/wwxst/Atlas-Go-/internal/config"
	"github.com/wwxst/Atlas-Go-/internal/platform/apperr"
	"github.com/wwxst/Atlas-Go-/internal/platform/cache"
	"github.com/wwxst/Atlas-Go-/internal/platform/database"
)

// fakeOSS 只模拟 OSS 协议结果，验证业务规则；不访问外部网络。
type fakeOSS struct {
	mu       sync.Mutex
	buckets  []Bucket
	acl      map[string]string
	objects  map[string][]byte
	failPut  bool
	failList bool
}

func newFakeOSS() *fakeOSS {
	return &fakeOSS{acl: map[string]string{}, objects: map[string][]byte{}}
}

func (f *fakeOSS) addBucket(name, region, acl string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.buckets = append(f.buckets, Bucket{BucketName: name, RegionID: region})
	f.acl[name] = acl
}

func (f *fakeOSS) ListBuckets(context.Context, Credentials) ([]Bucket, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.failList {
		return nil, errors.New("synthetic list failure")
	}
	return append([]Bucket(nil), f.buckets...), nil
}

func (f *fakeOSS) CheckAccess(_ context.Context, target Space, _ Credentials) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	for _, bucket := range f.buckets {
		if bucket.BucketName == target.BucketName && bucket.RegionID == target.RegionID {
			return nil
		}
	}
	return apperr.New(http.StatusBadRequest, 40000, "Bucket 实际地域与选择的地域不一致")
}

func (f *fakeOSS) Validate(ctx context.Context, target Space, creds Credentials) error {
	if err := f.CheckAccess(ctx, target, creds); err != nil {
		return err
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.acl[target.BucketName] != "public-read" {
		return apperr.New(http.StatusBadRequest, 40000, "头像空间必须使用公共读权限")
	}
	return nil
}

func (f *fakeOSS) Put(target Space, _ Credentials, key string, data []byte, _ string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.failPut {
		return errors.New("synthetic put failure")
	}
	f.objects[target.BucketName+"/"+key] = append([]byte(nil), data...)
	return nil
}

func (f *fakeOSS) Delete(target Space, _ Credentials, key string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	delete(f.objects, target.BucketName+"/"+key)
	return nil
}

// relocateBucket 模拟云端 Bucket 地域变化。
func (f *fakeOSS) relocateBucket(name, region string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	for i := range f.buckets {
		if f.buckets[i].BucketName == name {
			f.buckets[i].RegionID = region
		}
	}
}

// removeBucket 模拟云端已不存在的 Bucket，用于隔离 ACL 拒绝场景与后续同步。
func (f *fakeOSS) removeBucket(name string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	filtered := f.buckets[:0]
	for _, bucket := range f.buckets {
		if bucket.BucketName != name {
			filtered = append(filtered, bucket)
		}
	}
	f.buckets = filtered
	delete(f.acl, name)
}

func (f *fakeOSS) objectCount() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.objects)
}

// TestStorageIntegration 使用独占空库、真实 Redis 和 HTTP 生命周期验证头像与空间管理。
func TestStorageIntegration(t *testing.T) {
	dsn, addr := os.Getenv("ATLAS_TEST_STORAGE_DATABASE_URL"), os.Getenv("ATLAS_TEST_REDIS_ADDR")
	if dsn == "" || addr == "" {
		t.Skip("需要独占已迁移 storage 测试库及 Redis")
	}
	ctx, cancel := context.WithTimeout(t.Context(), 60*time.Second)
	defer cancel()
	db, err := database.New(ctx, config.DatabaseConfig{URL: dsn, ConnectTimeout: 3 * time.Second, MaxOpenConns: 6, MaxIdleConns: 2, ConnMaxLifetime: time.Minute})
	if err != nil {
		t.Fatal("连接 storage 测试库失败")
	}
	sqlDB, err := db.DB()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = sqlDB.Close() })
	for _, table := range []string{"sys_user", "user_account", "storage_space", "storage_file"} {
		var count int64
		if err := db.WithContext(ctx).Table(table).Count(&count).Error; err != nil || count != 0 {
			t.Fatalf("测试只允许独占空库：%s 非空", table)
		}
	}
	cacheClient, err := cache.NewClient(ctx, config.RedisConfig{Addr: addr, DB: 14, DialTimeout: time.Second, ReadTimeout: time.Second, WriteTimeout: time.Second})
	if err != nil {
		t.Fatal("连接测试 Redis 失败")
	}
	t.Cleanup(func() { _ = cacheClient.Close() })
	const adminPassword = " isolated-storage-admin "
	if err := auth.BootstrapAdmin(ctx, db, "storage-admin", "存储管理员", adminPassword); err != nil {
		t.Fatal("准备测试管理员失败")
	}
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	cfg := config.AuthConfig{Issuer: "web-project", AccessTTL: time.Minute, RefreshTTL: time.Hour, RateWindow: time.Minute, MaxConcurrent: 2, MaxByIP: 200, MaxByAccount: 50, CredentialKey: testKey}
	authService := auth.NewService(db, cacheClient, cfg, make([]byte, 32), logger)
	adminPair, err := authService.LoginSystem(ctx, "127.0.0.1", "storage-admin", adminPassword)
	if err != nil {
		t.Fatal("测试管理员登录失败")
	}
	oss := newFakeOSS()
	uploadRoot := t.TempDir()
	service, err := NewServiceWithOSS(db, uploadRoot, testKey, logger, oss)
	if err != nil {
		t.Fatal(err)
	}
	gin.SetMode(gin.TestMode)
	router := gin.New()
	if err := router.SetTrustedProxies(nil); err != nil {
		t.Fatal(err)
	}
	authHandler := auth.Register(router, authService, logger)
	systemGroup := router.Group("/api/sys-user", authHandler.Require(auth.System))
	authHandler.RegisterSystemManagement(systemGroup, service)
	Register(systemGroup, service, logger)
	RegisterPublic(router, service, logger)
	call := newCaller(t, ctx, router, adminPair.AccessToken)

	// 权限边界：无 Token 不能访问存储管理；文件读取是公开入口。
	anon := newCaller(t, ctx, router, "")
	anon.raw(http.MethodGet, "/api/sys-user/storage/settings", "", 401, 40102)
	anon.raw(http.MethodPost, "/api/sys-user/sys-users/1/avatar", "", 401, 40102)
	anon.raw(http.MethodDelete, "/api/sys-user/sys-users/2", "", 401, 40102)

	// 初始为本地存储且未配置凭据。
	var settings SettingsVO
	call.data(http.MethodGet, "/api/sys-user/storage/settings", "", 200, &settings)
	if settings.StorageType != "local" {
		t.Fatal("初始存储方式必须是 local")
	}
	var credentials CredentialsVO
	call.data(http.MethodGet, "/api/sys-user/storage/oss/credentials", "", 200, &credentials)
	if credentials.Configured {
		t.Fatal("初始凭据不应显示已配置")
	}

	// 创建两个系统用户用于头像与删除场景。
	var first struct {
		ID     int64   `json:"id"`
		Avatar *string `json:"avatar"`
	}
	call.data(http.MethodPost, "/api/sys-user/sys-users", `{"username":"Avatar User","nickname":"头像用户","password":"isolated-avatar","status":1}`, 200, &first)
	if first.ID < 2 || first.Avatar != nil {
		t.Fatal("创建测试账号失败或初始头像不为空")
	}
	var secondUser struct {
		ID int64 `json:"id"`
	}
	call.data(http.MethodPost, "/api/sys-user/sys-users", `{"username":"Delete User","nickname":"删除用户","password":"isolated-delete","status":1}`, 200, &secondUser)
	if secondUser.ID < 3 {
		t.Fatal("创建第二个测试账号失败")
	}
	firstPath := "/api/sys-user/sys-users/" + strconv.FormatInt(first.ID, 10)
	secondPath := "/api/sys-user/sys-users/" + strconv.FormatInt(secondUser.ID, 10)

	// 头像上传：真实 PNG 内容，返回 /files/{id}。
	avatarPNG := makePNG(t, 12, 12)
	var afterUpload struct {
		Avatar *string `json:"avatar"`
	}
	call.upload(firstPath+"/avatar", "avatar.png", avatarPNG, 200, &afterUpload)
	if afterUpload.Avatar == nil {
		t.Fatal("上传后未返回头像地址")
	}
	firstFileID := fileID(t, *afterUpload.Avatar)
	filePath := "/files/" + strconv.FormatInt(firstFileID, 10)
	body, headers := call.file(http.MethodGet, filePath, 200)
	if !bytes.Equal(body, avatarPNG) || headers.Get("Content-Type") != "image/png" || headers.Get("X-Content-Type-Options") != "nosniff" {
		t.Fatal("本地头像内容、MIME 或 nosniff 头不正确")
	}
	if headers.Get("Content-Length") != strconv.Itoa(len(avatarPNG)) {
		t.Fatal("本地头像 Content-Length 不正确")
	}
	headBody, headHeaders := call.file(http.MethodHead, filePath, 200)
	if len(headBody) != 0 || headHeaders.Get("Content-Length") != strconv.Itoa(len(avatarPNG)) {
		t.Fatal("HEAD 必须返回长度且无响应体")
	}
	var record struct {
		Provider    string
		SpaceID     *int64
		StorageKey  string
		ContentType string
		SizeBytes   int64
	}
	if err := db.WithContext(ctx).Table("storage_file").Select("provider", "space_id", "storage_key", "content_type", "size_bytes").Where("id = ?", firstFileID).Take(&record).Error; err != nil ||
		record.Provider != "local" || record.SpaceID != nil || record.ContentType != "image/png" || record.SizeBytes != int64(len(avatarPNG)) || record.StorageKey[:8] != "avatars/" {
		t.Fatalf("文件记录不符合本地存储约束：%+v", record)
	}
	if _, err := os.Stat(uploadRoot + "/" + record.StorageKey); err != nil {
		t.Fatal("本地物理文件未写入")
	}

	// 非法内容、伪造后缀、截断、超限大小和不存在用户都被拒绝，且不留下文件。
	for name, data := range map[string][]byte{
		"text.png":  []byte("plain text pretending to be an image"),
		"truncated": avatarPNG[:len(avatarPNG)/2],
		"oversize":  append(make([]byte, maxAvatarBytes), avatarPNG...),
	} {
		call.upload(firstPath+"/avatar", name, data, 400, nil)
	}
	call.upload("/api/sys-user/sys-users/999999/avatar", "avatar.png", avatarPNG, 400, nil)
	var fileCount int64
	if err := db.WithContext(ctx).Table("storage_file").Count(&fileCount).Error; err != nil || fileCount != 1 {
		t.Fatal("失败上传不应留下文件记录")
	}

	// 替换头像后旧文件记录与物理文件都被清理。
	secondPNG := makePNG(t, 20, 20)
	var afterReplace struct {
		Avatar *string `json:"avatar"`
	}
	call.upload(firstPath+"/avatar", "avatar.jpg", secondPNG, 200, &afterReplace)
	if afterReplace.Avatar == nil {
		t.Fatal("替换头像未返回地址")
	}
	secondFileID := fileID(t, *afterReplace.Avatar)
	if secondFileID == firstFileID {
		t.Fatal("替换头像必须生成新文件记录")
	}
	if err := db.WithContext(ctx).Table("storage_file").Where("id = ?", firstFileID).Take(&record).Error; !errors.Is(err, gorm.ErrRecordNotFound) {
		t.Fatal("旧头像记录未清理")
	}
	if _, err := os.Stat(uploadRoot + "/" + record.StorageKey); err == nil {
		t.Fatal("旧头像物理文件未清理")
	}
	call.file(http.MethodGet, "/files/"+strconv.FormatInt(firstFileID, 10), 404)

	// 物理删除失败必须保留元数据，不能伪装成已删除。
	var beforeDeleteFailure struct {
		Avatar *string `json:"avatar"`
	}
	call.upload(firstPath+"/avatar", "avatar.png", makePNG(t, 24, 24), 200, &beforeDeleteFailure)
	blockedID := fileID(t, *beforeDeleteFailure.Avatar)
	var blockedKey struct{ StorageKey string }
	if err := db.WithContext(ctx).Table("storage_file").Select("storage_key").Where("id = ?", blockedID).Take(&blockedKey).Error; err != nil {
		t.Fatal("读取待删除文件记录失败")
	}
	// 把物理文件替换成非空目录，使 os.Remove 返回非空错误而非“文件不存在”。
	stalePath := filepath.Join(uploadRoot, filepath.FromSlash(blockedKey.StorageKey))
	if err := os.Remove(stalePath); err != nil {
		t.Fatal("移除测试头像文件失败")
	}
	if err := os.MkdirAll(filepath.Join(stalePath, "keep"), 0o700); err != nil {
		t.Fatal("准备删除失败场景失败")
	}
	if err := service.Delete(ctx, blockedID); err == nil {
		t.Fatal("物理删除失败必须返回错误")
	}
	var retained int64
	if err := db.WithContext(ctx).Table("storage_file").Where("id = ?", blockedID).Count(&retained).Error; err != nil || retained != 1 {
		t.Fatal("物理删除失败后元数据被错误删除")
	}
	if err := os.RemoveAll(stalePath); err != nil {
		t.Fatal("清理删除失败场景失败")
	}
	if err := service.Delete(ctx, blockedID); err != nil {
		t.Fatal("清理测试头像失败")
	}

	// 切换到 OSS：缺少凭据、非法方式、非法凭据都必须拒绝。
	call.raw(http.MethodPut, "/api/sys-user/storage/settings", `{"storageType":"aliyun"}`, 400, 40000)
	call.raw(http.MethodPut, "/api/sys-user/storage/settings", `{"storageType":"s3"}`, 400, 40000)
	for _, body := range []string{`{"accessKeyId":"","accessKeySecret":"x"}`, `{"accessKeyId":"id","accessKeySecret":"密钥"}`, `{"accessKeyId":"id"}`, `{"accessKeyId":"a b","accessKeySecret":"secret"}`} {
		call.raw(http.MethodPut, "/api/sys-user/storage/oss/credentials", body, 400, 40000)
	}
	oss.failList = true
	call.raw(http.MethodPut, "/api/sys-user/storage/oss/credentials", `{"accessKeyId":"LTAI-test","accessKeySecret":"synthetic-secret"}`, 500, 50000)
	oss.failList = false
	var credentialStatus CredentialsVO
	call.data(http.MethodPut, "/api/sys-user/storage/oss/credentials", `{"accessKeyId":"LTAI-test","accessKeySecret":"synthetic-secret"}`, 200, &credentialStatus)
	if !credentialStatus.Configured {
		t.Fatal("保存凭据后必须显示已配置")
	}
	var stored struct{ ConfigValue string }
	if err := db.WithContext(ctx).Table("sys_config").Select("config_value").Where("config_key = ?", configSecret).Take(&stored).Error; err != nil || stored.ConfigValue == "synthetic-secret" || stored.ConfigValue == "" {
		t.Fatal("OSS Secret 未加密保存")
	}
	if raw := string(call.data(http.MethodGet, "/api/sys-user/storage/oss/credentials", "", 200, nil)); bytes.Contains([]byte(raw), []byte("synthetic-secret")) || bytes.Contains([]byte(raw), []byte("LTAI-test")) {
		t.Fatal("凭据查询回传了明文或 AccessKeyId")
	}
	// 空间绑定：ACL 必须公共读，地域必须真实一致。
	oss.addBucket("atlas-private", "oss-cn-shanghai", "private")
	oss.addBucket("atlas-avatars", "oss-cn-shanghai", "public-read")
	oss.addBucket("atlas-other", "oss-cn-beijing", "public-read")
	call.raw(http.MethodPost, "/api/sys-user/storage/spaces", `{"bucketName":"atlas-private","regionId":"cn-shanghai","accessPermission":"public-read"}`, 400, 40000)
	// 私有 Bucket 只用于 ACL 拒绝场景；同步会绑定全部云端 Bucket，因此先移除以隔离后续断言。
	oss.removeBucket("atlas-private")
	call.raw(http.MethodPost, "/api/sys-user/storage/spaces", `{"bucketName":"atlas-avatars","regionId":"cn-beijing","accessPermission":"public-read"}`, 400, 40000)
	call.raw(http.MethodPost, "/api/sys-user/storage/spaces", `{"bucketName":"atlas-avatars","regionId":"cn-shanghai","accessPermission":"public-read-write"}`, 400, 40000)
	call.raw(http.MethodPost, "/api/sys-user/storage/spaces", `{"bucketName":"atlas-avatars","regionId":"cn-shanghai","accessPermission":"public-read","accessKeyId":"LTAI-test"}`, 400, 40000)
	var space SpaceVO
	call.data(http.MethodPost, "/api/sys-user/storage/spaces", `{"bucketName":"atlas-avatars","regionId":"cn-shanghai","accessPermission":"public-read"}`, 200, &space)
	if space.BucketName != "atlas-avatars" || space.RegionID != "oss-cn-shanghai" || space.IsDefault || space.AccessDomain != nil || space.CreatedAt == "" {
		t.Fatalf("绑定空间返回不正确：%+v", space)
	}
	call.raw(http.MethodPost, "/api/sys-user/storage/spaces", `{"bucketName":"atlas-avatars","regionId":"cn-shanghai","accessPermission":"public-read"}`, 400, 40000)
	var other SpaceVO
	call.data(http.MethodPost, "/api/sys-user/storage/spaces", `{"bucketName":"atlas-other","regionId":"cn-beijing","accessPermission":"public-read"}`, 200, &other)
	// 未选择默认空间时不能启用 OSS。
	call.raw(http.MethodPut, "/api/sys-user/storage/settings", `{"storageType":"aliyun"}`, 400, 40000)
	call.data(http.MethodPut, "/api/sys-user/storage/spaces/"+strconv.FormatInt(space.ID, 10)+"/default", "", 200, nil)
	call.raw(http.MethodPut, "/api/sys-user/storage/settings", `{"storageType":"aliyun"}`, 200, 200)

	// OSS 头像：写入云端对象，访问 302 到 HTTPS 域名，记录保留原 provider。
	ossAvatar := makePNG(t, 16, 16)
	var ossUser struct {
		Avatar *string `json:"avatar"`
	}
	call.upload(firstPath+"/avatar", "avatar.png", ossAvatar, 200, &ossUser)
	if ossUser.Avatar == nil {
		t.Fatal("OSS 头像上传未返回地址")
	}
	ossFileID := fileID(t, *ossUser.Avatar)
	var ossRecord struct {
		Provider   string
		SpaceID    *int64
		StorageKey string
	}
	if err := db.WithContext(ctx).Table("storage_file").Select("provider", "space_id", "storage_key").Where("id = ?", ossFileID).Take(&ossRecord).Error; err != nil ||
		ossRecord.Provider != "aliyun" || ossRecord.SpaceID == nil || *ossRecord.SpaceID != space.ID {
		t.Fatal("OSS 文件记录未保存 provider 与空间")
	}
	if oss.objectCount() != 1 {
		t.Fatal("OSS 对象未写入")
	}
	_, redirectHeaders := call.fileRaw(http.MethodGet, "/files/"+strconv.FormatInt(ossFileID, 10), 302)
	if redirectHeaders.Get("Location") != "https://atlas-avatars.oss-cn-shanghai.aliyuncs.com/"+ossRecord.StorageKey || redirectHeaders.Get("X-Content-Type-Options") != "nosniff" {
		t.Fatalf("OSS 头像重定向不正确：%q", redirectHeaders.Get("Location"))
	}
	// 自定义域名仅用于跳转，且必须 HTTPS。
	call.raw(http.MethodPatch, "/api/sys-user/storage/spaces/"+strconv.FormatInt(space.ID, 10)+"/domain", `{"accessDomain":"http://files.example.com"}`, 400, 40000)
	var withDomain SpaceVO
	call.data(http.MethodPatch, "/api/sys-user/storage/spaces/"+strconv.FormatInt(space.ID, 10)+"/domain", `{"accessDomain":"https://FILES.example.com/"}`, 200, &withDomain)
	if withDomain.AccessDomain == nil || *withDomain.AccessDomain != "https://files.example.com" {
		t.Fatal("自定义域名未规范化")
	}
	if _, headers := call.fileRaw(http.MethodGet, "/files/"+strconv.FormatInt(ossFileID, 10), 302); headers.Get("Location") != "https://files.example.com/"+ossRecord.StorageKey {
		t.Fatal("自定义域名未用于重定向")
	}
	// OSS 写入失败时不留下文件记录或云端对象。
	oss.failPut = true
	call.upload(firstPath+"/avatar", "avatar.png", makePNG(t, 18, 18), 500, nil)
	oss.failPut = false
	var afterPutFailure int64
	if err := db.WithContext(ctx).Table("storage_file").Count(&afterPutFailure).Error; err != nil || afterPutFailure != 1 {
		t.Fatalf("OSS 写入失败后残留文件记录：%d", afterPutFailure)
	}
	if oss.objectCount() != 1 {
		t.Fatalf("OSS 写入失败后残留对象：%d", oss.objectCount())
	}
	// 遗留数据中空间缺失时，公开入口仍按契约返回 404 而不是参数错误。
	var orphan struct{ ID int64 }
	if err := db.WithContext(ctx).Raw(`INSERT INTO storage_file (provider, space_id, storage_key, content_type, size_bytes) VALUES ('aliyun', 999999, 'avatars/orphan.png', 'image/png', 1) RETURNING id`).Scan(&orphan).Error; err != nil {
		t.Fatal("准备孤儿文件测试数据失败")
	}
	call.file(http.MethodGet, "/files/"+strconv.FormatInt(orphan.ID, 10), 404)
	if err := db.WithContext(ctx).Exec(`DELETE FROM storage_file WHERE id = ?`, orphan.ID).Error; err != nil {
		t.Fatal("清理孤儿文件测试数据失败")
	}

	// 默认空间不能删除；仍有文件引用的非默认空间也不能删除。
	call.raw(http.MethodDelete, "/api/sys-user/storage/spaces/"+strconv.FormatInt(space.ID, 10), "", 400, 40000)
	if err := db.WithContext(ctx).Exec(`INSERT INTO storage_file (provider, space_id, storage_key, content_type, size_bytes) VALUES ('aliyun', ?, 'avatars/referenced.png', 'image/png', 1)`, other.ID).Error; err != nil {
		t.Fatal("准备引用空间测试数据失败")
	}
	call.raw(http.MethodDelete, "/api/sys-user/storage/spaces/"+strconv.FormatInt(other.ID, 10), "", 400, 40000)
	if err := db.WithContext(ctx).Exec(`DELETE FROM storage_file WHERE storage_key = 'avatars/referenced.png'`).Error; err != nil {
		t.Fatal("清理引用空间测试数据失败")
	}
	// 同步：只新增尚未绑定的 atlas-synced，已绑定且地域一致的计数为 0。
	oss.addBucket("atlas-synced", "oss-cn-hangzhou", "public-read")
	var synced SyncVO
	call.data(http.MethodPost, "/api/sys-user/storage/spaces/sync", "", 200, &synced)
	if synced.SyncedCount != 1 {
		t.Fatalf("同步计数不正确：%d", synced.SyncedCount)
	}
	// 再同步一次不应重复计数。
	var repeat SyncVO
	call.data(http.MethodPost, "/api/sys-user/storage/spaces/sync", "", 200, &repeat)
	if repeat.SyncedCount != 0 {
		t.Fatalf("重复同步仍计数：%d", repeat.SyncedCount)
	}
	// 同步的地域更新：无引用空间随云端更新，已有引用的空间拒绝并保留原地域。
	oss.relocateBucket("atlas-synced", "oss-cn-chengdu")
	call.data(http.MethodPost, "/api/sys-user/storage/spaces/sync", "", 200, &repeat)
	if repeat.SyncedCount != 1 {
		t.Fatalf("无引用空间应同步新地域：%d", repeat.SyncedCount)
	}
	if err := db.WithContext(ctx).Exec(`INSERT INTO storage_file (provider, space_id, storage_key, content_type, size_bytes) SELECT 'aliyun', id, 'avatars/region.png', 'image/png', 1 FROM storage_space WHERE bucket_name = 'atlas-synced'`).Error; err != nil {
		t.Fatal("准备地域冲突测试数据失败")
	}
	oss.relocateBucket("atlas-synced", "oss-cn-qingdao")
	call.raw(http.MethodPost, "/api/sys-user/storage/spaces/sync", "", 400, 40000)
	var keptRegion struct {
		RegionID string
	}
	if err := db.WithContext(ctx).Table("storage_space").Select("region_id").Where("bucket_name = ?", "atlas-synced").Take(&keptRegion).Error; err != nil || keptRegion.RegionID != "oss-cn-chengdu" {
		t.Fatalf("有引用的空间地域被改动：%q", keptRegion.RegionID)
	}
	if err := db.WithContext(ctx).Exec(`DELETE FROM storage_file WHERE storage_key = 'avatars/region.png'`).Error; err != nil {
		t.Fatal("清理地域冲突测试数据失败")
	}
	// 恢复云端地域与绑定一致，避免后续凭据校验把所有已绑定空间一并验证时误报。
	oss.relocateBucket("atlas-synced", "oss-cn-chengdu")

	var page SpacePage
	call.data(http.MethodGet, "/api/sys-user/storage/spaces?page=1&pageSize=15", "", 200, &page)
	if page.Total != 3 || len(page.Records) != 3 {
		t.Fatalf("空间分页不正确：%+v", page)
	}
	call.raw(http.MethodGet, "/api/sys-user/storage/spaces?page=0", "", 400, 40000)
	call.raw(http.MethodGet, "/api/sys-user/storage/spaces?pageSize=101", "", 400, 40000)
	call.raw(http.MethodGet, "/api/sys-user/storage/spaces?page=9223372036854775807&pageSize=100", "", 400, 40000)
	// 空绑定空间删除只影响 Atlas 记录。
	oss.addBucket("atlas-empty", "oss-cn-shenzhen", "public-read")
	var empty SpaceVO
	call.data(http.MethodPost, "/api/sys-user/storage/spaces", `{"bucketName":"atlas-empty","regionId":"cn-shenzhen","accessPermission":"public-read"}`, 200, &empty)
	call.raw(http.MethodDelete, "/api/sys-user/storage/spaces/"+strconv.FormatInt(empty.ID, 10), "", 200, 200)

	// 同步会把云端私有 Bucket 一并绑定。私有 Bucket 只说明它不是头像空间，
	// 不应让凭据更新或其它公共读空间的绑定失败；但把它设为默认空间仍必须被拒绝。
	oss.addBucket("atlas-vault", "oss-cn-beijing", "private")
	var vaultSync SyncVO
	call.data(http.MethodPost, "/api/sys-user/storage/spaces/sync", "", 200, &vaultSync)
	// 同步会重新绑定刚解除的 atlas-empty，并新增私有 atlas-vault。
	if vaultSync.SyncedCount != 2 {
		t.Fatalf("同步应绑定私有 Bucket：%d", vaultSync.SyncedCount)
	}
	var afterPrivate CredentialsVO
	call.data(http.MethodPut, "/api/sys-user/storage/oss/credentials", `{"accessKeyId":"LTAI-next","accessKeySecret":"synthetic-secret-2"}`, 200, &afterPrivate)
	if !afterPrivate.Configured {
		t.Fatal("绑定私有 Bucket 后凭据更新应成功")
	}
	oss.addBucket("atlas-extra", "oss-cn-shenzhen", "public-read")
	var extra SpaceVO
	call.data(http.MethodPost, "/api/sys-user/storage/spaces", `{"bucketName":"atlas-extra","regionId":"cn-shenzhen","accessPermission":"public-read"}`, 200, &extra)
	call.data(http.MethodGet, "/api/sys-user/storage/spaces?page=1&pageSize=100", "", 200, &page)
	var vaultID int64
	for _, row := range page.Records {
		if row.BucketName == "atlas-vault" {
			vaultID = row.ID
		}
	}
	if vaultID == 0 {
		t.Fatal("同步未绑定私有 Bucket")
	}
	call.raw(http.MethodPut, "/api/sys-user/storage/spaces/"+strconv.FormatInt(vaultID, 10)+"/default", "", 400, 40000)
	call.raw(http.MethodDelete, "/api/sys-user/storage/spaces/"+strconv.FormatInt(extra.ID, 10), "", 200, 200)

	// 切回本地后，旧 OSS 头像仍按记录重定向，新头像写入本地并清理旧 OSS 对象。
	call.raw(http.MethodPut, "/api/sys-user/storage/settings", `{"storageType":"local"}`, 200, 200)
	if _, headers := call.fileRaw(http.MethodGet, "/files/"+strconv.FormatInt(ossFileID, 10), 302); headers.Get("Location") == "" {
		t.Fatal("切换存储方式后旧 OSS 头像不可访问")
	}
	call.upload(firstPath+"/avatar", "avatar.png", avatarPNG, 200, nil)
	if oss.objectCount() != 0 {
		t.Fatal("切换为本地后仍写入 OSS，或旧对象未清理")
	}

	// 上传元数据写入必须与空间删除串行：用真实行锁阻塞上传，确认它确实在等锁后再释放。
	call.raw(http.MethodPut, "/api/sys-user/storage/settings", `{"storageType":"aliyun"}`, 200, 200)
	lockUpload(t, ctx, db, call, secondPath, space.ID, avatarPNG)

	// 删除系统用户：ID 1 受保护，其他用户删除后清理头像文件。
	call.raw(http.MethodDelete, "/api/sys-user/sys-users/1", "", 400, 40000)
	call.raw(http.MethodDelete, "/api/sys-user/sys-users/999999", "", 400, 40000)
	var avatarRef struct {
		AvatarFileID *int64
	}
	if err := db.WithContext(ctx).Table("sys_user").Select("avatar_file_id").Where("id = ?", first.ID).Take(&avatarRef).Error; err != nil || avatarRef.AvatarFileID == nil {
		t.Fatal("删除前头像引用缺失")
	}
	lastFileID := *avatarRef.AvatarFileID
	call.raw(http.MethodDelete, secondPath, "", 200, 200)
	call.raw(http.MethodDelete, firstPath, "", 200, 200)
	var remaining int64
	if err := db.WithContext(ctx).Table("storage_file").Count(&remaining).Error; err != nil || remaining != 0 {
		t.Fatalf("删除用户后仍残留文件记录：%d", remaining)
	}
	call.file(http.MethodGet, "/files/"+strconv.FormatInt(lastFileID, 10), 404)

	// 元数据写入失败时清理新文件，不留下孤儿文件。
	if err := db.WithContext(ctx).Exec(`CREATE FUNCTION atlas_test_reject_file() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
  RAISE EXCEPTION 'synthetic file write failure';
END; $$`).Error; err != nil {
		t.Fatal("创建文件故障函数失败")
	}
	if err := db.WithContext(ctx).Exec(`CREATE TRIGGER atlas_test_reject_file BEFORE INSERT ON storage_file FOR EACH ROW EXECUTE FUNCTION atlas_test_reject_file()`).Error; err != nil {
		t.Fatal("创建文件故障触发器失败")
	}
	var thirdUser struct {
		ID int64 `json:"id"`
	}
	call.data(http.MethodPost, "/api/sys-user/sys-users", `{"username":"Failure User","nickname":"故障用户","password":"isolated-failure","status":1}`, 200, &thirdUser)
	call.upload("/api/sys-user/sys-users/"+strconv.FormatInt(thirdUser.ID, 10)+"/avatar", "avatar.png", avatarPNG, 500, nil)
	entries, err := os.ReadDir(uploadRoot + "/avatars")
	if err != nil && !os.IsNotExist(err) {
		t.Fatal(err)
	}
	if len(entries) != 0 {
		t.Fatalf("元数据失败后仍残留物理文件：%d", len(entries))
	}
	t.Log("存储：本地/OSS 头像、公开读取、替换清理、空间管理、同步与删除用户清理验证完成")
}

const testKey = "AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA="

func makePNG(t *testing.T, width, height int) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, width, height))
	img.Set(0, 0, color.RGBA{R: 1, G: 2, B: 3, A: 255})
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func fileID(t *testing.T, url string) int64 {
	t.Helper()
	const prefix = "/files/"
	if len(url) <= len(prefix) || url[:len(prefix)] != prefix {
		t.Fatalf("头像地址不符合 /files/{id} 契约：%q", url)
	}
	id, err := strconv.ParseInt(url[len(prefix):], 10, 64)
	if err != nil || id < 1 {
		t.Fatalf("头像文件 ID 非法：%q", url)
	}
	return id
}

type caller struct {
	t      *testing.T
	ctx    context.Context
	router *gin.Engine
	token  string
}

func newCaller(t *testing.T, ctx context.Context, router *gin.Engine, token string) *caller {
	t.Helper()
	return &caller{t: t, ctx: ctx, router: router, token: token}
}

func (c *caller) request(method, path, body, contentType string) *httptest.ResponseRecorder {
	c.t.Helper()
	var reader io.Reader
	if body != "" {
		reader = bytes.NewBufferString(body)
	}
	req := httptest.NewRequestWithContext(c.ctx, method, path, reader)
	if contentType != "" {
		req.Header.Set("Content-Type", contentType)
	}
	if c.token != "" {
		req.Header.Set("Authorization", "Bearer "+c.token)
	}
	w := httptest.NewRecorder()
	c.router.ServeHTTP(w, req)
	return w
}

func (c *caller) raw(method, path, body string, status, code int) {
	c.t.Helper()
	w := c.request(method, path, body, "application/json")
	var response struct {
		Code int
		Msg  json.RawMessage
		Data json.RawMessage
	}
	if err := json.Unmarshal(w.Body.Bytes(), &response); err != nil || w.Code != status || response.Code != code {
		c.t.Fatalf("%s %s 的 HTTP/业务码为 %d/%d，预期 %d/%d：%s", method, path, w.Code, response.Code, status, code, w.Body.String())
	}
	if code == 200 && string(response.Msg) != "null" {
		c.t.Fatal("成功响应必须保留 msg:null")
	}
}

func (c *caller) data(method, path, body string, status int, dst any) json.RawMessage {
	c.t.Helper()
	w := c.request(method, path, body, "application/json")
	var response struct {
		Code int
		Data json.RawMessage
	}
	if err := json.Unmarshal(w.Body.Bytes(), &response); err != nil || w.Code != status || response.Code != 200 {
		c.t.Fatalf("%s %s 失败：%d %s", method, path, w.Code, w.Body.String())
	}
	if dst != nil {
		if err := json.Unmarshal(response.Data, dst); err != nil {
			c.t.Fatalf("解析响应失败：%v", err)
		}
	}
	return response.Data
}

func (c *caller) upload(path, filename string, data []byte, status int, dst any) json.RawMessage {
	c.t.Helper()
	var body bytes.Buffer
	writer := multipart.NewWriter(&body)
	part, err := writer.CreateFormFile("file", filename)
	if err != nil {
		c.t.Fatal(err)
	}
	if _, err := part.Write(data); err != nil {
		c.t.Fatal(err)
	}
	if err := writer.Close(); err != nil {
		c.t.Fatal(err)
	}
	req := httptest.NewRequestWithContext(c.ctx, http.MethodPost, path, &body)
	req.Header.Set("Content-Type", writer.FormDataContentType())
	req.Header.Set("Authorization", "Bearer "+c.token)
	w := httptest.NewRecorder()
	c.router.ServeHTTP(w, req)
	var response struct {
		Code int
		Data json.RawMessage
	}
	if err := json.Unmarshal(w.Body.Bytes(), &response); err != nil || w.Code != status || (status == 200 && response.Code != 200) {
		c.t.Fatalf("上传 %s 失败：%d %s", path, w.Code, w.Body.String())
	}
	if dst != nil && status == 200 {
		if err := json.Unmarshal(response.Data, dst); err != nil {
			c.t.Fatal(err)
		}
	}
	return response.Data
}

// lockUpload 验证头像元数据写入会等待目的空间的行锁：持锁期间上传必须阻塞，
// 释放后成功且文件记录指向该空间。上传请求在独立 goroutine 中执行。
func lockUpload(t *testing.T, ctx context.Context, db *gorm.DB, call *caller, userPath string, spaceID int64, png []byte) {
	t.Helper()
	ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	blocker := db.WithContext(ctx).Begin()
	if blocker.Error != nil {
		t.Fatal("开启空间行锁测试事务失败")
	}
	var wg sync.WaitGroup
	defer func() {
		_ = blocker.Rollback().Error
		cancel()
		wg.Wait()
	}()
	var pid int
	if err := blocker.Raw("SELECT pg_backend_pid()").Scan(&pid).Error; err != nil {
		t.Fatal("获取空间持锁事务失败")
	}
	var lockedID int64
	if err := blocker.Raw("SELECT id FROM storage_space WHERE id = ? FOR UPDATE", spaceID).Scan(&lockedID).Error; err != nil || lockedID != spaceID {
		t.Fatal("未锁定目标存储空间")
	}
	var body bytes.Buffer
	writer := multipart.NewWriter(&body)
	part, err := writer.CreateFormFile("file", "avatar.png")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := part.Write(png); err != nil {
		t.Fatal(err)
	}
	if err := writer.Close(); err != nil {
		t.Fatal(err)
	}
	result := make(chan *httptest.ResponseRecorder, 1)
	wg.Go(func() {
		req := httptest.NewRequestWithContext(ctx, http.MethodPost, userPath+"/avatar", &body)
		req.Header.Set("Content-Type", writer.FormDataContentType())
		req.Header.Set("Authorization", "Bearer "+call.token)
		w := httptest.NewRecorder()
		call.router.ServeHTTP(w, req)
		result <- w
	})
	waitForWaiter(t, ctx, db, pid)
	if err := blocker.Commit().Error; err != nil {
		t.Fatal("释放空间行锁失败")
	}
	w := <-result
	var response struct {
		Code int
		Data struct {
			Avatar *string `json:"avatar"`
		}
	}
	if err := json.Unmarshal(w.Body.Bytes(), &response); err != nil || w.Code != 200 || response.Code != 200 || response.Data.Avatar == nil {
		t.Fatalf("释放空间行锁后上传应成功：%d %s", w.Code, w.Body.String())
	}
	var record struct {
		Provider string
		SpaceID  *int64
	}
	if err := db.WithContext(ctx).Table("storage_file").Select("provider", "space_id").Where("id = ?", fileID(t, *response.Data.Avatar)).Take(&record).Error; err != nil ||
		record.Provider != "aliyun" || record.SpaceID == nil || *record.SpaceID != spaceID {
		t.Fatal("上传后的文件记录未指向被锁定的空间")
	}
}

// waitForWaiter 等待至少一个真实事务在 PostgreSQL 中等待测试行锁。
func waitForWaiter(t *testing.T, ctx context.Context, db *gorm.DB, pid int) {
	t.Helper()
	deadline := time.NewTimer(10 * time.Second)
	defer deadline.Stop()
	ticker := time.NewTicker(10 * time.Millisecond)
	defer ticker.Stop()
	for {
		var count int64
		err := db.WithContext(ctx).Raw(`WITH RECURSIVE waiting(pid) AS (
 SELECT pid FROM pg_stat_activity WHERE ? = ANY(pg_blocking_pids(pid))
 UNION
 SELECT a.pid FROM pg_stat_activity a JOIN waiting w ON w.pid = ANY(pg_blocking_pids(a.pid))
) SELECT count(*) FROM waiting`, pid).Scan(&count).Error
		if err != nil {
			t.Fatal("观察数据库锁等待失败")
		}
		if count >= 1 {
			return
		}
		select {
		case <-ctx.Done():
			t.Fatal("等待上传事务进入锁等待超时")
		case <-deadline.C:
			t.Fatal("上传没有等待空间行锁，元数据写入未与空间删除串行")
		case <-ticker.C:
		}
	}
}

// fileRaw 直接调用公开文件入口，不发送 Authorization，验证其不依赖管理端 Token。
func (c *caller) fileRaw(method, path string, status int) ([]byte, http.Header) {
	c.t.Helper()
	req := httptest.NewRequestWithContext(c.ctx, method, path, nil)
	w := httptest.NewRecorder()
	c.router.ServeHTTP(w, req)
	if w.Code != status {
		c.t.Fatalf("%s %s 的 HTTP 状态为 %d，预期 %d：%s", method, path, w.Code, status, w.Body.String())
	}
	return w.Body.Bytes(), w.Result().Header
}

func (c *caller) file(method, path string, status int) ([]byte, http.Header) {
	return c.fileRaw(method, path, status)
}
