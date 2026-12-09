package httpx_test

import (
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"

	"github.com/wwxst/Atlas-Go-/internal/platform/apperr"
	"github.com/wwxst/Atlas-Go-/internal/platform/httpserver/middleware"
	"github.com/wwxst/Atlas-Go-/internal/platform/httpx"
)

func TestWriteErrorUsesApplicationStatusAndSafeMessage(t *testing.T) {
	gin.SetMode(gin.TestMode)
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	router := gin.New()
	router.Use(middleware.RequestID())
	router.GET("/", func(c *gin.Context) {
		httpx.WriteError(c, logger, apperr.New(http.StatusBadRequest, "invalid_input", "参数不合法"))
	})

	response := httptest.NewRecorder()
	router.ServeHTTP(response, httptest.NewRequest(http.MethodGet, "/", nil))

	if response.Code != http.StatusBadRequest {
		t.Fatalf("期望状态码 400，实际 %d", response.Code)
	}

	var body httpx.ErrorResponse
	if err := json.Unmarshal(response.Body.Bytes(), &body); err != nil {
		t.Fatalf("解析错误响应失败：%v", err)
	}
	if body.Code != "invalid_input" || body.Message != "参数不合法" {
		t.Fatalf("错误响应内容不符合预期：%+v", body)
	}
	if body.RequestID == "" {
		t.Fatal("错误响应必须包含 request_id")
	}
}

func TestWriteErrorDoesNotExposeInternalError(t *testing.T) {
	gin.SetMode(gin.TestMode)
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	router := gin.New()
	router.GET("/", func(c *gin.Context) {
		httpx.WriteError(c, logger, apperr.Wrap(io.ErrUnexpectedEOF, http.StatusInternalServerError, "internal_error", "数据库密码不应暴露"))
	})

	response := httptest.NewRecorder()
	router.ServeHTTP(response, httptest.NewRequest(http.MethodGet, "/", nil))

	if response.Code != http.StatusInternalServerError {
		t.Fatalf("期望状态码 500，实际 %d", response.Code)
	}
	if strings.Contains(response.Body.String(), "数据库密码") {
		t.Fatalf("内部错误不应泄露到响应：%s", response.Body.String())
	}
}
