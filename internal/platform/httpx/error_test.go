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

func TestWriteErrorUsesAtlasResponseContract(t *testing.T) {
	gin.SetMode(gin.TestMode)
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	router := gin.New()
	router.Use(middleware.RequestID())
	router.GET("/", func(c *gin.Context) {
		httpx.WriteError(c, logger, apperr.New(http.StatusBadRequest, 40000, "参数不合法"))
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
	if body.Code != 40000 || body.Msg != "参数不合法" || body.Data != nil {
		t.Fatalf("错误响应不符合 Atlas 统一响应结构：%+v", body)
	}
	if response.Header().Get("X-Request-ID") == "" {
		t.Fatal("响应头必须包含 X-Request-ID")
	}
}

func TestWriteErrorDoesNotExposeInternalError(t *testing.T) {
	gin.SetMode(gin.TestMode)
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	router := gin.New()
	router.GET("/", func(c *gin.Context) {
		httpx.WriteError(c, logger, apperr.Wrap(io.ErrUnexpectedEOF, http.StatusInternalServerError, 50000, "数据库密码不应暴露"))
	})

	response := httptest.NewRecorder()
	router.ServeHTTP(response, httptest.NewRequest(http.MethodGet, "/", nil))

	if response.Code != http.StatusInternalServerError {
		t.Fatalf("期望状态码 500，实际 %d", response.Code)
	}
	if strings.Contains(response.Body.String(), "数据库密码") {
		t.Fatalf("内部错误不应泄露到响应：%s", response.Body.String())
	}
	if !strings.Contains(response.Body.String(), `"msg":"服务器内部错误"`) {
		t.Fatalf("服务器错误应使用统一安全提示：%s", response.Body.String())
	}
}
