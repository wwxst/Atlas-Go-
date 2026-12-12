// Package storage 实现系统用户头像文件及阿里云 OSS 空间管理。
package storage

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"image"
	_ "image/jpeg"
	_ "image/png"
	"io"
	"log/slog"
	"mime/multipart"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/aliyun/aliyun-oss-go-sdk/oss"
	_ "golang.org/x/image/webp"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"

	"github.com/wwxst/Atlas-Go-/internal/platform/apperr"
	"github.com/wwxst/Atlas-Go-/internal/platform/credential"
)

const (
	providerLocal  = "local"
	providerAliyun = "aliyun"

	configType    = "storage.type"
	configKeyID   = "storage.aliyun.access-key-id"
	configSecret  = "storage.aliyun.access-key-secret"
	configDefault = "storage.aliyun.default-space-id"

	maxAvatarBytes   = 2 << 20
	maxAvatarPixels  = 16_000_000
	ossListPageSize  = 1000
	ossClientTimeout = 15 * time.Second
)

var (
	badRequest         = apperr.New(http.StatusBadRequest, 40000, "请求参数不正确")
	notFound           = apperr.New(http.StatusNotFound, 40400, "文件不存在")
	spaceNotFound      = apperr.New(http.StatusBadRequest, 40000, "存储空间不存在或尚未选择默认空间")
	credentialsMissing = apperr.New(http.StatusBadRequest, 40000, "请先配置阿里云凭据")
)

// Service 使用应用已有的 PostgreSQL 连接、部署密钥和上传目录。
// 外部验证发生在数据库事务之前；事务内只保留锁、一致性复核和短写入。
type Service struct {
	db     *gorm.DB
	root   string
	cipher credential.Cipher
	oss    OSSClient
	logger *slog.Logger
}

// NewService 创建存储服务；本地根目录由部署配置提供且不写入数据库。
func NewService(db *gorm.DB, uploadDir, encryptionKey string, logger *slog.Logger) (*Service, error) {
	return newService(db, uploadDir, encryptionKey, logger, realOSS{})
}

// NewServiceWithOSS 允许调用方注入 OSS 实现；生产组装使用真实客户端，离线验收使用受控替身。
func NewServiceWithOSS(db *gorm.DB, uploadDir, encryptionKey string, logger *slog.Logger, client OSSClient) (*Service, error) {
	if client == nil {
		return nil, errors.New("OSS 客户端不能为空")
	}
	return newService(db, uploadDir, encryptionKey, logger, client)
}

func newService(db *gorm.DB, uploadDir, encryptionKey string, logger *slog.Logger, client OSSClient) (*Service, error) {
	root, err := filepath.Abs(uploadDir)
	if err != nil {
		return nil, fmt.Errorf("解析上传目录失败：%w", err)
	}
	if info, err := os.Stat(root); err == nil && !info.IsDir() {
		return nil, errors.New("上传目录必须是目录")
	}
	if err := os.MkdirAll(root, 0o700); err != nil {
		return nil, fmt.Errorf("创建上传目录失败：%w", err)
	}
	return &Service{db: db, root: root, cipher: credential.Cipher{Key: encryptionKey}, oss: client, logger: logger}, nil
}

type snapshot struct {
	Type         string
	AccessKeyID  string
	Secret       string
	DefaultSpace int64
}

func (s snapshot) configured() bool { return s.AccessKeyID != "" && s.Secret != "" }

// SettingsVO 只暴露存储方式，不回传任何凭据。
type SettingsVO struct {
	StorageType string `json:"storageType"`
}

// CredentialsVO 只暴露是否已配置。
type CredentialsVO struct {
	Configured bool `json:"configured"`
}

// SyncVO 返回本次新增及地域更新的绑定数。
type SyncVO struct {
	SyncedCount int `json:"syncedCount"`
}

// SpaceVO 对应前端 StorageSpaceVO。
type SpaceVO struct {
	ID           int64   `json:"id"`
	BucketName   string  `json:"bucketName"`
	RegionID     string  `json:"regionId"`
	AccessDomain *string `json:"accessDomain"`
	IsDefault    bool    `json:"isDefault"`
	CreatedAt    string  `json:"createdAt"`
	UpdatedAt    string  `json:"updatedAt"`
}

// SpacePage 对应前端 PageResult。
type SpacePage struct {
	Total    int64     `json:"total"`
	Page     int       `json:"page"`
	PageSize int       `json:"pageSize"`
	Records  []SpaceVO `json:"records"`
}

// Credentials 是 OSS 调用所需的明文凭据，只存在于进程内。
type Credentials struct {
	AccessKeyID     string
	AccessKeySecret string
}

// Space 是 storage_space 的读写投影。
type Space struct {
	ID           int64
	BucketName   string
	RegionID     string
	AccessDomain *string
	CreatedAt    time.Time
	UpdatedAt    time.Time
}

// vo 沿用管理端无时区后缀的时间格式，与系统用户列表保持一致。
func (v Space) vo(defaultID int64) SpaceVO {
	return SpaceVO{ID: v.ID, BucketName: v.BucketName, RegionID: v.RegionID, AccessDomain: v.AccessDomain, IsDefault: v.ID == defaultID,
		CreatedAt: v.CreatedAt.Format("2006-01-02T15:04:05.999999999"), UpdatedAt: v.UpdatedAt.Format("2006-01-02T15:04:05.999999999")}
}

// fileRecord 保存读写物理文件所需的记录字段。
type fileRecord struct {
	ID          int64
	Provider    string
	SpaceID     *int64
	StorageKey  string
	ContentType string
	SizeBytes   int64
}

