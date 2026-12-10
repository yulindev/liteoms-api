package server

import (
	"context"
	"database/sql"
	"github.com/gin-gonic/gin"
	"github.com/yulindev/liteoms-api/internal/database"
	"time"
)

// readiness 独立于进程存活检查；整个数据库检查共享一秒截止时间，不向客户端泄漏连接或结构细节。
func readiness(db *sql.DB) gin.HandlerFunc {
	return func(c *gin.Context) {
		ctx, cancel := context.WithTimeout(c.Request.Context(), time.Second)
		defer cancel()
		if db == nil {
			c.Set("safe_error_code", "not_ready")
			c.JSON(503, gin.H{"code": "not_ready", "error": "服务尚未就绪"})
			return
		}
		if err := database.CheckSchema(ctx, db); err != nil {
			c.Set("safe_error_code", "not_ready")
			c.JSON(503, gin.H{"code": "not_ready", "error": "服务尚未就绪"})
			return
		}
		c.JSON(200, gin.H{"status": "ready"})
	}
}
