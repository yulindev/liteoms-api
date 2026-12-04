package server

import (
	"log/slog"
	"net/http"

	"github.com/gin-gonic/gin"
)

// NewHandler 创建健康检查路由和异常恢复中间件。
func NewHandler(logger *slog.Logger) http.Handler {
	// router 是处理 HTTP 请求的 Gin 路由器。
	router := gin.New()
	router.Use(gin.CustomRecovery(func(c *gin.Context, recovered any) {
		logger.Error("请求处理发生异常", "path", c.Request.URL.Path)
		c.AbortWithStatus(http.StatusInternalServerError)
	}))
	router.GET("/health", func(c *gin.Context) {
		c.JSON(http.StatusOK, gin.H{"status": "ok"})
	})
	return router
}
