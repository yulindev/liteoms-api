package dashboard

import (
	"context"
	"database/sql"
	"github.com/yulindev/liteoms-api/internal/identity"
	"github.com/yulindev/liteoms-api/internal/importjob"
	"github.com/yulindev/liteoms-api/internal/order"
	"time"
)

// readOrders 先汇总预留再按订单统计，避免明细与预留一对多导致重复计数。
func readOrders(ctx context.Context, tx *sql.Tx, actor identity.Actor, warehouse uint64, from, to time.Time) (*Orders, error) {
	out := &Orders{Scope: "own", Items: []PendingOrder{}}
	all := actor.Grants.All("order:read")
	if all {
		out.Scope = "all"
	}
	where := " WHERE (?=TRUE OR (o.source_type='manual' AND o.created_by=?)) AND (?=0 OR o.warehouse_id=?)"
	args := []any{all, actor.UserID, warehouse, warehouse}
	if err := tx.QueryRowContext(ctx, "SELECT COUNT(*) FROM orders o"+where+" AND o.created_at>=? AND o.created_at<?", append(args, from, to)...).Scan(&out.Today); err != nil {
		return nil, err
	}
	for view, target := range map[string]*int64{"first": &out.First, "continue": &out.Continue} {
		if err := tx.QueryRowContext(ctx, "SELECT COUNT(*) FROM orders o"+order.ProgressJoinSQL+where+order.WorkViewSQL(view), args...).Scan(target); err != nil {
			return nil, err
		}
	}
	rows, err := tx.QueryContext(ctx, "SELECT o.id,o.order_no,w.name,o.source_type,p.remaining,p.shipped,o.created_at FROM orders o JOIN warehouses w ON w.id=o.warehouse_id"+order.ProgressJoinSQL+where+order.WorkViewSQL("pending")+" ORDER BY o.created_at,o.id LIMIT 5", args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var item PendingOrder
		if err = rows.Scan(&item.ID, &item.Number, &item.Warehouse, &item.Source, &item.Remaining, &item.Shipped, &item.CreatedAt); err != nil {
			return nil, err
		}
		out.Items = append(out.Items, item)
	}
	return out, rows.Err()
}

// readImports 仅使用绑定解析仓库，不根据店铺当前配置推断历史归属。
func readImports(ctx context.Context, tx *sql.Tx, warehouse uint64) (*Imports, error) {
	out := &Imports{Items: []Exception{}}
	tables := " FROM import_job_items i JOIN import_jobs j ON j.id=i.job_id JOIN channel_stores s ON s.id=j.store_id"
	where := " WHERE (?=0 OR EXISTS(SELECT 1 FROM external_order_resolutions r WHERE r.id=i.resolution_id AND r.warehouse_id=?))" + importjob.AttentionSQL
	if err := tx.QueryRowContext(ctx, "SELECT COALESCE(SUM(i.status='blocked'),0),COALESCE(SUM(i.status='failed'),0)"+tables+where, warehouse, warehouse).Scan(&out.Blocked, &out.Failed); err != nil {
		return nil, err
	}
	rows, err := tx.QueryContext(ctx, "SELECT i.id,i.external_order_no,s.name,i.status,i.error_code,i.error_category,i.error_message,i.created_at"+tables+where+" ORDER BY i.created_at,i.id LIMIT 5", warehouse, warehouse)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var item Exception
		if err = rows.Scan(&item.ID, &item.Number, &item.Store, &item.Status, &item.Code, &item.Category, &item.Message, &item.CreatedAt); err != nil {
			return nil, err
		}
		out.Items = append(out.Items, item)
	}
	return out, rows.Err()
}

// readInventory 统计全部实际库存，包括停用仓库；分页不改变整体数量口径。
func readInventory(ctx context.Context, tx *sql.Tx, q Query) (*Inventory, error) {
	out := &Inventory{Page: q.Page, PageSize: q.PageSize, Items: []Warehouse{}}
	where := " WHERE (?=0 OR warehouse_id=?)"
	if err := tx.QueryRowContext(ctx, "SELECT COUNT(*),COALESCE(SUM(on_hand),0),COALESCE(SUM(reserved),0),COALESCE(SUM(on_hand-reserved),0) FROM inventory"+where, q.WarehouseID, q.WarehouseID).Scan(&out.Records, &out.OnHand, &out.Reserved, &out.Available); err != nil {
		return nil, err
	}
	if err := tx.QueryRowContext(ctx, "SELECT COUNT(*) FROM warehouses WHERE (?=0 OR id=?)", q.WarehouseID, q.WarehouseID).Scan(&out.Total); err != nil {
		return nil, err
	}
	rows, err := tx.QueryContext(ctx, "SELECT w.id,w.name,w.status,COUNT(i.id),COALESCE(SUM(i.on_hand),0),COALESCE(SUM(i.reserved),0),COALESCE(SUM(i.on_hand-i.reserved),0) FROM warehouses w LEFT JOIN inventory i ON i.warehouse_id=w.id WHERE (?=0 OR w.id=?) GROUP BY w.id,w.name,w.status ORDER BY w.id LIMIT ? OFFSET ?", q.WarehouseID, q.WarehouseID, q.PageSize, (q.Page-1)*q.PageSize)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var item Warehouse
		if err = rows.Scan(&item.ID, &item.Name, &item.Status, &item.Records, &item.OnHand, &item.Reserved, &item.Available); err != nil {
			return nil, err
		}
		out.Items = append(out.Items, item)
	}
	return out, rows.Err()
}
