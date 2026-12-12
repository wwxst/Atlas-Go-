package storage

import (
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"strconv"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/wwxst/Atlas-Go-/internal/platform/httpx"
)

type handler struct {
	service *Service
	logger  *slog.Logger
}

// Register 挂载管理端存储接口，调用方必须传入已要求系统用户身份的路由组。
func Register(group *gin.RouterGroup, service *Service, logger *slog.Logger) {
	h := handler{service: service, logger: logger}
	group.GET("/storage/settings", h.settings)
	group.PUT("/storage/settings", h.updateSettings)
	group.GET("/storage/oss/credentials", h.credentials)
	group.PUT("/storage/oss/credentials", h.updateCredentials)
	group.GET("/storage/spaces", h.spaces)
	group.POST("/storage/spaces", h.bindSpace)
	group.POST("/storage/spaces/sync", h.syncSpaces)
	group.PUT("/storage/spaces/:id/default", h.setDefault)
	group.PATCH("/storage/spaces/:id/domain", h.updateDomain)
	group.DELETE("/storage/spaces/:id", h.deleteSpace)
}

// RegisterPublic 挂载无需 Token 的头像文件读取。
func RegisterPublic(router *gin.Engine, service *Service, logger *slog.Logger) {
	h := handler{service: service, logger: logger}
	router.GET("/files/:id", h.file)
	router.HEAD("/files/:id", h.file)
}

func (h handler) respond(c *gin.Context, data any, err error) {
	if err != nil {
		httpx.WriteError(c, h.logger, err)
		return
	}
	httpx.WriteSuccess(c, data)
}

func (h handler) settings(c *gin.Context) {
	result, err := h.service.Settings(c.Request.Context())
	h.respond(c, result, err)
}

func (h handler) updateSettings(c *gin.Context) {
	var request struct {
		StorageType string `json:"storageType"`
	}
	if !decodeStorageJSON(c, &request) {
		h.respond(c, nil, badRequest)
		return
	}
	result, err := h.service.UpdateType(c.Request.Context(), request.StorageType)
	h.respond(c, result, err)
}

func (h handler) credentials(c *gin.Context) {
	result, err := h.service.Credentials(c.Request.Context())
	h.respond(c, result, err)
}

func (h handler) updateCredentials(c *gin.Context) {
	var request struct {
		AccessKeyID     string `json:"accessKeyId"`
		AccessKeySecret string `json:"accessKeySecret"`
	}
	if !decodeStorageJSON(c, &request) {
		h.respond(c, nil, badRequest)
		return
	}
	result, err := h.service.UpdateCredentials(c.Request.Context(), request.AccessKeyID, request.AccessKeySecret)
	h.respond(c, result, err)
}

func (h handler) spaces(c *gin.Context) {
	page, pageSize, err := pagination(c.Request.URL.Query())
	if err != nil {
		h.respond(c, nil, err)
		return
	}
	result, err := h.service.Spaces(c.Request.Context(), page, pageSize)
	h.respond(c, result, err)
}

func (h handler) bindSpace(c *gin.Context) {
	var request struct {
		BucketName       string  `json:"bucketName"`
		RegionID         string  `json:"regionId"`
		AccessDomain     string  `json:"accessDomain"`
		AccessPermission string  `json:"accessPermission"`
		AccessKeyID      *string `json:"accessKeyId"`
		AccessKeySecret  *string `json:"accessKeySecret"`
	}
	if !decodeStorageJSON(c, &request) {
		h.respond(c, nil, badRequest)
		return
	}
	result, err := h.service.BindSpace(c.Request.Context(), request.BucketName, request.RegionID, request.AccessDomain, request.AccessPermission, request.AccessKeyID, request.AccessKeySecret)
	h.respond(c, result, err)
}

func (h handler) syncSpaces(c *gin.Context) {
	result, err := h.service.SyncSpaces(c.Request.Context())
	h.respond(c, result, err)
}

func (h handler) setDefault(c *gin.Context) {
	id, err := pathID(c)
	if err != nil {
		h.respond(c, nil, err)
		return
	}
	result, err := h.service.SetDefaultSpace(c.Request.Context(), id)
	h.respond(c, result, err)
}

func (h handler) updateDomain(c *gin.Context) {
	id, err := pathID(c)
	if err != nil {
		h.respond(c, nil, err)
		return
	}
	var request struct {
		AccessDomain *string `json:"accessDomain"`
	}
	if !decodeStorageJSON(c, &request) {
		h.respond(c, nil, badRequest)
		return
	}
	result, err := h.service.UpdateDomain(c.Request.Context(), id, request.AccessDomain)
	h.respond(c, result, err)
}

func (h handler) deleteSpace(c *gin.Context) {
	id, err := pathID(c)
	if err != nil {
		h.respond(c, nil, err)
		return
	}
	h.respond(c, nil, h.service.DeleteSpace(c.Request.Context(), id))
}

func (h handler) file(c *gin.Context) {
	id, err := pathID(c)
	if err != nil {
		httpx.WriteError(c, h.logger, err)
		return
	}
	record, location, err := h.service.Content(c.Request.Context(), id)
	if err != nil {
		httpx.WriteError(c, h.logger, err)
		return
	}
	c.Header("X-Content-Type-Options", "nosniff")
	if record.Provider == providerAliyun {
		c.Redirect(http.StatusFound, location)
		return
	}
	c.Header("Content-Type", record.ContentType)
	f, err := h.service.OpenLocal(location)
	if err != nil {
		httpx.WriteError(c, h.logger, err)
		return
	}
	defer func() { _ = f.Close() }()
	// ServeContent 负责 Content-Length、HEAD 和 Range；文件系统修改时间不对外暴露。
	http.ServeContent(c.Writer, c.Request, "", time.Time{}, f)
}

func pathID(c *gin.Context) (int64, error) {
	id, err := strconv.ParseInt(c.Param("id"), 10, 64)
	if err != nil || id < 1 {
		return 0, badRequest
	}
	return id, nil
}

func pagination(values url.Values) (int, int, error) {
	page, size := 1, 15
	// 用 32 位上限解析，避免超大页码在 (page-1)*pageSize 时溢出后回落到第一页。
	if raw := values.Get("page"); raw != "" {
		parsed, err := strconv.ParseInt(raw, 10, 32)
		if err != nil {
			return 0, 0, badRequest
		}
		page = int(parsed)
	}
	if raw := values.Get("pageSize"); raw != "" {
		parsed, err := strconv.ParseInt(raw, 10, 32)
		if err != nil {
			return 0, 0, badRequest
		}
		size = int(parsed)
	}
	if page < 1 || size < 1 || size > 100 {
		return 0, 0, badRequest
	}
	return page, size, nil
}

func decodeStorageJSON(c *gin.Context, dst any) bool {
	controller := http.NewResponseController(c.Writer)
	if err := controller.SetReadDeadline(time.Now().Add(5 * time.Second)); err != nil && !errors.Is(err, http.ErrNotSupported) {
		return false
	}
	decoder := json.NewDecoder(http.MaxBytesReader(c.Writer, c.Request.Body, 16<<10))
	if err := decoder.Decode(dst); err != nil {
		return false
	}
	var extra json.RawMessage
	if err := decoder.Decode(&extra); err != io.EOF {
		return false
	}
	return true
}
