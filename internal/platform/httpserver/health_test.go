package httpserver

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/gin-gonic/gin"

	"github.com/wwxst/Atlas-Go-/internal/platform/httpserver/middleware"
)

// TestHealthResponsesUseCamelCaseRequestID 验证健康检查响应遵循 JSON camelCase 契约。
func TestHealthResponsesUseCamelCaseRequestID(t *testing.T) {
	gin.SetMode(gin.TestMode)
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))

	testCases := []struct {
		name           string
		path           string
		expectedStatus int
		readinessCheck func(context.Context) error
		handler        func(*HealthHandler, *gin.Context)
	}{
		{
			name:           "存活检查",
			path:           "/health/live",
			expectedStatus: http.StatusOK,
			handler: func(health *HealthHandler, c *gin.Context) {
				health.Live(c)
			},
		},
		{
			name:           "就绪检查依赖不可用",
			path:           "/health/ready",
			expectedStatus: http.StatusServiceUnavailable,
			readinessCheck: func(context.Context) error {
				return errors.New("数据库不可用（PostgreSQL）")
			},
			handler: func(health *HealthHandler, c *gin.Context) {
				health.Ready(c)
			},
		},
		{
			name:           "就绪检查成功",
			path:           "/health/ready",
			expectedStatus: http.StatusOK,
			readinessCheck: func(context.Context) error {
				return nil
			},
			handler: func(health *HealthHandler, c *gin.Context) {
				health.Ready(c)
			},
		},
	}

	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			router := gin.New()
			router.Use(middleware.RequestID())

			health := NewHealthHandler(logger, testCase.readinessCheck)
			router.GET(testCase.path, func(c *gin.Context) {
				testCase.handler(health, c)
			})

			response := httptest.NewRecorder()
			request := httptest.NewRequest(http.MethodGet, testCase.path, nil)
			router.ServeHTTP(response, request)

			if response.Code != testCase.expectedStatus {
				t.Fatalf("期望状态码 %d，实际 %d", testCase.expectedStatus, response.Code)
			}

			var body map[string]any
			if err := json.Unmarshal(response.Body.Bytes(), &body); err != nil {
				t.Fatalf("解析健康检查响应失败：%v", err)
			}
			requestID, ok := body["requestId"].(string)
			if !ok || requestID == "" {
				t.Fatalf("响应必须包含非空 requestId：%v", body)
			}
			if _, exists := body["request_id"]; exists {
				t.Fatalf("响应不应包含 snake_case 字段 request_id：%v", body)
			}
		})
	}
}
