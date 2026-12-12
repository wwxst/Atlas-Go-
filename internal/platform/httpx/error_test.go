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

// TestWriteSuccessUsesAtlasResponseContract 防止成功响应回退到错误响应的字符串消息，或省略空字段。
func TestWriteSuccessUsesAtlasResponseContract(t *testing.T) {
	gin.SetMode(gin.TestMode)
	for _, tc := range []struct {
		name string
		data any
		want string
	}{
		{name: "无数据", want: `null`},
		{name: "有数据", data: gin.H{"accountId": "123"}, want: `{"accountId":"123"}`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			router := gin.New()
			router.GET("/", func(c *gin.Context) { httpx.WriteSuccess(c, tc.data) })
			response := httptest.NewRecorder()
			router.ServeHTTP(response, httptest.NewRequest(http.MethodGet, "/", nil))

			var body struct {
				Code int             `json:"code"`
				Msg  json.RawMessage `json:"msg"`
				Data json.RawMessage `json:"data"`
			}
			if err := json.Unmarshal(response.Body.Bytes(), &body); err != nil {
				t.Fatalf("解析成功响应失败：%v", err)
			}
			if response.Code != http.StatusOK || body.Code != 200 || string(body.Msg) != "null" || string(body.Data) != tc.want {
				t.Fatalf("成功响应不符合 Atlas 统一契约：HTTP %d, %s", response.Code, response.Body)
			}
		})
	}
}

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

func TestWriteErrorHidesMessageForInvalidStatus(t *testing.T) {
	gin.SetMode(gin.TestMode)
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	router := gin.New()
	router.GET("/", func(c *gin.Context) {
		// 非法状态码回落到 500 时，同样不能回显业务消息。
		httpx.WriteError(c, logger, apperr.New(0, 40000, "内部细节不应暴露"))
	})

	response := httptest.NewRecorder()
	router.ServeHTTP(response, httptest.NewRequest(http.MethodGet, "/", nil))

	if response.Code != http.StatusInternalServerError {
		t.Fatalf("期望状态码 500，实际 %d", response.Code)
	}
	if strings.Contains(response.Body.String(), "内部细节") {
		t.Fatalf("非法状态码的错误不应回显消息：%s", response.Body.String())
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
