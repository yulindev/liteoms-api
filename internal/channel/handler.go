package channel

import (
	"database/sql"
	"github.com/gin-gonic/gin"
	"github.com/yulindev/liteoms-api/internal/apiutil"
	"github.com/yulindev/liteoms-api/internal/auth"
)

// Handler 所有入口均只允许管理员，防止原始订单和系统配置泄露。
type Handler struct{ DB *sql.DB }

// Register 注册店铺、映射和外部事实查询；重试、解析操作由任务应用用例注册。
func (h Handler) Register(r *gin.Engine, a auth.Handler) {
	g := r.Group("/channel-stores", a.Authenticate())
	g.GET("", auth.Require("channel:read"), h.stores)
	r.GET("/lookups/channel-stores", a.Authenticate(), auth.Require("channel:read", "import:read", "import:submit"), h.stores)
	g.POST("", auth.Require("channel:store-write"), h.saveStore)
	g.PUT("/:id", auth.Require("channel:store-write"), h.saveStore)
	g.GET("/:id/sku-mappings", auth.Require("channel:read"), h.mappings)
	g.POST("/:id/sku-mappings", auth.Require("channel:mapping-write"), h.saveMapping)
	g.PUT("/:id/sku-mappings/:mappingId", auth.Require("channel:mapping-write"), h.saveMapping)
	external := r.Group("/external-orders", a.Authenticate())
	external.GET("/:id", auth.Require("channel:read"), h.external)
	external.GET("/:id/resolutions", auth.Require("channel:read"), h.resolutions)
	external.GET("/:id/resolution-preview", auth.Require("channel:read"), h.preview)
}

// reply 统一安全错误输出。
func reply(c *gin.Context, out any, err error) {
	if err != nil {
		apiutil.Fail(c, err)
		return
	}
	c.JSON(200, out)
}

// stores 读取店铺分页。
func (h Handler) stores(c *gin.Context) {
	page, size, err := apiutil.Page(c)
	if err != nil {
		apiutil.Fail(c, err)
		return
	}
	out, err := (QueryService{h.DB}).ListStores(c.Request.Context(), page, size, c.Query("keyword"))
	reply(c, out, err)
}

// saveStore 适配完整配置，事务和不可变编码由服务处理。
func (h Handler) saveStore(c *gin.Context) {
	var input StoreInput
	if err := apiutil.Decode(c, &input); err != nil {
		apiutil.Fail(c, err)
		return
	}
	id := uint64(0)
	if c.Param("id") != "" {
		var err error
		id, err = apiutil.ID(c.Param("id"))
		if err != nil {
			apiutil.Fail(c, err)
			return
		}
	}
	id, err := (Service{h.DB}).SaveStore(c.Request.Context(), id, input)
	reply(c, gin.H{"id": id}, err)
}

// mappings 查询指定店铺的映射。
func (h Handler) mappings(c *gin.Context) {
	id, err := apiutil.ID(c.Param("id"))
	if err != nil {
		apiutil.Fail(c, err)
		return
	}
	page, size, err := apiutil.Page(c)
	if err != nil {
		apiutil.Fail(c, err)
		return
	}
	out, err := (QueryService{h.DB}).ListMappings(c.Request.Context(), id, page, size, c.Query("keyword"))
	reply(c, out, err)
}

// saveMapping 使用独立 DTO，禁止修改映射所属店铺与外部编码。
func (h Handler) saveMapping(c *gin.Context) {
	storeID, err := apiutil.ID(c.Param("id"))
	if err != nil {
		apiutil.Fail(c, err)
		return
	}
	var input MappingInput
	if err = apiutil.Decode(c, &input); err != nil {
		apiutil.Fail(c, err)
		return
	}
	id := uint64(0)
	if c.Param("mappingId") != "" {
		id, err = apiutil.ID(c.Param("mappingId"))
		if err != nil {
			apiutil.Fail(c, err)
			return
		}
	}
	id, err = (Service{h.DB}).SaveMapping(c.Request.Context(), storeID, id, input)
	reply(c, gin.H{"id": id}, err)
}

// external 仅向管理员返回原始快照。
func (h Handler) external(c *gin.Context) {
	id, err := apiutil.ID(c.Param("id"))
	if err != nil {
		apiutil.Fail(c, err)
		return
	}
	out, err := (QueryService{h.DB}).External(c.Request.Context(), id)
	reply(c, out, err)
}

// resolutions 提供不可变版本历史。
func (h Handler) resolutions(c *gin.Context) {
	id, err := apiutil.ID(c.Param("id"))
	if err != nil {
		apiutil.Fail(c, err)
		return
	}
	page, size, err := apiutil.Page(c)
	if err != nil {
		apiutil.Fail(c, err)
		return
	}
	out, err := (QueryService{h.DB}).Resolutions(c.Request.Context(), id, page, size)
	reply(c, out, err)
}

// preview 在管理员确认前返回候选解析及校验摘要。
func (h Handler) preview(c *gin.Context) {
	id, err := apiutil.ID(c.Param("id"))
	if err != nil {
		apiutil.Fail(c, err)
		return
	}
	out, err := (QueryService{h.DB}).Preview(c.Request.Context(), id)
	reply(c, out, err)
}