// Settings 读取当前新上传使用的存储方式。
func (s *Service) Settings(ctx context.Context) (SettingsVO, error) {
	snap, err := s.snapshot(ctx, false)
	if err != nil {
		return SettingsVO{}, err
	}
	return SettingsVO{StorageType: snap.Type}, nil
}

// Credentials 只返回配置状态，不解密或回传凭据。
func (s *Service) Credentials(ctx context.Context) (CredentialsVO, error) {
	snap, err := s.snapshot(ctx, false)
	if err != nil {
		return CredentialsVO{}, err
	}
	return CredentialsVO{Configured: snap.configured()}, nil
}

// UpdateType 切换新上传方式。切换到 OSS 前验证凭据、默认空间及公共读权限。
func (s *Service) UpdateType(ctx context.Context, storageType string) (SettingsVO, error) {
	if storageType != providerLocal && storageType != providerAliyun {
		return SettingsVO{}, badRequest
	}
	before, err := s.snapshot(ctx, false)
	if err != nil {
		return SettingsVO{}, err
	}
	var target *Space
	if storageType == providerAliyun {
		destination, err := s.requireSpace(ctx, before.DefaultSpace)
		if err != nil {
			return SettingsVO{}, err
		}
		creds, err := s.credentialsOf(before)
		if err != nil {
			return SettingsVO{}, err
		}
		if err := s.oss.Validate(ctx, destination, creds); err != nil {
			return SettingsVO{}, err
		}
		target = &destination
	}
	if err := s.inTransaction(ctx, func(tx *gorm.DB) error {
		if err := s.requireUnchanged(tx, ctx, before); err != nil {
			return err
		}
		if target != nil {
			current, err := (repository{db: tx}).spaceByID(ctx, target.ID)
			if err != nil || !sameDestination(*target, current) {
				return apperr.New(http.StatusBadRequest, 40000, "存储目的地已更新，请刷新后重试")
			}
		}
		return (repository{db: tx}).updateConfig(ctx, configType, storageType)
	}); err != nil {
		return SettingsVO{}, err
	}
	return SettingsVO{StorageType: storageType}, nil
}

// UpdateCredentials 用候选凭据验证账户与所有绑定空间后密封保存 Secret。
func (s *Service) UpdateCredentials(ctx context.Context, accessKeyID, accessKeySecret string) (CredentialsVO, error) {
	if !validCredential(accessKeyID) || !validCredential(accessKeySecret) {
		return CredentialsVO{}, apperr.New(http.StatusBadRequest, 40000, "阿里云凭据格式不正确")
	}
	encrypted, err := s.cipher.Encrypt(accessKeySecret)
	if err != nil {
		return CredentialsVO{}, apperr.PublicConfig("请配置 Base64 编码的 32 字节 STORAGE_ENCRYPTION_KEY")
	}
	before, err := s.snapshot(ctx, false)
	if err != nil {
		return CredentialsVO{}, err
	}
	candidate := Credentials{AccessKeyID: accessKeyID, AccessKeySecret: accessKeySecret}
	if err := s.verifyAllSpaces(ctx, candidate, before); err != nil {
		return CredentialsVO{}, err
	}
	if err := s.inTransaction(ctx, func(tx *gorm.DB) error {
		if err := s.requireUnchanged(tx, ctx, before); err != nil {
			return err
		}
		r := repository{db: tx}
		if err := r.updateConfig(ctx, configKeyID, accessKeyID); err != nil {
			return err
		}
		return r.updateConfig(ctx, configSecret, encrypted)
	}); err != nil {
		return CredentialsVO{}, err
	}
	return CredentialsVO{Configured: true}, nil
}

// Spaces 按分页返回已绑定空间。
func (s *Service) Spaces(ctx context.Context, page, pageSize int) (SpacePage, error) {
	if page < 1 || pageSize < 1 || pageSize > 100 {
		return SpacePage{}, badRequest
	}
	snap, err := s.snapshot(ctx, false)
	if err != nil {
		return SpacePage{}, err
	}
	r := repository{db: s.db}
	total, err := r.countSpaces(ctx)
	if err != nil {
		return SpacePage{}, err
	}
	rows, err := r.pageSpaces(ctx, (page-1)*pageSize, pageSize)
	if err != nil {
		return SpacePage{}, err
	}
	result := SpacePage{Total: total, Page: page, PageSize: pageSize, Records: make([]SpaceVO, 0, len(rows))}
	for _, row := range rows {
		result.Records = append(result.Records, row.vo(snap.DefaultSpace))
	}
	return result, nil
}

