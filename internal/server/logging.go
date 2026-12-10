package server

import (
	"github.com/gin-gonic/gin"
	"log/slog"
	"time"
)

// requestLogging 仅记录允许字段；路由模板不携带路径参数、查询、请求头或正文。
func requestLogging(logger *slog.Logger) gin.HandlerFunc {
	return func(c *gin.Context) {
		started := time.Now()
		c.Next()
		route := c.FullPath()
		if route == "" {
			route = "unmatched"
		}
		fields := []any{"request_id", c.GetString("trace_id"), "method", c.Request.Method, "route", route, "status", c.Writer.Status(), "duration_ms", time.Since(started).Milliseconds()}
		// 旧模块尚无业务码时仍提供安全的状态分类，不读取响应或错误原文。
		code := c.GetString("safe_error_code")
		if code == "" && c.Writer.Status() >= 500 {
			code = "internal_error"
		} else if code == "" && c.Writer.Status() >= 400 {
			code = "request_rejected"
		}
		if code != "" {
			fields = append(fields, "code", code)
		}
		if number, ok := c.Get("safe_database_number"); ok {
			fields = append(fields, "database_number", number)
		}
		if c.Writer.Status() >= 500 {
			logger.Error("HTTP 请求失败", fields...)
		} else if c.Writer.Status() >= 400 {
			logger.Debug("HTTP 请求被拒绝", fields...)
		} else {
			logger.Info("HTTP 请求完成", fields...)
		}
	}
}
