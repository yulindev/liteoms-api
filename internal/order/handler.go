package order

import (
	"database/sql"
	"github.com/gin-gonic/gin"
	"github.com/yulindev/liteoms-api/internal/apiutil"
	"github.com/yulindev/liteoms-api/internal/auth"
	"github.com/yulindev/liteoms-api/internal/identity"
	"time"
)

// Handler 只适配参数、可信身份和响应，SQL 与事务在服务层。
type Handler struct{ DB *sql.DB }

// Register 注册订单及其单据子资源，库存参数名与既有库存路由保持一致。
func (h Handler) Register(r *gin.Engine, a auth.Handler) {
	g := r.Group("/orders", a.Authenticate())
	g.GET("", auth.Require("order:read"), h.list)
	g.POST("", auth.Require("order:create"), h.create)
	g.GET("/:id", auth.Require("order:read"), h.detail)
	g.POST("/:id/cancellations", auth.Require("order:cancel"), h.fulfill("cancel"))
	g.POST("/:id/shipments", auth.Require("order:ship"), h.fulfill("ship"))
	g.GET("/:id/cancellations", auth.Require("order:read"), h.documents("cancel"))
	g.GET("/:id/shipments", auth.Require("order:read"), h.documents("ship"))
	g.GET("/:id/events", auth.Require("order:read"), h.events)
	r.GET("/shipments/:id", a.Authenticate(), h.document("ship"))
	r.GET("/cancellations/:id", a.Authenticate(), h.document("cancel"))
	r.GET("/inventory/:inventoryId/reservations", a.Authenticate(), h.reservations)
}

// currentActor 只能从认证中间件构造人工身份。
func currentActor(c *gin.Context) identity.Actor {
	user, _ := auth.CurrentUser(c)
	return identity.User(user)
}

// respond 输出服务结果或安全错误，不将 SQL 细节返回客户端。
func respond(c *gin.Context, out any, err error) {
	if err != nil {
		apiutil.Fail(c, err)
		return
	}
	c.JSON(200, out)
}

// create 只接收手工订单 DTO，不接受价格、系统身份或渠道配置。
func (h Handler) create(c *gin.Context) {
	var input CreateInput
	if err := apiutil.Decode(c, &input); err != nil {
		apiutil.Fail(c, err)
		return
	}
	out, err := (Service{h.DB}).CreateManual(c.Request.Context(), currentActor(c), input)
	respond(c, out, err)
}

// fulfill 适配数量驱动的取消和发货，请求结构拒绝旧整单输入。
func (h Handler) fulfill(kind string) gin.HandlerFunc {
	return func(c *gin.Context) {
		id, err := apiutil.ID(c.Param("id"))
		if err != nil {
			apiutil.Fail(c, err)
			return
		}
		var input FulfillmentInput
		if err = apiutil.Decode(c, &input); err != nil {
			apiutil.Fail(c, err)
			return
		}
		out, err := (Service{h.DB}).Fulfill(c.Request.Context(), currentActor(c), id, kind, input)
		respond(c, out, err)
	}
}

// optionalID 解析可省略筛选标识，显式零值拒绝。
func optionalID(c *gin.Context, name string) (uint64, error) {
	value := c.Query(name)
	if value == "" {
		return 0, nil
	}
	return apiutil.ID(value)
}

// optionalTime 只接受带时区的 RFC3339，时间范围使用左闭右开。
func optionalTime(c *gin.Context, name string) (*time.Time, error) {
	value := c.Query(name)
	if value == "" {
		return nil, nil
	}
	at, err := time.Parse(time.RFC3339, value)
	if err != nil {
		return nil, apiutil.Invalid
	}
	at = at.UTC()
	return &at, nil
}

// list 将分页、筛选交给查询服务；无 SQL 和权限放行逻辑。
func (h Handler) list(c *gin.Context) {
	page, size, err := apiutil.Page(c)
	if err != nil {
		apiutil.Fail(c, err)
		return
	}
	q := Query{View: c.Query("work_view"), Page: page, PageSize: size, Lifecycle: c.Query("lifecycle"), Source: c.Query("source_type"), OrderNo: c.Query("order_no"), CustomerReference: c.Query("customer_reference")}
	for name, target := range map[string]*uint64{"warehouse_id": &q.WarehouseID, "created_by": &q.CreatedBy, "store_id": &q.StoreID} {
		*target, err = optionalID(c, name)
		if err != nil {
			apiutil.Fail(c, err)
			return
		}
	}
	q.From, err = optionalTime(c, "created_from")
	if err != nil {
		apiutil.Fail(c, err)
		return
	}
	q.To, err = optionalTime(c, "created_to")
	if err != nil {
		apiutil.Fail(c, err)
		return
	}
	out, err := (QueryService{h.DB}).List(c.Request.Context(), currentActor(c), q)
	respond(c, out, err)
}

// detail 查询当前快照，历史记录分页接口另行提供。
func (h Handler) detail(c *gin.Context) {
	id, err := apiutil.ID(c.Param("id"))
	if err != nil {
		apiutil.Fail(c, err)
		return
	}
	out, err := (QueryService{h.DB}).Detail(c.Request.Context(), currentActor(c), id)
	respond(c, out, err)
}

// documents 查询指定订单的单据分页。
func (h Handler) documents(kind string) gin.HandlerFunc {
	return func(c *gin.Context) {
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
		out, err := (QueryService{h.DB}).Documents(c.Request.Context(), currentActor(c), id, kind, page, size)
		respond(c, out, err)
	}
}

// document 查询单张单据，服务根据所属订单检查访问范围。
func (h Handler) document(kind string) gin.HandlerFunc {
	return func(c *gin.Context) {
		id, err := apiutil.ID(c.Param("id"))
		if err != nil {
			apiutil.Fail(c, err)
			return
		}
		out, err := (QueryService{h.DB}).Document(c.Request.Context(), currentActor(c), id, kind)
		respond(c, out, err)
	}
}

// events 返回可分页的完整时间线。
func (h Handler) events(c *gin.Context) {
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
	out, err := (QueryService{h.DB}).Events(c.Request.Context(), currentActor(c), id, page, size)
	respond(c, out, err)
}

// reservations 返回当前身份可见的库存占用明细。
func (h Handler) reservations(c *gin.Context) {
	id, err := apiutil.ID(c.Param("inventoryId"))
	if err != nil {
		apiutil.Fail(c, err)
		return
	}
	page, size, err := apiutil.Page(c)
	if err != nil {
		apiutil.Fail(c, err)
		return
	}
	out, err := (QueryService{h.DB}).Reservations(c.Request.Context(), currentActor(c), id, page, size)
	respond(c, out, err)
}
