package dashboard

import (
	"context"
	"database/sql"
	"github.com/gin-gonic/gin"
	"github.com/yulindev/liteoms-api/internal/apiutil"
	"github.com/yulindev/liteoms-api/internal/auth"
	"github.com/yulindev/liteoms-api/internal/identity"
	"time"
)

// Handler 仅适配受信会话、查询参数及安全响应。
type Handler struct{ DB *sql.DB }

// Register 概览允许已登录用户访问，各业务区块独立按能力返回。
func (h Handler) Register(r *gin.Engine, a auth.Handler) {
	r.GET("/dashboard/overview", a.Authenticate(), func(c *gin.Context) {
		page, size, err := apiutil.Page(c)
		if err != nil {
			apiutil.Fail(c, err)
			return
		}
		q := Query{Page: page, PageSize: size}
		if value := c.Query("warehouse_id"); value != "" {
			q.WarehouseID, err = apiutil.ID(value)
			if err != nil {
				apiutil.Fail(c, err)
				return
			}
		}
		user, _ := auth.CurrentUser(c)
		ctx, cancel := context.WithTimeout(c.Request.Context(), 5*time.Second)
		defer cancel()
		out, err := (Service{DB: h.DB}).Overview(ctx, identity.User(user), q)
		if err != nil {
			apiutil.Fail(c, err)
			return
		}
		c.JSON(200, out)
	})
}