// BindSpace 只绑定云端已有 Bucket，并验证真实地域及公共读权限。
// 请求携带候选凭据时，验证通过后与绑定在同一次提交中保存。
func (s *Service) BindSpace(ctx context.Context, bucketName, regionID, accessDomain, permission string, candidateID, candidateSecret *string) (SpaceVO, error) {
	row, err := normalizeSpace(bucketName, regionID, accessDomain)
	if err != nil {
		return SpaceVO{}, err
	}
	if permission != "public-read" {
		return SpaceVO{}, apperr.New(http.StatusBadRequest, 40000, "只允许公共读权限")
	}
	before, err := s.snapshot(ctx, false)
	if err != nil {
		return SpaceVO{}, err
	}
	creds, candidate, err := s.candidateCredentials(before, candidateID, candidateSecret)
	if err != nil {
		return SpaceVO{}, err
	}
	if err := s.verifyAllSpaces(ctx, creds, before); err != nil {
		return SpaceVO{}, err
	}
	if err := s.oss.Validate(ctx, row, creds); err != nil {
		return SpaceVO{}, err
	}
	var saved Space
	if err := s.inTransaction(ctx, func(tx *gorm.DB) error {
		if err := s.requireUnchanged(tx, ctx, before); err != nil {
			return err
		}
		r := repository{db: tx}
		if candidate != nil {
			if err := r.updateConfig(ctx, configKeyID, candidate.AccessKeyID); err != nil {
				return err
			}
			if err := r.updateConfig(ctx, configSecret, candidate.encrypted); err != nil {
				return err
			}
		}
		if err := r.insertSpace(ctx, &row); err != nil {
			if uniqueConflict(err) {
				return apperr.New(http.StatusBadRequest, 40000, "该 Bucket 已绑定")
			}
			return err
		}
		saved, err = r.spaceByID(ctx, row.ID)
		return err
	}); err != nil {
		return SpaceVO{}, err
	}
	return saved.vo(before.DefaultSpace), nil
}

// SyncSpaces 从云端同步 Bucket 列表；不删除绑定，不改变默认空间或域名。
func (s *Service) SyncSpaces(ctx context.Context) (SyncVO, error) {
	before, err := s.snapshot(ctx, false)
	if err != nil {
		return SyncVO{}, err
	}
	creds, err := s.credentialsOf(before)
	if err != nil {
		return SyncVO{}, err
	}
	buckets, err := s.oss.ListBuckets(ctx, creds)
	if err != nil {
		return SyncVO{}, err
	}
	synced := 0
	if err := s.inTransaction(ctx, func(tx *gorm.DB) error {
		if err := s.requireUnchanged(tx, ctx, before); err != nil {
			return err
		}
		r := repository{db: tx}
		existing, err := r.allSpaces(ctx)
		if err != nil {
			return err
		}
		byBucket := make(map[string]Space, len(existing))
		for _, row := range existing {
			byBucket[row.BucketName] = row
		}
		for _, bucket := range buckets {
			old, found := byBucket[bucket.BucketName]
			if !found {
				if err := r.insertSpace(ctx, &Space{BucketName: bucket.BucketName, RegionID: bucket.RegionID}); err != nil {
					if uniqueConflict(err) {
						continue
					}
					return err
				}
				synced++
				continue
			}
			if old.RegionID != bucket.RegionID {
				// 与上传方的 FOR SHARE 串行，避免统计到 0 引用后又插入新文件，
				// 把旧地域下写入的对象指向新地域。
				locked, err := r.spaceByIDLocked(ctx, old.ID, "UPDATE")
				if err != nil {
					if errors.Is(err, gorm.ErrRecordNotFound) {
						continue
					}
					return err
				}
				if locked.RegionID == bucket.RegionID {
					continue
				}
				count, err := r.countFilesBySpace(ctx, old.ID)
				if err != nil {
					return err
				}
				if count > 0 {
					return apperr.New(http.StatusBadRequest, 40000, "已绑定 Bucket 的地域与云端不一致，已有文件引用，不能更改地域")
				}
				if err := r.updateSpace(ctx, old.ID, map[string]any{"region_id": bucket.RegionID}); err != nil {
					return err
				}
				synced++
			}
		}
		return nil
	}); err != nil {
		return SyncVO{}, err
	}
	return SyncVO{SyncedCount: synced}, nil
}

// SetDefaultSpace 验证候选空间后写入唯一默认空间。
func (s *Service) SetDefaultSpace(ctx context.Context, id int64) (SpaceVO, error) {
	before, err := s.snapshot(ctx, false)
	if err != nil {
		return SpaceVO{}, err
	}
	target, err := s.requireSpace(ctx, id)
	if err != nil {
		return SpaceVO{}, err
	}
	creds, err := s.credentialsOf(before)
	if err != nil {
		return SpaceVO{}, err
	}
	if err := s.oss.Validate(ctx, target, creds); err != nil {
		return SpaceVO{}, err
	}
	if err := s.inTransaction(ctx, func(tx *gorm.DB) error {
		if err := s.requireUnchanged(tx, ctx, before); err != nil {
			return err
		}
		r := repository{db: tx}
		current, err := r.spaceByID(ctx, id)
		if err != nil || !sameDestination(target, current) {
			return apperr.New(http.StatusBadRequest, 40000, "空间目的地已更新，请刷新后重试")
		}
		return r.updateConfig(ctx, configDefault, strconv.FormatInt(id, 10))
	}); err != nil {
		return SpaceVO{}, err
	}
	return target.vo(id), nil
}

// UpdateDomain 规范化 HTTPS origin；空值清除自定义域名。
func (s *Service) UpdateDomain(ctx context.Context, id int64, accessDomain *string) (SpaceVO, error) {
	normalized, err := normalizeDomain(accessDomain)
	if err != nil {
		return SpaceVO{}, err
	}
	var saved Space
	var defaultID int64
	if err := s.inTransaction(ctx, func(tx *gorm.DB) error {
		r := repository{db: tx}
		snap, err := s.snapshotWith(tx, ctx, true)
		if err != nil {
			return err
		}
		defaultID = snap.DefaultSpace
		if _, err := r.requireSpace(ctx, id); err != nil {
			return err
		}
		if err := r.updateSpace(ctx, id, map[string]any{"access_domain": normalized}); err != nil {
			return err
		}
		saved, err = r.spaceByID(ctx, id)
		return err
	}); err != nil {
		return SpaceVO{}, err
	}
	return saved.vo(defaultID), nil
}

