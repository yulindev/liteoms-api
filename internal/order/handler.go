package order

import (
	"database/sql"
	"github.com/gin-gonic/gin"
	"github.com/yulindev/liteoms-api/internal/apiutil"
	"github.com/yulindev/liteoms-api/internal/auth"
	"time"
)

// Handler 适配订单 HTTP 请求，业务事务由 Service 管理。
type Handler struct{ DB *sql.DB }

// Register 注册订单查询、创建、取消和管理员发货接口。
func (h Handler) Register(r *gin.Engine, a auth.Handler) {
	g := r.Group("/orders", a.Authenticate())
	g.GET("", h.list)
	g.GET("/:id", h.detail)
	g.POST("", h.write("create"))
	g.POST("/:id/cancellations", h.write("cancel"))
	g.POST("/:id/shipments", auth.RequireRole("admin"), h.write("ship"))
}

// write 将可信身份、路径目标与严格正文组合为业务命令。
func (h Handler) write(kind string) gin.HandlerFunc {
	return func(c *gin.Context) {
		var input Input
		if err := apiutil.Decode(c, &input); err != nil {
			apiutil.Fail(c, err)
			return
		}
		actor, _ := auth.CurrentUser(c)
		id := uint64(0)
		if kind != "create" {
			var err error
			id, err = apiutil.ID(c.Param("id"))
			if err != nil {
				apiutil.Fail(c, err)
				return
			}
		}
		out, err := (Service{h.DB}).Execute(c.Request.Context(), Command{actor, kind, id, input})
		if err != nil {
			apiutil.Fail(c, err)
			return
		}
		c.JSON(200, out)
	}
}

// list 把资源归属加入 SQL 条件，防止操作员枚举其他人的订单。
func (h Handler) list(c *gin.Context) {
	page, size, err := apiutil.Page(c)
	if err != nil {
		apiutil.Fail(c, err)
		return
	}
	actor, _ := auth.CurrentUser(c)
	state, no := c.Query("status"), c.Query("order_no")
	if (state != "" && state != "pending" && state != "shipped" && state != "cancelled") || !apiutil.Text(no, 64, false) {
		apiutil.Fail(c, apiutil.Invalid)
		return
	}
	warehouseID := uint64(0)
	if value := c.Query("warehouse_id"); value != "" {
		warehouseID, err = apiutil.ID(value)
		if err != nil {
			apiutil.Fail(c, err)
			return
		}
	}
	where := " WHERE (?='admin' OR o.created_by=?) AND (?='' OR o.status=?) AND (?='' OR o.order_no=?) AND (?=0 OR o.warehouse_id=?)"
	args := []any{actor.Role, actor.ID, state, state, no, no, warehouseID, warehouseID}
	var total int64
	if err = h.DB.QueryRowContext(c.Request.Context(), "SELECT COUNT(*) FROM orders o"+where, args...).Scan(&total); err != nil {
		apiutil.Fail(c, err)
		return
	}
	rows, err := h.DB.QueryContext(c.Request.Context(), summarySQL+where+" ORDER BY o.id DESC LIMIT ? OFFSET ?", append(args, size, (page-1)*size)...)
	if err != nil {
		apiutil.Fail(c, err)
		return
	}
	defer rows.Close()
	items := make([]Summary, 0)
	for rows.Next() {
		item, e := scanSummary(rows)
		if e != nil {
			apiutil.Fail(c, e)
			return
		}
		items = append(items, item)
	}
	if err = rows.Err(); err != nil {
		apiutil.Fail(c, err)
		return
	}
	c.JSON(200, gin.H{"items": items, "total": total, "page": page, "page_size": size})
}

// detail 用一致性快照读取订单、明细与事件，避免发货中途出现跨表新旧状态混合。
func (h Handler) detail(c *gin.Context) {
	id, err := apiutil.ID(c.Param("id"))
	if err != nil {
		apiutil.Fail(c, err)
		return
	}
	ctx := c.Request.Context()
	tx, err := h.DB.BeginTx(ctx, &sql.TxOptions{Isolation: sql.LevelRepeatableRead, ReadOnly: true})
	if err != nil {
		apiutil.Fail(c, err)
		return
	}
	defer tx.Rollback()
	summary, err := readSummary(ctx, tx, id, false)
	if err != nil {
		apiutil.Fail(c, err)
		return
	}
	actor, _ := auth.CurrentUser(c)
	if actor.Role != "admin" && summary.CreatedBy != actor.ID {
		apiutil.Fail(c, &apiutil.Error{Status: 403, Code: "forbidden", Message: "没有订单访问权限"})
		return
	}
	out := Detail{Summary: summary, Items: make([]Item, 0), Shipments: make([]Shipment, 0), Events: make([]Event, 0)}
	rows, err := tx.QueryContext(ctx, "SELECT i.id,i.sku_id,i.product_name,i.sku_name,i.sku_code,i.price,i.quantity,COALESCE(SUM(r.quantity-r.released_quantity-r.consumed_quantity),0),COALESCE(SUM(r.released_quantity),0),COALESCE(SUM(r.consumed_quantity),0) FROM order_items i LEFT JOIN inventory_reservations r ON r.order_item_id=i.id WHERE i.order_id=? GROUP BY i.id ORDER BY i.id", id)
	if err != nil {
		apiutil.Fail(c, err)
		return
	}
	for rows.Next() {
		var item Item
		if err = rows.Scan(&item.ID, &item.SKUID, &item.ProductName, &item.SKUName, &item.SKUCode, &item.Price, &item.Quantity, &item.Reserved, &item.Released, &item.Consumed); err != nil {
			break
		}
		out.Items = append(out.Items, item)
	}
	if err == nil {
		err = rows.Err()
	}
	rows.Close()
	if err != nil {
		apiutil.Fail(c, err)
		return
	}
	rows, err = tx.QueryContext(ctx, "SELECT id,operator_id,created_at FROM shipments WHERE order_id=? ORDER BY id", id)
	if err != nil {
		apiutil.Fail(c, err)
		return
	}
	for rows.Next() {
		var item Shipment
		var at time.Time
		if err = rows.Scan(&item.ID, &item.OperatorID, &at); err != nil {
			break
		}
		item.CreatedAt = at.UTC().Format(time.RFC3339Nano)
		out.Shipments = append(out.Shipments, item)
	}
	if err == nil {
		err = rows.Err()
	}
	rows.Close()
	if err != nil {
		apiutil.Fail(c, err)
		return
	}
	rows, err = tx.QueryContext(ctx, "SELECT id,type,operator_id,reason,created_at FROM order_events WHERE order_id=? ORDER BY id", id)
	if err != nil {
		apiutil.Fail(c, err)
		return
	}
	for rows.Next() {
		var item Event
		var at time.Time
		if err = rows.Scan(&item.ID, &item.Type, &item.OperatorID, &item.Reason, &at); err != nil {
			break
		}
		item.CreatedAt = at.UTC().Format(time.RFC3339Nano)
		out.Events = append(out.Events, item)
	}
	if err == nil {
		err = rows.Err()
	}
	rows.Close()
	if err != nil {
		apiutil.Fail(c, err)
		return
	}
	if err = tx.Commit(); err != nil {
		apiutil.Fail(c, err)
		return
	}
	c.JSON(200, out)
}
