package middleware

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/gin-gonic/gin"

	"github.com/wwxst/Atlas-Go-/internal/platform/logging"
)

func TestRequestIDGeneratesIDWhenHeaderMissing(t *testing.T) {
	gin.SetMode(gin.TestMode)
	router := gin.New()
	router.Use(RequestID())
	router.GET("/", func(c *gin.Context) {
		c.String(http.StatusOK, logging.RequestID(c.Request.Context()))
	})

	response := httptest.NewRecorder()
	request := httptest.NewRequest(http.MethodGet, "/", nil)
	router.ServeHTTP(response, request)

	requestID := response.Header().Get(requestIDHeader)
	if response.Code != http.StatusOK {
		t.Fatalf("期望状态码 200，实际 %d", response.Code)
	}
	if !validRequestID(requestID) {
		t.Fatalf("生成的 request_id 不合法：%q", requestID)
	}
	if response.Body.String() != requestID {
		t.Fatalf("上下文 request_id 与响应头不一致：header=%q body=%q", requestID, response.Body.String())
	}
}

func TestRequestIDKeepsValidUpstreamID(t *testing.T) {
	gin.SetMode(gin.TestMode)
	router := gin.New()
	router.Use(RequestID())
	router.GET("/", func(c *gin.Context) {
		c.Status(http.StatusNoContent)
	})

	request := httptest.NewRequest(http.MethodGet, "/", nil)
	request.Header.Set(requestIDHeader, "gateway-request_123")
	response := httptest.NewRecorder()
	router.ServeHTTP(response, request)

	if got := response.Header().Get(requestIDHeader); got != "gateway-request_123" {
		t.Fatalf("期望保留上游 request_id，实际 %q", got)
	}
}

func TestRequestIDReplacesInvalidUpstreamID(t *testing.T) {
	gin.SetMode(gin.TestMode)
	router := gin.New()
	router.Use(RequestID())
	router.GET("/", func(c *gin.Context) {
		c.Status(http.StatusNoContent)
	})

	request := httptest.NewRequest(http.MethodGet, "/", nil)
	request.Header.Set(requestIDHeader, "invalid request id")
	response := httptest.NewRecorder()
	router.ServeHTTP(response, request)

	if got := response.Header().Get(requestIDHeader); !validRequestID(got) {
		t.Fatalf("非法上游 ID 应被替换，实际 %q", got)
	}
}
