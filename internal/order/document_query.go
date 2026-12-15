package order

import (
	"context"
	"database/sql"
	"github.com/yulindev/liteoms-api/internal/apiutil"
	"github.com/yulindev/liteoms-api/internal/identity"
	"time"
)

// documentTable 只接受服务端指定的两种单据类型，外部输入不能拼成 SQL 表名。
func documentTable(kind string) (string, string, string) {
	if kind == "ship" {
		return "shipments", "shipment_items", "shipment_id"
	}
	return "order_cancellations", "order_cancellation_items", "cancellation_id"
}

// readDocument 读取已完成单据及具体数量，权限由公开查询服务按父订单验证。
func readDocument(ctx context.Context, q queryer, id uint64, kind string) (Document, error) {
	out := Document{Kind: kind, Items: make([]DocumentLine, 0)}
	var at time.Time
	header := "SELECT id,cancellation_no,order_id,operator_id,reason,reason_code,reason_label_snapshot,'','','',created_at FROM order_cancellations WHERE id=?"
	if kind == "ship" {
		header = "SELECT id,shipment_no,order_id,operator_id,'','','',carrier_name,tracking_no,remark,created_at FROM shipments WHERE id=?"
	}
	err := q.QueryRowContext(ctx, header, id).Scan(&out.ID, &out.Number, &out.OrderID, &out.OperatorID, &out.Reason, &out.ReasonCode, &out.ReasonLabelSnapshot, &out.CarrierName, &out.TrackingNo, &out.Remark, &at)
	if err != nil {
		return out, err
	}
	out.CreatedAt = at.UTC().Format(time.RFC3339Nano)
	_, table, column := documentTable(kind)
	rows, err := q.QueryContext(ctx, "SELECT d.order_item_id,d.reservation_id,d.quantity,i.sku_code,i.sku_name FROM "+table+" d JOIN order_items i ON i.id=d.order_item_id WHERE d."+column+"=? ORDER BY d.id", id)
	if err != nil {
		return out, err
	}
	defer rows.Close()
	for rows.Next() {
		var line DocumentLine
		if err = rows.Scan(&line.OrderItemID, &line.ReservationID, &line.Quantity, &line.SKUCode, &line.SKUName); err != nil {
			return out, err
		}
		out.Items = append(out.Items, line)
	}
	return out, rows.Err()
}

// readDocuments 先关闭头游标再读取明细，避免在同一事务连接保留未读结果集。
func readDocuments(ctx context.Context, q queryer, orderID uint64, kind string, page, size int) ([]Document, int64, error) {
	table, _, _ := documentTable(kind)
	var total int64
	if err := q.QueryRowContext(ctx, "SELECT COUNT(*) FROM "+table+" WHERE order_id=?", orderID).Scan(&total); err != nil {
		return nil, 0, err
	}
	rows, err := q.QueryContext(ctx, "SELECT id FROM "+table+" WHERE order_id=? ORDER BY id DESC LIMIT ? OFFSET ?", orderID, size, (page-1)*size)
	if err != nil {
		return nil, 0, err
	}
	ids := make([]uint64, 0)
	for rows.Next() {
		var id uint64
		if err = rows.Scan(&id); err != nil {
			break
		}
		ids = append(ids, id)
	}
	if err == nil {
		err = rows.Err()
	}
	rows.Close()
	if err != nil {
		return nil, 0, err
	}
	items := make([]Document, 0, len(ids))
	for _, id := range ids {
		item, e := readDocument(ctx, q, id, kind)
		if e != nil {
			return nil, 0, e
		}
		items = append(items, item)
	}
	return items, total, nil
}

// readEvents 返回带请求、单据关联的审计事件，空历史为 []。
func readEvents(ctx context.Context, q queryer, id uint64, page, size int) ([]Event, int64, error) {
	var total int64
	if err := q.QueryRowContext(ctx, "SELECT COUNT(*) FROM order_events WHERE order_id=?", id).Scan(&total); err != nil {
		return nil, 0, err
	}
	rows, err := q.QueryContext(ctx, "SELECT id,type,actor_type,actor_key,operator_id,reason,reason_code,reason_label_snapshot,request_id,shipment_id,cancellation_id,created_at FROM order_events WHERE order_id=? ORDER BY id DESC LIMIT ? OFFSET ?", id, size, (page-1)*size)
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()
	items := make([]Event, 0)
	for rows.Next() {
		var item Event
		var operator, shipment, cancellation sql.NullInt64
		var at time.Time
		if err = rows.Scan(&item.ID, &item.Type, &item.ActorType, &item.ActorKey, &operator, &item.Reason, &item.ReasonCode, &item.ReasonLabelSnapshot, &item.RequestID, &shipment, &cancellation, &at); err != nil {
			return nil, 0, err
		}
		item.OperatorID = nullID(operator)
		item.ShipmentID = nullID(shipment)
		item.CancellationID = nullID(cancellation)
		item.CreatedAt = at.UTC().Format(time.RFC3339Nano)
		items = append(items, item)
	}
	return items, total, rows.Err()
}

