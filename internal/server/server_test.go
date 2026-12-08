package server

import (
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"testing"
)

// TestHealth 验证健康检查的状态码与响应内容。
func TestHealth(t *testing.T) {
	// logger 用于接收测试过程中的服务日志。
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	// response 记录健康检查响应。
	response := httptest.NewRecorder()
	// request 是健康检查请求。
	request := httptest.NewRequest(http.MethodGet, "/health", nil)
	NewHandler(logger, nil, false).ServeHTTP(response, request)
	if response.Code != http.StatusOK {
		t.Fatalf("状态码 = %d，期望 %d", response.Code, http.StatusOK)
	}
	// body 保存解析后的健康检查响应。
	var body map[string]string
	if err := json.Unmarshal(response.Body.Bytes(), &body); err != nil {
		t.Fatalf("解析响应失败: %v", err)
	}
	if body["status"] != "ok" {
		t.Fatalf("健康状态 = %q，期望 ok", body["status"])
	}
}
