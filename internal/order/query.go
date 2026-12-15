package order

import (
	"context"
	"database/sql"
	"github.com/yulindev/liteoms-api/internal/apiutil"
	"github.com/yulindev/liteoms-api/internal/identity"
	"time"
)

// Page 是受限分页，空列表始终返回 []。
type Page[T any] struct {
	Items    []T   `json:"items"`
	Total    int64 `json:"total"`
	Page     int   `json:"page"`
	PageSize int   `json:"page_size"`
}

// Query 只承载受支持的筛选，CreatedBy 仅订单查询范围为全部时可使用；时间为左闭右开区间。
type Query struct {
	View                                          string // View 按剩余预留及已发货数量筛选待办。
	Page, PageSize                                int
	Lifecycle, Source, OrderNo, CustomerReference string
	WarehouseID, CreatedBy, StoreID               uint64
	From, To                                      *time.Time
}

// QueryService 管理读取权限和一致性快照，不在 HTTP 中拼接业务 SQL。
type QueryService struct{ DB *sql.DB }

// ProgressJoinSQL 按预留先聚合到明细，再聚合到订单，避免一对多分配重复累计原订购量。
const ProgressJoinSQL = " LEFT JOIN (SELECT i.order_id,SUM(i.quantity) ordered,SUM(COALESCE(r.remaining,0)) remaining,SUM(COALESCE(r.released,0)) cancelled,SUM(COALESCE(r.consumed,0)) shipped,SUM(i.price*COALESCE(r.released,0)) cancelled_amount,SUM(i.price*COALESCE(r.consumed,0)) shipped_amount FROM order_items i LEFT JOIN (SELECT order_item_id,SUM(quantity-released_quantity-consumed_quantity) remaining,SUM(released_quantity) released,SUM(consumed_quantity) consumed FROM inventory_reservations GROUP BY order_item_id) r ON r.order_item_id=i.id GROUP BY i.order_id) p ON p.order_id=o.id"

// summarySQL 固定扫描列顺序，摘要不返回收货电话与地址。
const summarySQL = "SELECT o.id,o.order_no,o.source_type,o.warehouse_id,w.name,o.created_by,o.customer_reference,o.remark,o.currency,o.total_amount,o.lifecycle,o.version,o.created_at,o.closed_at,COALESCE(p.ordered,0),COALESCE(p.remaining,0),COALESCE(p.cancelled,0),COALESCE(p.shipped,0),COALESCE(p.cancelled_amount,0),COALESCE(p.shipped_amount,0) FROM orders o JOIN warehouses w ON w.id=o.warehouse_id" + ProgressJoinSQL

// scanSummary 把 UTC 和数量事实转换为展示进度；金额不使用浮点数。
func scanSummary(row interface{ Scan(...any) error }) (Summary, error) {
	var out Summary
	var created time.Time
	var closed sql.NullTime
	var owner sql.NullInt64
	err := row.Scan(&out.ID, &out.OrderNo, &out.SourceType, &out.WarehouseID, &out.WarehouseName, &owner, &out.CustomerReference, &out.Remark, &out.Currency, &out.TotalAmount, &out.Lifecycle, &out.Version, &created, &closed, &out.OrderedQuantity, &out.RemainingQuantity, &out.CancelledQuantity, &out.ShippedQuantity, &out.CancelledAmount, &out.ShippedAmount)
	if owner.Valid {
		value := uint64(owner.Int64)
		out.CreatedBy = &value
	}
	out.CreatedAt = created.UTC().Format(time.RFC3339Nano)
	if closed.Valid {
		value := closed.Time.UTC().Format(time.RFC3339Nano)
		out.ClosedAt = &value
	}
	out.RemainingAmount = out.TotalAmount - out.CancelledAmount - out.ShippedAmount
	out.FulfillmentProgress = progress(out.ShippedQuantity, out.OrderedQuantity)
	out.CancellationProgress = progress(out.CancelledQuantity, out.OrderedQuantity)
	out.Outcome = "open"
	if out.Lifecycle == "closed" {
		out.Outcome = "mixed"
		if out.CancelledQuantity == 0 {
			out.Outcome = "fulfilled"
		}
		if out.ShippedQuantity == 0 {
			out.Outcome = "cancelled"
		}
	}
	return out, err
}

// progress 以原始订购量为分母，混合完成不会误显示全部发货或全部取消。
func progress(done, total int64) string {
	if done == 0 {
		return "none"
	}
	if done == total {
		return "full"
	}
	return "partial"
}

// readSummary 写路径先单独锁订单，避免联表查询扩大排他锁范围。
func readSummary(ctx context.Context, q queryer, id uint64, lock bool) (Summary, error) {
	if lock {
		var value uint64
		if err := q.QueryRowContext(ctx, "SELECT id FROM orders WHERE id=? FOR UPDATE", id).Scan(&value); err != nil {
			return Summary{}, err
		}
	}
	return scanSummary(q.QueryRowContext(ctx, summarySQL+" WHERE o.id=?", id))
}

// validPage 防止内部调用绕过 HTTP 分页边界。
func validPage(page, size int) bool { return page >= 1 && page <= 100000 && size >= 1 && size <= 100 }