// nullID 保留 SQL NULL，不把系统执行者伪装成用户零号。
func nullID(value sql.NullInt64) *uint64 {
	if !value.Valid {
		return nil
	}
	id := uint64(value.Int64)
	return &id
}

// Documents 验证父订单权限后读取受限单据分页。
func (s QueryService) Documents(ctx context.Context, actor identity.Actor, id uint64, kind string, page, size int) (Page[Document], error) {
	out := Page[Document]{Page: page, PageSize: size}
	if !validPage(page, size) || (kind != "ship" && kind != "cancel") {
		return out, apiutil.Invalid
	}
	summary, err := readSummary(ctx, s.DB, id, false)
	if err != nil {
		return out, err
	}
	if err = access(actor, summary); err != nil {
		return out, err
	}
	out.Items, out.Total, err = readDocuments(ctx, s.DB, id, kind, page, size)
	return out, err
}

// Document 验证单据所属订单权限，不能通过直接单据 ID 越权。
func (s QueryService) Document(ctx context.Context, actor identity.Actor, id uint64, kind string) (Document, error) {
	var out Document
	table, _, _ := documentTable(kind)
	var orderID uint64
	if err := s.DB.QueryRowContext(ctx, "SELECT order_id FROM "+table+" WHERE id=?", id).Scan(&orderID); err != nil {
		return out, err
	}
	summary, err := readSummary(ctx, s.DB, orderID, false)
	if err != nil {
		return out, err
	}
	if err = access(actor, summary); err != nil {
		return out, err
	}
	return readDocument(ctx, s.DB, id, kind)
}

// Events 验证订单权限后返回分页时间线。
func (s QueryService) Events(ctx context.Context, actor identity.Actor, id uint64, page, size int) (Page[Event], error) {
	out := Page[Event]{Page: page, PageSize: size}
	if !validPage(page, size) {
		return out, apiutil.Invalid
	}
	summary, err := readSummary(ctx, s.DB, id, false)
	if err != nil {
		return out, err
	}
	if err = access(actor, summary); err != nil {
		return out, err
	}
	out.Items, out.Total, err = readEvents(ctx, s.DB, id, page, size)
	return out, err
}

// ReservationView 只展示当前权限范围内的占用，按订单查询能力的 own/all 范围过滤。
type ReservationView struct {
	ID          uint64 `json:"id"`
	OrderID     uint64 `json:"order_id"`
	OrderNo     string `json:"order_no"`
	OrderItemID uint64 `json:"order_item_id"`
	Quantity    int64  `json:"quantity"`
	Released    int64  `json:"released_quantity"`
	Consumed    int64  `json:"consumed_quantity"`
	Remaining   int64  `json:"remaining_quantity"`
}

// Reservations 不泄露他人订单，返回的可见占用合计可能小于库存总预留。
func (s QueryService) Reservations(ctx context.Context, actor identity.Actor, id uint64, page, size int) (Page[ReservationView], error) {
	out := Page[ReservationView]{Items: make([]ReservationView, 0), Page: page, PageSize: size}
	if !actor.Can("order:read") {
		return out, &apiutil.Error{Status: 403, Code: "forbidden", Message: "没有查询权限"}
	}
	if !validPage(page, size) || !actor.Valid() || actor.Type != "user" {
		return out, apiutil.Invalid
	}
	var exists uint64
	if err := s.DB.QueryRowContext(ctx, "SELECT id FROM inventory WHERE id=?", id).Scan(&exists); err != nil {
		return out, err
	}
	where := " FROM inventory_reservations r JOIN order_items i ON i.id=r.order_item_id JOIN orders o ON o.id=i.order_id WHERE r.inventory_id=? AND (?=TRUE OR (o.source_type='manual' AND o.created_by=?))"
	args := []any{id, actor.Grants.All("order:read"), actor.UserID}
	if err := s.DB.QueryRowContext(ctx, "SELECT COUNT(*)"+where, args...).Scan(&out.Total); err != nil {
		return out, err
	}
	rows, err := s.DB.QueryContext(ctx, "SELECT r.id,o.id,o.order_no,i.id,r.quantity,r.released_quantity,r.consumed_quantity,r.quantity-r.released_quantity-r.consumed_quantity"+where+" ORDER BY r.id DESC LIMIT ? OFFSET ?", append(args, size, (page-1)*size)...)
	if err != nil {
		return out, err
	}
	defer rows.Close()
	for rows.Next() {
		var item ReservationView
		if err = rows.Scan(&item.ID, &item.OrderID, &item.OrderNo, &item.OrderItemID, &item.Quantity, &item.Released, &item.Consumed, &item.Remaining); err != nil {
			return out, err
		}
		out.Items = append(out.Items, item)
	}
	return out, rows.Err()
}
