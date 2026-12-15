package importjob

import (
	"database/sql"
	"encoding/json"
	"github.com/gin-gonic/gin"
	"github.com/yulindev/liteoms-api/internal/apiutil"
	"github.com/yulindev/liteoms-api/internal/auth"
	"github.com/yulindev/liteoms-api/internal/identity"
	"io"
	"net/http"
)

// Handler 所有导入操作仅管理员开放，后台执行不暴露为可被客户端调用的接口。
type Handler struct{ DB *sql.DB }

// Register 注册任务、异常列表、审计和有幂等保护的人工恢复操作。
func (h Handler) Register(r *gin.Engine, a auth.Handler) {
	jobs := r.Group("/import-jobs", a.Authenticate())
	jobs.GET("", auth.Require("import:read"), h.jobs)
	jobs.POST("", auth.Require("import:submit"), h.submit)
	jobs.GET("/sample", auth.Require("import:read"), h.sample)
	jobs.GET("/:id", auth.Require("import:read"), h.job)
	items := r.Group("/import-job-items", a.Authenticate())
	items.GET("", auth.Require("import:read"), h.items)
	items.GET("/:id", auth.Require("import:read"), h.item)
	items.GET("/:id/attempts", auth.Require("import:read"), h.attempts)
	items.GET("/:id/actions", auth.Require("import:read"), h.actions)
	items.POST("/:id/retries", auth.Require("import:retry"), h.action("retry"))
	items.POST("/:id/resolutions", auth.Require("import:reparse"), h.action("reparse"))
}

// reply 统一安全响应。
func reply(c *gin.Context, out any, err error) {
	if err != nil {
		apiutil.Fail(c, err)
		return
	}
	c.JSON(200, out)
}

// submit 支持受限的 2 MiB 文件 JSON，严格拒绝未知字段和额外正文。
func (h Handler) submit(c *gin.Context) {
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, MaxUploadBytes)
	decoder := json.NewDecoder(c.Request.Body)
	decoder.DisallowUnknownFields()
	var input SubmitInput
	if err := decoder.Decode(&input); err != nil {
		apiutil.Fail(c, apiutil.Invalid)
		return
	}
	var extra any
	if decoder.Decode(&extra) != io.EOF {
		apiutil.Fail(c, apiutil.Invalid)
		return
	}
	user, _ := auth.CurrentUser(c)
	out, err := (Service{h.DB}).Submit(c.Request.Context(), identity.User(user), input)
	reply(c, out, err)
}

// queryID 处理可省略的筛选标识。
func queryID(c *gin.Context, name string) (uint64, error) {
	value := c.Query(name)
	if value == "" {
		return 0, nil
	}
	return apiutil.ID(value)
}

// jobs 查询实时汇总。
func (h Handler) jobs(c *gin.Context) {
	page, size, err := apiutil.Page(c)
	if err != nil {
		apiutil.Fail(c, err)
		return
	}
	storeID, err := queryID(c, "store_id")
	if err != nil {
		apiutil.Fail(c, err)
		return
	}
	out, err := (QueryService{h.DB}).Jobs(c.Request.Context(), JobQuery{Page: page, PageSize: size, StoreID: storeID})
	reply(c, out, err)
}

// job 以任务 ID 范围读取项，任务概要可从任务列表刷新；不存在时明确返回 404。
func (h Handler) job(c *gin.Context) {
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
	out, err := (QueryService{h.DB}).Items(c.Request.Context(), ItemQuery{Page: page, PageSize: size, JobID: id, Status: c.Query("status")})
	reply(c, out, err)
}

// items 提供按状态、店铺和外部单号定位的异常列表。
func (h Handler) items(c *gin.Context) {
	page, size, err := apiutil.Page(c)
	if err != nil {
		apiutil.Fail(c, err)
		return
	}
	storeID, err := queryID(c, "store_id")
	if err != nil {
		apiutil.Fail(c, err)
		return
	}
	warehouseID, err := queryID(c, "warehouse_id")
	if err != nil {
		apiutil.Fail(c, err)
		return
	}
	attention := c.Query("attention")
	if attention != "" && attention != "true" && attention != "false" {
		apiutil.Fail(c, apiutil.Invalid)
		return
	}
	out, err := (QueryService{h.DB}).Items(c.Request.Context(), ItemQuery{WarehouseID: warehouseID, Attention: attention == "true", Page: page, PageSize: size, StoreID: storeID, Status: c.Query("status"), ExternalOrderNo: c.Query("external_order_no")})
	reply(c, out, err)
}

// item 返回观察正文和有限历史，更多记录通过分页接口读取。
func (h Handler) item(c *gin.Context) {
	id, err := apiutil.ID(c.Param("id"))
	if err != nil {
		apiutil.Fail(c, err)
		return
	}
	out, err := (QueryService{h.DB}).Detail(c.Request.Context(), id)
	reply(c, out, err)
}

// attempts 查询执行历史。
func (h Handler) attempts(c *gin.Context) {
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
	out, err := (QueryService{h.DB}).Attempts(c.Request.Context(), id, page, size)
	reply(c, out, err)
}

// actions 查询人工操作审计。
func (h Handler) actions(c *gin.Context) {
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
	out, err := (QueryService{h.DB}).Actions(c.Request.Context(), id, page, size)
	reply(c, out, err)
}

// action 不提供直接改任务状态的接口，所有恢复都经过状态、版本和幂等校验。
func (h Handler) action(kind string) gin.HandlerFunc {
	return func(c *gin.Context) {
		id, err := apiutil.ID(c.Param("id"))
		if err != nil {
			apiutil.Fail(c, err)
			return
		}
		var input ActionInput
		if err = apiutil.Decode(c, &input); err != nil {
			apiutil.Fail(c, err)
			return
		}
		user, _ := auth.CurrentUser(c)
		out, err := (Service{h.DB}).Action(c.Request.Context(), identity.User(user), id, kind, input)
		reply(c, out, err)
	}
}

// sample 只包含虚构收货信息和示例外部编码，用户需按实际映射调整。
func (h Handler) sample(c *gin.Context) {
	c.Header("Content-Disposition", "attachment; filename=mock-orders.json")
	c.JSON(200, gin.H{"orders": []any{gin.H{"external_order_no": "MOCK-ORDER-001", "status": "new", "currency": "CNY", "total_amount": 19800, "customer_reference": "虚构演示客户", "remark": "模拟渠道样例", "recipient": gin.H{"name": "演示收货人", "phone": "000-00000000", "province": "演示省", "city": "演示市", "district": "演示区", "address_line": "虚构地址 1 号", "postal_code": ""}, "items": []any{gin.H{"external_sku_code": "MOCK-WHITE", "quantity": 2, "price": 9900}}}}})
}