// List 把资源范围写入 SQL；普通列表总数与当前页允许短暂变化，详情使用一致性快照。
func (s QueryService) List(ctx context.Context, actor identity.Actor, q Query) (Page[Summary], error) {
	out := Page[Summary]{Items: make([]Summary, 0), Page: q.Page, PageSize: q.PageSize}
	if !actor.Can("order:read") {
		return out, &apiutil.Error{Status: 403, Code: "forbidden", Message: "没有查询权限"}
	}
	if !validPage(q.Page, q.PageSize) || !apiutil.Text(q.OrderNo, 64, false) || !apiutil.Text(q.CustomerReference, 200, false) || (q.Lifecycle != "" && q.Lifecycle != "open" && q.Lifecycle != "closed") || (q.Source != "" && q.Source != "manual" && q.Source != "channel") || (q.From != nil && q.To != nil && !q.From.Before(*q.To)) {
		return out, apiutil.Invalid
	}
	if !actor.Grants.All("order:read") && q.CreatedBy != 0 {
		return out, &apiutil.Error{Status: 403, Code: "forbidden", Message: "仅拥有全部订单查询范围时可按创建人筛选"}
	}
	where := " WHERE (?=TRUE OR (o.source_type='manual' AND o.created_by=?)) AND (?='' OR o.lifecycle=?) AND (?='' OR o.source_type=?) AND (?='' OR o.order_no=?) AND LOCATE(?,o.customer_reference)>0 AND (?=0 OR o.warehouse_id=?) AND (?=0 OR o.created_by=?) AND (? IS NULL OR o.created_at>=?) AND (? IS NULL OR o.created_at<?) AND (?=0 OR EXISTS(SELECT 1 FROM external_orders e WHERE e.order_id=o.id AND e.store_id=?))"
	if !ValidWorkView(q.View) {
		return out, apiutil.Invalid
	}
	where += WorkViewSQL(q.View)
	args := []any{actor.Grants.All("order:read"), actor.UserID, q.Lifecycle, q.Lifecycle, q.Source, q.Source, q.OrderNo, q.OrderNo, q.CustomerReference, q.WarehouseID, q.WarehouseID, q.CreatedBy, q.CreatedBy, q.From, q.From, q.To, q.To, q.StoreID, q.StoreID}
	countTables := " FROM orders o"
	if q.View != "" {
		countTables += ProgressJoinSQL
	}
	if err := s.DB.QueryRowContext(ctx, "SELECT COUNT(*)"+countTables+where, args...).Scan(&out.Total); err != nil {
		return out, err
	}
	rows, err := s.DB.QueryContext(ctx, summarySQL+where+" ORDER BY o.id DESC LIMIT ? OFFSET ?", append(args, q.PageSize, (q.Page-1)*q.PageSize)...)
	if err != nil {
		return out, err
	}
	defer rows.Close()
	for rows.Next() {
		item, e := scanSummary(rows)
		if e != nil {
			return out, e
		}
		out.Items = append(out.Items, item)
	}
	return out, rows.Err()
}

// readItems 从预留汇总已取消、已发货、剩余量，使用订单成交快照。
func readItems(ctx context.Context, q queryer, id uint64) ([]Item, error) {
	rows, err := q.QueryContext(ctx, "SELECT i.id,i.sku_id,i.product_name,i.sku_name,i.sku_code,i.price,i.quantity,COALESCE(SUM(r.quantity-r.released_quantity-r.consumed_quantity),0),COALESCE(SUM(r.released_quantity),0),COALESCE(SUM(r.consumed_quantity),0) FROM order_items i LEFT JOIN inventory_reservations r ON r.order_item_id=i.id WHERE i.order_id=? GROUP BY i.id ORDER BY i.id", id)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	items := make([]Item, 0)
	for rows.Next() {
		var item Item
		if err = rows.Scan(&item.ID, &item.SKUID, &item.ProductName, &item.SKUName, &item.SKUCode, &item.Price, &item.Quantity, &item.Reserved, &item.Released, &item.Consumed); err != nil {
			return nil, err
		}
		items = append(items, item)
	}
	return items, rows.Err()
}

// Detail 使用同一只读快照读取全部数量及最近记录，更多历史通过分页接口获取。
func (s QueryService) Detail(ctx context.Context, actor identity.Actor, id uint64) (Detail, error) {
	var out Detail
	tx, err := s.DB.BeginTx(ctx, &sql.TxOptions{Isolation: sql.LevelRepeatableRead, ReadOnly: true})
	if err != nil {
		return out, err
	}
	defer tx.Rollback()
	out.Summary, err = readSummary(ctx, tx, id, false)
	if err != nil {
		return out, err
	}
	if err = access(actor, out.Summary); err != nil {
		return out, err
	}
	r := &out.Recipient
	if err = tx.QueryRowContext(ctx, "SELECT name,phone,province,city,district,address_line,postal_code FROM order_recipients WHERE order_id=?", id).Scan(&r.Name, &r.Phone, &r.Province, &r.City, &r.District, &r.AddressLine, &r.PostalCode); err != nil {
		return out, err
	}
	out.Items, err = readItems(ctx, tx, id)
	if err != nil {
		return out, err
	}
	out.Shipments, _, err = readDocuments(ctx, tx, id, "ship", 1, 20)
	if err != nil {
		return out, err
	}
	out.Cancellations, _, err = readDocuments(ctx, tx, id, "cancel", 1, 20)
	if err != nil {
		return out, err
	}
	out.Events, _, err = readEvents(ctx, tx, id, 1, 50)
	if err != nil {
		return out, err
	}
	return out, tx.Commit()
}