// DeleteSpace 只解除 Atlas 的绑定，不接触云端 Bucket。
func (s *Service) DeleteSpace(ctx context.Context, id int64) error {
	return s.inTransaction(ctx, func(tx *gorm.DB) error {
		r := repository{db: tx}
		snap, err := s.snapshotWith(tx, ctx, true)
		if err != nil {
			return err
		}
		// 锁定空间行，与上传方的 FOR SHARE 串行：删除前统计到的引用数一定包含
		// 已完成写入的上传，不会把仍在引用的空间误判为空闲。
		if _, err := r.spaceByIDLocked(ctx, id, "UPDATE"); err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return spaceNotFound
			}
			return err
		}
		if snap.DefaultSpace == id {
			return apperr.New(http.StatusBadRequest, 40000, "默认空间不能删除")
		}
		count, err := r.countFilesBySpace(ctx, id)
		if err != nil {
			return err
		}
		if count > 0 {
			return apperr.New(http.StatusBadRequest, 40000, "空间仍有文件引用，不能删除")
		}
		deleted, err := r.deleteSpace(ctx, id)
		if err != nil {
			return err
		}
		if !deleted {
			return spaceNotFound
		}
		return nil
	})
}

// StoreAvatar 校验真实图片内容，按当前配置写入本地或 OSS，并记录元数据。
// 调用方负责在引用提交成功后调用 Delete 清理旧头像。
func (s *Service) StoreAvatar(ctx context.Context, header *multipart.FileHeader) (int64, error) {
	imageInfo, data, err := inspectAvatar(header)
	if err != nil {
		return 0, err
	}
	snap, err := s.snapshot(ctx, false)
	if err != nil {
		return 0, err
	}
	var destination *Space
	var creds Credentials
	if snap.Type == providerAliyun {
		found, err := s.requireSpace(ctx, snap.DefaultSpace)
		if err != nil {
			return 0, err
		}
		creds, err = s.credentialsOf(snap)
		if err != nil {
			return 0, err
		}
		if err := s.oss.Validate(ctx, found, creds); err != nil {
			return 0, err
		}
		destination = &found
	}
	key, err := randomKey()
	if err != nil {
		return 0, err
	}
	file := fileRecord{
		Provider:    snap.Type,
		StorageKey:  "avatars/" + key + "." + imageInfo.extension,
		ContentType: imageInfo.contentType,
		SizeBytes:   int64(len(data)),
	}
	if destination != nil {
		file.SpaceID = &destination.ID
	}
	if err := s.writeFile(file, destination, creds, data); err != nil {
		return 0, err
	}
	if err := s.inTransaction(ctx, func(tx *gorm.DB) error {
		if destination != nil {
			// 共享锁阻止并发 DeleteSpace 在本次元数据写入前删除目的地；
			// 与删除方的排他锁串行后，任一顺序都不会留下悬空 space_id。
			current, err := (repository{db: tx}).spaceByIDShared(ctx, destination.ID)
			if err != nil || !sameDestination(*destination, current) {
				return apperr.New(http.StatusBadRequest, 40000, "上传期间存储目的地发生变化，请重试")
			}
		}
		return (repository{db: tx}).insertFile(ctx, &file)
	}); err != nil {
		s.cleanup(file, destination, creds)
		return 0, err
	}
	return file.ID, nil
}

// Delete 先删除物理文件，再删除元数据；物理删除失败时保留记录。
func (s *Service) Delete(ctx context.Context, id int64) error {
	if id == 0 {
		return nil
	}
	snap, err := s.snapshot(ctx, false)
	if err != nil {
		return err
	}
	r := repository{db: s.db}
	file, err := r.fileByID(ctx, id, false)
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil
		}
		return err
	}
	var destination *Space
	var creds Credentials
	if file.Provider == providerAliyun {
		found, err := s.requireSpace(ctx, *file.SpaceID)
		if err != nil {
			return err
		}
		creds, err = s.credentialsOf(snap)
		if err != nil {
			return err
		}
		destination = &found
	}
	if err := s.physicalDelete(file, destination, creds); err != nil {
		return err
	}
	return s.inTransaction(ctx, func(tx *gorm.DB) error {
		txRepo := repository{db: tx}
		if _, err := txRepo.fileByID(ctx, id, true); err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return nil
			}
			return err
		}
		return txRepo.deleteFile(ctx, id)
	})
}

// Content 返回公开文件读取结果：本地文件给出绝对路径，OSS 文件给出重定向地址。
func (s *Service) Content(ctx context.Context, id int64) (fileRecord, string, error) {
	file, err := (repository{db: s.db}).fileByID(ctx, id, false)
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return fileRecord{}, "", notFound
		}
		return fileRecord{}, "", err
	}
	if file.Provider == providerLocal {
		path, err := s.localPath(file.StorageKey)
		if err != nil {
			return fileRecord{}, "", err
		}
		info, err := os.Stat(path)
		if err != nil || !info.Mode().IsRegular() {
			return fileRecord{}, "", notFound
		}
		return file, path, nil
	}
	// 公开文件入口对孤儿空间同样返回 404，不把内部配置问题当成参数错误。
	target, err := (repository{db: s.db}).spaceByID(ctx, *file.SpaceID)
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return fileRecord{}, "", notFound
		}
		return fileRecord{}, "", err
	}
	origin := "https://" + target.BucketName + "." + target.RegionID + ".aliyuncs.com"
	if target.AccessDomain != nil && *target.AccessDomain != "" {
		origin = *target.AccessDomain
	}
	return file, origin + "/" + escapeKey(file.StorageKey), nil
}

