package server

import (
	"database/sql"
	"log/slog"
	"net/http"

	"github.com/gin-gonic/gin"
	"github.com/yulindev/liteoms-api/internal/auth"
	"github.com/yulindev/liteoms-api/internal/channel"
	"github.com/yulindev/liteoms-api/internal/dictionary"
	"github.com/yulindev/liteoms-api/internal/importjob"
	"github.com/yulindev/liteoms-api/internal/inventory"
	"github.com/yulindev/liteoms-api/internal/order"
	"github.com/yulindev/liteoms-api/internal/product"
	"github.com/yulindev/liteoms-api/internal/user"
	"github.com/yulindev/liteoms-api/internal/warehouse"
)

// NewHandler 创建健康检查路由和异常恢复中间件。
func NewHandler(logger *slog.Logger, db *sql.DB, secureCookie bool) http.Handler {
	// router 是处理 HTTP 请求的 Gin 路由器。
	router := gin.New()
	router.Use(requestContext(), requestLogging(logger), safeRecovery())
	router.GET("/ready", readiness(db))
	router.GET("/health", func(c *gin.Context) {
		c.JSON(http.StatusOK, gin.H{"status": "ok"})
	})
	if db != nil {
		// authentication 为用户接口提供身份校验。
		authentication := auth.Handler{DB: db, SecureCookie: secureCookie}
		authentication.Register(router)
		(user.Handler{DB: db}).Register(router, authentication)
		(product.Handler{DB: db}).Register(router, authentication)
		(dictionary.Handler{DB: db}).Register(router, authentication)
		(inventory.Handler{DB: db}).Register(router, authentication)
		(warehouse.Handler{DB: db}).Register(router, authentication)
		(order.Handler{DB: db}).Register(router, authentication)
		(channel.Handler{DB: db}).Register(router, authentication)
		(importjob.Handler{DB: db}).Register(router, authentication)
	}
	return router
}
