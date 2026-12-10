package server

import (
	"bytes"
	"github.com/gin-gonic/gin"
	"github.com/go-sql-driver/mysql"
	"github.com/yulindev/liteoms-api/internal/apiutil"
	"io"
	"log/slog"
	"net/http/httptest"
	"strings"
	"testing"
)

// TestSafeLogs 验证开发与发布模式均不转储凭据、路径参数、业务正文或异常原文。
func TestSafeLogs(t *testing.T) {
	for _, mode := range []string{gin.DebugMode, gin.ReleaseMode} {
		t.Run(mode, func(t *testing.T) {
			priorMode := gin.Mode()
			priorOut, priorErr := gin.DefaultWriter, gin.DefaultErrorWriter
			t.Cleanup(func() { gin.SetMode(priorMode); gin.DefaultWriter, gin.DefaultErrorWriter = priorOut, priorErr })
			gin.SetMode(mode)
			var logs, ginErrors bytes.Buffer
			gin.DefaultWriter = io.Discard
			gin.DefaultErrorWriter = &ginErrors
			router := NewHandler(slog.New(slog.NewJSONHandler(&logs, nil)), nil, false).(*gin.Engine)
			router.POST("/probe/:id", func(c *gin.Context) { panic("sensitive-panic-marker") })
			router.GET("/database-error", func(c *gin.Context) {
				apiutil.Fail(c, &mysql.MySQLError{Number: 1146, Message: "sensitive-sql-marker"})
			})
			var previous string
			for _, path := range []string{"/probe/private-path-marker?phone=sensitive-query-marker", "/database-error"} {
				method := "GET"
				if strings.HasPrefix(path, "/probe/") {
					method = "POST"
				}
				req := httptest.NewRequest(method, path, strings.NewReader(`{"password":"sensitive-body-marker"}`))
				req.Header.Set("Cookie", "liteoms_session=sensitive-cookie-marker")
				req.Header.Set("Authorization", "Bearer sensitive-auth-marker")
				req.Header.Set("X-Request-ID", "sensitive-client-trace-marker")
				rec := httptest.NewRecorder()
				router.ServeHTTP(rec, req)
				trace := rec.Header().Get("X-Request-ID")
				if rec.Code != 500 || len(trace) != 32 || trace == previous {
					t.Fatalf("状态或追踪标识错误：%d", rec.Code)
				}
				previous = trace
				if !strings.Contains(logs.String(), trace) {
					t.Fatal("日志未关联请求")
				}
				if !strings.Contains(rec.Body.String(), "internal_error") {
					t.Fatal("异常响应不完整")
				}
			}
			for _, marker := range []string{"sensitive-", "private-path-marker"} {
				if strings.Contains(logs.String()+ginErrors.String(), marker) {
					t.Fatal("日志泄漏受限信息")
				}
			}
			if !strings.Contains(logs.String(), "/probe/:id") || !strings.Contains(logs.String(), "1146") {
				t.Fatal("安全诊断字段缺失")
			}
		})
	}
}

// TestNotReadyWithoutDatabase 保持存活与就绪语义独立。
func TestNotReadyWithoutDatabase(t *testing.T) {
	router := NewHandler(slog.New(slog.NewTextHandler(io.Discard, nil)), nil, false)
	for _, entry := range []struct {
		path   string
		status int
	}{{"/health", 200}, {"/ready", 503}} {
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, httptest.NewRequest("GET", entry.path, nil))
		if rec.Code != entry.status {
			t.Fatalf("%s: %d", entry.path, rec.Code)
		}
	}
}