// OpenLocal 打开已确认存在的本地文件；调用方负责关闭。
func (s *Service) OpenLocal(path string) (*os.File, error) {
	file, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	info, err := file.Stat()
	if err != nil || !info.Mode().IsRegular() {
		_ = file.Close()
		return nil, notFound
	}
	return file, nil
}

func (s *Service) writeFile(file fileRecord, destination *Space, creds Credentials, data []byte) error {
	if destination == nil {
		path, err := s.localPath(file.StorageKey)
		if err != nil {
			return err
		}
		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			return err
		}
		handle, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
		if err != nil {
			return err
		}
		if _, err := handle.Write(data); err != nil {
			_ = handle.Close()
			return err
		}
		return handle.Close()
	}
	return s.oss.Put(*destination, creds, file.StorageKey, data, file.ContentType)
}

func (s *Service) physicalDelete(file fileRecord, destination *Space, creds Credentials) error {
	if destination == nil {
		path, err := s.localPath(file.StorageKey)
		if err != nil {
			return err
		}
		if err := os.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
		return nil
	}
	return s.oss.Delete(*destination, creds, file.StorageKey)
}

// cleanup 尽力删除新写入文件；清理失败只记录，不覆盖最初的业务失败。
func (s *Service) cleanup(file fileRecord, destination *Space, creds Credentials) {
	if err := s.physicalDelete(file, destination, creds); err != nil {
		s.logger.Warn("清理新上传的头像文件失败", "storage_key", file.StorageKey, "error", err)
	}
}

func (s *Service) localPath(key string) (string, error) {
	path := filepath.Join(s.root, filepath.FromSlash(key))
	relative, err := filepath.Rel(s.root, path)
	if err != nil || relative == ".." || strings.HasPrefix(relative, ".."+string(filepath.Separator)) {
		return "", errors.New("文件存储路径超出上传目录")
	}
	return path, nil
}

func (s *Service) snapshot(ctx context.Context, lock bool) (snapshot, error) {
	return s.snapshotWith(s.db, ctx, lock)
}

func (s *Service) snapshotWith(db *gorm.DB, ctx context.Context, lock bool) (snapshot, error) {
	values, err := (repository{db: db}).loadConfig(ctx, []string{configType, configKeyID, configSecret, configDefault}, lock)
	if err != nil {
		return snapshot{}, err
	}
	for _, key := range []string{configType, configKeyID, configSecret, configDefault} {
		if _, ok := values[key]; !ok {
			return snapshot{}, errors.New("存储配置缺失或格式错误")
		}
	}
	if values[configType] != providerLocal && values[configType] != providerAliyun {
		return snapshot{}, errors.New("存储配置缺失或格式错误")
	}
	result := snapshot{Type: values[configType], AccessKeyID: values[configKeyID], Secret: values[configSecret]}
	if value := values[configDefault]; value != "" {
		id, err := strconv.ParseInt(value, 10, 64)
		if err != nil || id < 1 {
			return snapshot{}, errors.New("存储配置缺失或格式错误")
		}
		result.DefaultSpace = id
	}
	return result, nil
}

func (s *Service) requireUnchanged(tx *gorm.DB, ctx context.Context, expected snapshot) error {
	actual, err := s.snapshotWith(tx, ctx, true)
	if err != nil {
		return err
	}
	if actual != expected {
		return apperr.New(http.StatusBadRequest, 40000, "存储配置已更新，请刷新后重试")
	}
	return nil
}

func (s *Service) requireSpace(ctx context.Context, id int64) (Space, error) {
	if id < 1 {
		return Space{}, spaceNotFound
	}
	found, err := (repository{db: s.db}).spaceByID(ctx, id)
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return Space{}, spaceNotFound
		}
		return Space{}, err
	}
	return found, nil
}

func (s *Service) credentialsOf(snap snapshot) (Credentials, error) {
	if !snap.configured() {
		return Credentials{}, credentialsMissing
	}
	secret, err := s.cipher.Decrypt(snap.Secret)
	if err != nil {
		return Credentials{}, apperr.PublicConfig("请配置 Base64 编码的 32 字节 STORAGE_ENCRYPTION_KEY")
	}
	return Credentials{AccessKeyID: snap.AccessKeyID, AccessKeySecret: secret}, nil
}

// candidate 保存待随绑定一起提交的候选凭据及其密文。
type candidate struct {
	Credentials
	encrypted string
}

// candidateCredentials 在请求未携带完整候选凭据时沿用已保存凭据。
func (s *Service) candidateCredentials(snap snapshot, id, secret *string) (Credentials, *candidate, error) {
	if id == nil && secret == nil {
		creds, err := s.credentialsOf(snap)
		return creds, nil, err
	}
	if id == nil || secret == nil || !validCredential(*id) || !validCredential(*secret) {
		return Credentials{}, nil, apperr.New(http.StatusBadRequest, 40000, "阿里云凭据格式不正确")
	}
	encrypted, err := s.cipher.Encrypt(*secret)
	if err != nil {
		return Credentials{}, nil, apperr.PublicConfig("请配置 Base64 编码的 32 字节 STORAGE_ENCRYPTION_KEY")
	}
	return Credentials{AccessKeyID: *id, AccessKeySecret: *secret}, &candidate{Credentials: Credentials{AccessKeyID: *id, AccessKeySecret: *secret}, encrypted: encrypted}, nil
}

