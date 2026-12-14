// Package warehouse 管理仓库及唯一默认仓库，不负责库存数量。
package warehouse

import (
	"database/sql"
	"github.com/gin-gonic/gin"
	"github.com/yulindev/liteoms-api/internal/apiutil"
	"github.com/yulindev/liteoms-api/internal/auth"
	"strings"
	"unicode/utf8"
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

// Register 注册仓库查询和管理员维护接口。
func (h Handler) Register(r *gin.Engine, a auth.Handler) {
	g := r.Group("/warehouses", a.Authenticate())
	g.GET("", auth.Require("warehouse:read"), h.list)
	r.GET("/lookups/warehouses", a.Authenticate(), auth.Require("warehouse:read", "order:read", "order:create", "inventory:read", "inventory:admit", "channel:store-write", "import:read"), h.list)
	g.POST("", auth.Require("warehouse:write"), h.save)
	g.PUT("/:id", auth.Require("warehouse:write"), h.save)
	g.PUT("/:id/status", auth.Require("warehouse:status"), h.status)
	g.PUT("/:id/default", auth.Require("warehouse:default"), h.defaultWarehouse)
}

// list 返回分页仓库；普通查询不持有业务锁。
func (h Handler) list(c *gin.Context) {
	page, size, err := apiutil.Page(c)
	if err != nil {
		apiutil.Fail(c, err)
		return
	}
	// 名称和编码共享字面关键词；空状态表示不过滤，不把通配符当作搜索语法。
	keyword, status := strings.TrimSpace(c.Query("keyword")), c.Query("status")
	if utf8.RuneCountInString(keyword) > 200 || (status != "" && status != "active" && status != "inactive") {
		apiutil.Fail(c, apiutil.Invalid)
		return
	}
	pattern := "%" + strings.NewReplacer("!", "!!", "%", "!%", "_", "!_").Replace(keyword) + "%"
	where := " WHERE (w.name LIKE ? ESCAPE '!' OR w.code LIKE ? ESCAPE '!') AND (?='' OR w.status=?)"
	rows, err := h.DB.QueryContext(c.Request.Context(), "SELECT w.id,w.code,w.name,w.status,COALESCE(w.id=s.default_warehouse_id,0) FROM warehouses w CROSS JOIN warehouse_settings s"+where+" ORDER BY w.id LIMIT ? OFFSET ?", pattern, pattern, status, status, size, (page-1)*size)
	if err != nil {
		apiutil.Fail(c, err)
		return
	}
	defer rows.Close()
	items := make([]Item, 0)
	for rows.Next() {
		var item Item
		if err = rows.Scan(&item.ID, &item.Code, &item.Name, &item.Status, &item.IsDefault); err != nil {
			apiutil.Fail(c, err)
			return
		}
		items = append(items, item)
	}
	if err = rows.Err(); err != nil {
		apiutil.Fail(c, err)
		return
	}
	var total int64
	if err = h.DB.QueryRowContext(c.Request.Context(), "SELECT COUNT(*) FROM warehouses w"+where, pattern, pattern, status, status).Scan(&total); err != nil {
		apiutil.Fail(c, err)
		return
	}
	c.JSON(200, gin.H{"items": items, "total": total, "page": page, "page_size": size})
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
