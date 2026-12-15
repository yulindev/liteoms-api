// Package warehouse 管理仓库及唯一默认仓库，不负责库存数量。
package warehouse

import (
	"database/sql"
	"github.com/gin-gonic/gin"
	"github.com/yulindev/liteoms-api/internal/apiutil"
	"github.com/yulindev/liteoms-api/internal/auth"
)

// Handler 保存仓库应用使用的数据库连接池。
type Handler struct{ DB *sql.DB }

// Item 是仓库展示字段；默认值通过单例设置表关联得到。
type Item struct {
	ID        uint64 `json:"id"`         // 内部资源标识，接口使用安全整数
	Code      string `json:"code"`       // 创建后不可修改的业务编码
	Name      string `json:"name"`       // 供用户识别的名称
	Status    string `json:"status"`     // 当前业务状态，允许值由服务校验
	IsDefault bool   `json:"is_default"` // 是否为唯一默认仓库
}

// Register 注册按具体能力授权的仓库查询和维护接口。
func (h Handler) Register(r *gin.Engine, a auth.Handler) {
	g := r.Group("/warehouses", a.Authenticate())
	g.GET("", auth.Require("warehouse:read"), h.list)
	lookups := r.Group("/lookups/warehouses", a.Authenticate(), auth.Require("warehouse:read", "order:read", "order:create", "inventory:read", "inventory:admit", "channel:store-write", "import:read"))
	lookups.GET("", h.list)
	lookups.GET("/:id", h.lookup)
	g.POST("", auth.Require("warehouse:write"), h.save)
	g.PUT("/:id", auth.Require("warehouse:write"), h.save)
	g.PUT("/:id/status", auth.Require("warehouse:status"), h.status)
	g.PUT("/:id/default", auth.Require("warehouse:default"), h.defaultWarehouse)
}

// list 适配分页与筛选，SQL 和业务输入校验由查询层维护。
func (h Handler) list(c *gin.Context) {
	page, size, err := apiutil.Page(c)
	if err != nil {
		apiutil.Fail(c, err)
		return
	}
	out, err := (QueryService{DB: h.DB}).List(c.Request.Context(), Query{Page: page, PageSize: size, Keyword: c.Query("keyword"), Status: c.Query("status")})
	if err != nil {
		apiutil.Fail(c, err)
		return
	}
	c.JSON(200, out)
}

// lookup 回显已选择仓库，停用仓仍可查询，不代替写入权限校验。
func (h Handler) lookup(c *gin.Context) {
	id, err := apiutil.ID(c.Param("id"))
	if err != nil {
		apiutil.Fail(c, err)
		return
	}
	out, err := (QueryService{DB: h.DB}).Get(c.Request.Context(), id)
	if err != nil {
		apiutil.Fail(c, err)
		return
	}
	c.JSON(200, out)
}

// save 只读取 HTTP 参数，事务与不可变编码校验交给服务。
func (h Handler) save(c *gin.Context) {
	var input Input
	if err := apiutil.Decode(c, &input); err != nil {
		apiutil.Fail(c, err)
		return
	}
	id := uint64(0)
	if value := c.Param("id"); value != "" {
		var err error
		id, err = apiutil.ID(value)
		if err != nil {
			apiutil.Fail(c, err)
			return
		}
	}
	id, err := (Service{DB: h.DB}).Save(c.Request.Context(), id, input)
	if err != nil {
		apiutil.Fail(c, err)
		return
	}
	c.JSON(200, gin.H{"id": id})
}

// configure 适配状态子资源和默认设置，业务校验由服务完成。
func (h Handler) configure(c *gin.Context, setDefault bool) {
	id, err := apiutil.ID(c.Param("id"))
	if err != nil {
		apiutil.Fail(c, err)
		return
	}
	var input struct {
		Status string `json:"status"` // 当前业务状态，允许值由服务校验
	}
	if !setDefault {
		if err = apiutil.Decode(c, &input); err != nil {
			apiutil.Fail(c, err)
			return
		}
	}
	if err = (Service{DB: h.DB}).Configure(c.Request.Context(), id, input.Status, setDefault); err != nil {
		apiutil.Fail(c, err)
		return
	}
	c.JSON(200, gin.H{"message": "保存成功"})
}

// status 替换启停状态。
func (h Handler) status(c *gin.Context) { h.configure(c, false) }

// defaultWarehouse 设置唯一默认仓库。
func (h Handler) defaultWarehouse(c *gin.Context) { h.configure(c, true) }