// verifyAllSpaces 验证候选凭据能查询 Bucket，并能访问全部已绑定空间；启用 OSS 时默认空间还必须是公共读。
// 同步会绑定云端全部 Bucket（含私有 Bucket），因此这里只校验访问能力，不把无关私有空间当成凭据错误。
func (s *Service) verifyAllSpaces(ctx context.Context, creds Credentials, snap snapshot) error {
	spaces, err := (repository{db: s.db}).allSpaces(ctx)
	if err != nil {
		return err
	}
	if _, err := s.oss.ListBuckets(ctx, creds); err != nil {
		return err
	}
	for _, row := range spaces {
		if err := s.oss.CheckAccess(ctx, row, creds); err != nil {
			return err
		}
	}
	if snap.Type == providerAliyun && snap.DefaultSpace > 0 {
		destination, err := s.requireSpace(ctx, snap.DefaultSpace)
		if err != nil {
			return err
		}
		if err := s.oss.Validate(ctx, destination, creds); err != nil {
			return err
		}
	}
	return nil
}

func (s *Service) inTransaction(ctx context.Context, fn func(*gorm.DB) error) error {
	return s.db.WithContext(ctx).Transaction(fn)
}

type avatarImage struct {
	contentType string
	extension   string
}

var invalidAvatar = apperr.New(http.StatusBadRequest, 40000, "头像必须是有效的 JPEG、PNG 或 WEBP 图片（不超过 2MB，最多1600万像素）")

// inspectAvatar 先用完整解码确认格式与可读性，再检查像素上限，不信任请求 MIME 或文件后缀。
func inspectAvatar(header *multipart.FileHeader) (avatarImage, []byte, error) {
	if header == nil || header.Size > maxAvatarBytes {
		return avatarImage{}, nil, invalidAvatar
	}
	file, err := header.Open()
	if err != nil {
		return avatarImage{}, nil, invalidAvatar
	}
	defer func() { _ = file.Close() }()
	data, err := io.ReadAll(io.LimitReader(file, maxAvatarBytes+1))
	if err != nil || len(data) == 0 || len(data) > maxAvatarBytes {
		return avatarImage{}, nil, invalidAvatar
	}
	config, format, err := image.DecodeConfig(bytes.NewReader(data))
	if err != nil || config.Width < 1 || config.Height < 1 || int64(config.Width)*int64(config.Height) > maxAvatarPixels {
		return avatarImage{}, nil, invalidAvatar
	}
	// 尺寸受限后再完整解码，拒绝被截断或损坏的图片。
	if _, _, err := image.Decode(bytes.NewReader(data)); err != nil {
		return avatarImage{}, nil, invalidAvatar
	}
	switch format {
	case "jpeg":
		return avatarImage{contentType: "image/jpeg", extension: "jpg"}, data, nil
	case "png":
		return avatarImage{contentType: "image/png", extension: "png"}, data, nil
	case "webp":
		return avatarImage{contentType: "image/webp", extension: "webp"}, data, nil
	default:
		return avatarImage{}, nil, invalidAvatar
	}
}

func randomKey() (string, error) {
	var raw [16]byte
	if _, err := rand.Read(raw[:]); err != nil {
		return "", apperr.Wrap(err, http.StatusInternalServerError, 50000, "生成文件标识失败")
	}
	return hex.EncodeToString(raw[:]), nil
}

