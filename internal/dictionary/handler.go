package dictionary

import (
	"database/sql"
	"fmt"
	"github.com/gin-gonic/gin"
	"github.com/yulindev/liteoms-api/internal/apiutil"
	"github.com/yulindev/liteoms-api/internal/auth"
)

// Handler 只处理 HTTP 和可信认证身份，数据及事务由 Service 管理。
type Handler struct{ DB *sql.DB }

// Register 管理接口只对管理员开放，快照允许当前组织的已登录业务用户读取。
func (h Handler) Register(r *gin.Engine, a auth.Handler) {
	g := r.Group("/dictionary-types", a.Authenticate())
	g.GET("", auth.Require("dictionary:read"), h.list(false))
	g.GET("/:id", auth.Require("dictionary:read"), h.detail(false))
	g.POST("", auth.Require("dictionary:write"), h.save(false, false, false))
	g.PUT("/:id", auth.Require("dictionary:write"), h.save(false, true, false))
	g.PUT("/:id/status", auth.Require("dictionary:status"), h.save(false, true, true))
	g.GET("/:id/items", auth.Require("dictionary:read"), h.list(true))
	g.GET("/:id/items/:itemId", auth.Require("dictionary:read"), h.detail(true))
	g.POST("/:id/items", auth.Require("dictionary:write"), h.save(true, false, false))
	g.PUT("/:id/items/:itemId", auth.Require("dictionary:write"), h.save(true, true, false))
	g.PUT("/:id/items/:itemId/status", auth.Require("dictionary:status"), h.save(true, true, true))
	r.GET("/dictionaries/snapshot", a.Authenticate(), h.snapshot)
}

// resourceIDs 解析嵌套归属及当前资源，拒绝零值和超出安全整数的 ID。
func resourceIDs(c *gin.Context, item, existing bool) (uint64, uint64, error) {
	var parent, id uint64
	var err error
	if item {
		parent, err = apiutil.ID(c.Param("id"))
		if err != nil {
			return 0, 0, err
		}
		if existing {
			id, err = apiutil.ID(c.Param("itemId"))
		}
	} else if existing {
		id, err = apiutil.ID(c.Param("id"))
	}
	return parent, id, err
}

// list 分页管理查询含停用项，不复用业务可用快照。
func (h Handler) list(item bool) gin.HandlerFunc {
	return func(c *gin.Context) {
		parent, _, err := resourceIDs(c, item, false)
		if err != nil {
			apiutil.Fail(c, err)
			return
		}
		page, size, err := apiutil.Page(c)
		if err != nil {
			apiutil.Fail(c, err)
			return
		}
		out, err := (Service{h.DB}).List(c.Request.Context(), parent, Query{page, size, c.Query("keyword"), c.Query("status"), c.Query("source")})
		if err != nil {
			apiutil.Fail(c, err)
			return
		}
		c.JSON(200, out)
	}
}

// detail 支持地址定位以及冲突后的主动重新读取。
func (h Handler) detail(item bool) gin.HandlerFunc {
	return func(c *gin.Context) {
		parent, id, err := resourceIDs(c, item, true)
		if err != nil {
			apiutil.Fail(c, err)
			return
		}
		out, err := (Service{h.DB}).Detail(c.Request.Context(), parent, id)
		if err != nil {
			apiutil.Fail(c, err)
			return
		}
		c.JSON(200, out)
	}
}

// save 不接受客户端操作人及来源，返回完整最新资源和全局字典版本。
func (h Handler) save(item, existing, state bool) gin.HandlerFunc {
	return func(c *gin.Context) {
		parent, id, err := resourceIDs(c, item, existing)
		if err != nil {
			apiutil.Fail(c, err)
			return
		}
		var input Input
		if err = apiutil.Decode(c, &input); err != nil {
			apiutil.Fail(c, err)
			return
		}
		user, _ := auth.CurrentUser(c)
		out, err := (Service{h.DB}).Save(c.Request.Context(), user.ID, parent, id, state, input)
		if err != nil {
			apiutil.Fail(c, err)
			return
		}
		c.JSON(200, out)
	}
}

// snapshot 鉴权完成后才比较 ETag，304 没有 JSON 正文，禁止共享代理跨账号缓存。
func (h Handler) snapshot(c *gin.Context) {
	user, _ := auth.CurrentUser(c)
	out, tag, err := (Service{h.DB}).Snapshot(c.Request.Context(), fmt.Sprintf("user:%d", user.ID))
	if err != nil {
		apiutil.Fail(c, err)
		return
	}
	c.Header("Cache-Control", "private, no-cache")
	c.Header("Vary", "Cookie")
	c.Header("ETag", tag)
	if MatchesETag(c.GetHeader("If-None-Match"), tag) {
		c.Status(304)
		return
	}
	c.JSON(200, out)
}