var bucketPattern = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{1,61}[a-z0-9]$`)

var regions = map[string]bool{
	"cn-hangzhou": true, "cn-shanghai": true, "cn-wuhan-lr": true, "cn-qingdao": true,
	"cn-beijing": true, "cn-zhangjiakou": true, "cn-huhehaote": true, "cn-wulanchabu": true,
	"cn-shenzhen": true, "cn-heyuan": true, "cn-guangzhou": true, "cn-chengdu": true,
	"cn-zhongwei": true, "cn-hongkong": true, "ap-northeast-1": true, "ap-northeast-2": true,
	"ap-southeast-1": true, "ap-southeast-3": true, "ap-southeast-5": true, "ap-southeast-6": true,
	"ap-southeast-7": true, "ap-southeast-8": true, "sa-east-1": true, "eu-central-1": true,
	"eu-west-1": true, "us-west-1": true, "us-east-1": true, "na-south-1": true,
	"eu-west-2": true, "me-east-1": true,
}

func normalizeSpace(bucketName, regionID, accessDomain string) (Space, error) {
	if !bucketPattern.MatchString(bucketName) {
		return Space{}, apperr.New(http.StatusBadRequest, 40000, "Bucket 名称格式不正确")
	}
	region := strings.TrimPrefix(regionID, "oss-")
	if !regions[region] {
		return Space{}, apperr.New(http.StatusBadRequest, 40000, "请选择支持的阿里云地域")
	}
	domain, err := normalizeDomain(&accessDomain)
	if err != nil {
		return Space{}, err
	}
	return Space{BucketName: bucketName, RegionID: "oss-" + region, AccessDomain: domain}, nil
}

func normalizeDomain(value *string) (*string, error) {
	if value == nil || strings.TrimSpace(*value) == "" {
		return nil, nil
	}
	input := strings.TrimSpace(*value)
	if len(input) > 255 {
		return nil, apperr.New(http.StatusBadRequest, 40000, "访问域名必须是 HTTPS 域名，不包含路径、凭据、查询或片段")
	}
	parsed, err := url.Parse(input)
	if err != nil || parsed.Scheme != "https" || parsed.Host == "" || parsed.User != nil || parsed.RawQuery != "" || parsed.Fragment != "" || (parsed.Path != "" && parsed.Path != "/") || (parsed.Port() != "" && parsed.Port() != "443") {
		return nil, apperr.New(http.StatusBadRequest, 40000, "访问域名必须是 HTTPS 域名，不包含路径、凭据、查询或片段")
	}
	host := strings.ToLower(parsed.Hostname())
	if host == "" {
		return nil, apperr.New(http.StatusBadRequest, 40000, "访问域名必须是 HTTPS 域名，不包含路径、凭据、查询或片段")
	}
	// IPv6 字面量在 URL 中必须带方括号，否则拼出的地址无法解析。
	if strings.Contains(host, ":") {
		host = "[" + host + "]"
	}
	normalized := "https://" + host
	return &normalized, nil
}

func validCredential(value string) bool {
	return value != "" && len(value) <= 128 && strings.IndexFunc(value, func(r rune) bool { return r < '!' || r > '~' }) < 0
}

func sameDestination(expected, actual Space) bool {
	return expected.BucketName == actual.BucketName && expected.RegionID == actual.RegionID
}

func uniqueConflict(err error) bool {
	return err != nil && strings.Contains(strings.ToLower(err.Error()), "duplicate key")
}

// escapeKey 只转义 OSS Object Key 中会破坏 URL 的字符，保留路径分隔符。
func escapeKey(key string) string {
	parts := strings.Split(key, "/")
	for i, part := range parts {
		parts[i] = url.PathEscape(part)
	}
	return strings.Join(parts, "/")
}

// OSSClient 是 OSS 调用的最小边界；测试用实现验证业务规则，不访问外部服务。
type OSSClient interface {
	ListBuckets(context.Context, Credentials) ([]Bucket, error)
	// CheckAccess 只验证凭据能访问空间且地域一致，不要求公共读。
	CheckAccess(context.Context, Space, Credentials) error
	// Validate 在 CheckAccess 之上要求空间实际 ACL 为公共读。
	Validate(context.Context, Space, Credentials) error
	Put(Space, Credentials, string, []byte, string) error
	Delete(Space, Credentials, string) error
}

// Bucket 是云端 Bucket 名称与真实地域。
type Bucket struct {
	BucketName string
	RegionID   string
}

type realOSS struct{}

func (realOSS) client(regionID string, creds Credentials) (*oss.Client, error) {
	client, err := oss.New("https://"+regionID+".aliyuncs.com", creds.AccessKeyID, creds.AccessKeySecret,
		oss.Timeout(5, 10), oss.HTTPClient(&http.Client{Timeout: ossClientTimeout}))
	if err != nil {
		return nil, err
	}
	// 写操作不做自动重试，避免超时后重复创建或重复写入。
	client.Config.RetryTimes = 0
	return client, nil
}

func (o realOSS) ListBuckets(ctx context.Context, creds Credentials) ([]Bucket, error) {
	client, err := o.client("oss-cn-hangzhou", creds)
	if err != nil {
		return nil, storageFailure(err)
	}
	var marker string
	var result []Bucket
	for {
		options := []oss.Option{oss.MaxKeys(ossListPageSize)}
		if marker != "" {
			options = append(options, oss.Marker(marker))
		}
		page, err := client.ListBuckets(options...)
		if err != nil {
			return nil, storageFailure(err)
		}
		for _, row := range page.Buckets {
			region := strings.TrimPrefix(row.Location, "oss-")
			if regions[region] {
				result = append(result, Bucket{BucketName: row.Name, RegionID: "oss-" + region})
			}
		}
		if !page.IsTruncated || page.NextMarker == "" {
			return result, nil
		}
		marker = page.NextMarker
	}
}

func (o realOSS) CheckAccess(ctx context.Context, target Space, creds Credentials) error {
	client, err := o.client(target.RegionID, creds)
	if err != nil {
		return storageFailure(err)
	}
	location, err := client.GetBucketLocation(target.BucketName)
	if err != nil {
		return storageFailure(err)
	}
	region := strings.TrimPrefix(location, "oss-")
	if !regions[region] || "oss-"+region != target.RegionID {
		return apperr.New(http.StatusBadRequest, 40000, "Bucket 实际地域与选择的地域不一致")
	}
	return nil
}

func (o realOSS) Validate(ctx context.Context, target Space, creds Credentials) error {
	if err := o.CheckAccess(ctx, target, creds); err != nil {
		return err
	}
	client, err := o.client(target.RegionID, creds)
	if err != nil {
		return storageFailure(err)
	}
	acl, err := client.GetBucketACL(target.BucketName)
	if err != nil {
		return storageFailure(err)
	}
	if acl.ACL != string(oss.ACLPublicRead) {
		return apperr.New(http.StatusBadRequest, 40000, "头像空间必须使用公共读权限")
	}
	return nil
}

func (o realOSS) Put(target Space, creds Credentials, key string, data []byte, contentType string) error {
	client, err := o.client(target.RegionID, creds)
	if err != nil {
		return storageFailure(err)
	}
	bucket, err := client.Bucket(target.BucketName)
	if err != nil {
		return storageFailure(err)
	}
	return storageFailure(bucket.PutObject(key, bytes.NewReader(data), oss.ContentType(contentType)))
}

func (o realOSS) Delete(target Space, creds Credentials, key string) error {
	client, err := o.client(target.RegionID, creds)
	if err != nil {
		return storageFailure(err)
	}
	bucket, err := client.Bucket(target.BucketName)
	if err != nil {
		return storageFailure(err)
	}
	return storageFailure(bucket.DeleteObject(key))
}

func storageFailure(err error) error {
	if err == nil {
		return nil
	}
	return apperr.Wrap(err, http.StatusInternalServerError, 50000, "阿里云存储操作失败，请检查凭据、权限和空间配置")
}

type repository struct{ db *gorm.DB }

func (r repository) loadConfig(ctx context.Context, keys []string, lock bool) (map[string]string, error) {
	var rows []struct{ ConfigKey, ConfigValue string }
	query := r.db.WithContext(ctx).Table("sys_config").Select("config_key", "config_value").Where("config_key IN ?", keys).Order("config_key ASC")
	if lock {
		query = query.Clauses(clause.Locking{Strength: "UPDATE"})
	}
	if err := query.Find(&rows).Error; err != nil {
		return nil, err
	}
	values := make(map[string]string, len(rows))
	for _, row := range rows {
		values[row.ConfigKey] = row.ConfigValue
	}
	return values, nil
}

func (r repository) updateConfig(ctx context.Context, key, value string) error {
	result := r.db.WithContext(ctx).Table("sys_config").Where("config_key = ?", key).Update("config_value", value)
	if result.Error != nil || result.RowsAffected != 1 {
		return errors.New("存储配置未写入预期记录")
	}
	return nil
}

// requireSpace 在事务内读取空间；不存在时返回与 HTTP 边界一致的业务错误。
func (r repository) requireSpace(ctx context.Context, id int64) (Space, error) {
	row, err := r.spaceByID(ctx, id)
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return Space{}, spaceNotFound
	}
	return row, err
}

func (r repository) countSpaces(ctx context.Context) (int64, error) {
	var total int64
	err := r.db.WithContext(ctx).Table("storage_space").Count(&total).Error
	return total, err
}

func (r repository) pageSpaces(ctx context.Context, offset, limit int) ([]Space, error) {
	var rows []Space
	err := r.db.WithContext(ctx).Table("storage_space").Select("id", "bucket_name", "region_id", "access_domain", "created_at", "updated_at").Order("id ASC").Offset(offset).Limit(limit).Find(&rows).Error
	return rows, err
}

func (r repository) allSpaces(ctx context.Context) ([]Space, error) {
	var rows []Space
	err := r.db.WithContext(ctx).Table("storage_space").Select("id", "bucket_name", "region_id", "access_domain", "created_at", "updated_at").Order("id ASC").Find(&rows).Error
	return rows, err
}

// spaceByID 读取空间但不加锁；需要与删除串行时使用 spaceByIDLocked。
func (r repository) spaceByID(ctx context.Context, id int64) (Space, error) {
	return r.spaceByIDLocked(ctx, id, "")
}

// spaceByIDLocked 可按锁强度读取空间。FOR SHARE 用于上传方在写入文件元数据前
// 阻止并发删除空间；FOR UPDATE 用于删除方自身的串行化。
func (r repository) spaceByIDLocked(ctx context.Context, id int64, strength string) (Space, error) {
	var row Space
	query := r.db.WithContext(ctx).Table("storage_space").Select("id", "bucket_name", "region_id", "access_domain", "created_at", "updated_at").Where("id = ?", id)
	if strength != "" {
		query = query.Clauses(clause.Locking{Strength: strength})
	}
	err := query.Take(&row).Error
	return row, err
}

// spaceByIDShared 以 FOR SHARE 读取，供文件元数据写入前的目的地复核使用。
func (r repository) spaceByIDShared(ctx context.Context, id int64) (Space, error) {
	return r.spaceByIDLocked(ctx, id, "SHARE")
}

func (r repository) insertSpace(ctx context.Context, row *Space) error {
	return r.db.WithContext(ctx).Table("storage_space").Select("bucket_name", "region_id", "access_domain").Create(row).Error
}

func (r repository) updateSpace(ctx context.Context, id int64, fields map[string]any) error {
	result := r.db.WithContext(ctx).Table("storage_space").Where("id = ?", id).Updates(fields)
	if result.Error != nil || result.RowsAffected != 1 {
		return errors.New("存储空间未写入预期记录")
	}
	return nil
}

func (r repository) deleteSpace(ctx context.Context, id int64) (bool, error) {
	result := r.db.WithContext(ctx).Table("storage_space").Where("id = ?", id).Delete(&Space{})
	return result.RowsAffected == 1, result.Error
}

func (r repository) countFilesBySpace(ctx context.Context, id int64) (int64, error) {
	var count int64
	err := r.db.WithContext(ctx).Table("storage_file").Where("space_id = ?", id).Count(&count).Error
	return count, err
}

func (r repository) insertFile(ctx context.Context, row *fileRecord) error {
	return r.db.WithContext(ctx).Table("storage_file").Select("provider", "space_id", "storage_key", "content_type", "size_bytes").Create(row).Error
}

func (r repository) fileByID(ctx context.Context, id int64, lock bool) (fileRecord, error) {
	var row fileRecord
	query := r.db.WithContext(ctx).Table("storage_file").Select("id", "provider", "space_id", "storage_key", "content_type", "size_bytes").Where("id = ?", id)
	if lock {
		query = query.Clauses(clause.Locking{Strength: "UPDATE"})
	}
	err := query.Take(&row).Error
	return row, err
}

func (r repository) deleteFile(ctx context.Context, id int64) error {
	result := r.db.WithContext(ctx).Table("storage_file").Where("id = ?", id).Delete(&fileRecord{})
	if result.Error != nil || result.RowsAffected != 1 {
		return errors.New("文件元数据未删除预期记录")
	}
	return nil
}
