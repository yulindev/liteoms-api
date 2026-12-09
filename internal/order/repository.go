package order

import (
	"context"
	"database/sql"
	"github.com/yulindev/liteoms-api/internal/apiutil"
	"github.com/yulindev/liteoms-api/internal/inventory"
	"sort"
	"time"
)

// queryer 允许只读方法同时接收连接池和事务，写方法只接收明确的 *sql.Tx。
type queryer interface {
	QueryRowContext(context.Context, string, ...any) *sql.Row
	QueryContext(context.Context, string, ...any) (*sql.Rows, error)
}

// summarySQL 是订单表示的公共列顺序，仓库名取当前名称，其余业务字段取订单快照。
const summarySQL = "SELECT o.id,o.order_no,o.warehouse_id,w.name,o.created_by,o.customer_reference,o.remark,o.currency,o.total_amount,o.status,o.version,o.created_at FROM orders o JOIN warehouses w ON w.id=o.warehouse_id"

// scanSummary 统一读取订单并将数据库 UTC 时间转为 RFC3339。
func scanSummary(row interface{ Scan(...any) error }) (Summary, error) {
	var out Summary
	var created time.Time
	err := row.Scan(&out.ID, &out.OrderNo, &out.WarehouseID, &out.WarehouseName, &out.CreatedBy, &out.CustomerReference, &out.Remark, &out.Currency, &out.TotalAmount, &out.Status, &out.Version, &created)
	out.CreatedAt = created.UTC().Format(time.RFC3339Nano)
	return out, err
}

// readSummary 写路径只锁订单行，避免查询连接仓库时意外扩大锁范围。
func readSummary(ctx context.Context, q queryer, id uint64, lock bool) (Summary, error) {
	if lock {
		var locked uint64
		if err := q.QueryRowContext(ctx, "SELECT id FROM orders WHERE id=? FOR UPDATE", id).Scan(&locked); err != nil {
			return Summary{}, err
		}
	}
	return scanSummary(q.QueryRowContext(ctx, summarySQL+" WHERE o.id=?", id))
}

// allocation 是事务内使用的明细快照及其库存、预留定位，不直接暴露给 HTTP。
type allocation struct {
	ItemID, SKUID, InventoryID, ReservationID uint64
	ProductName, SKUName, SKUCode             string
	Price, Quantity                           int64
}

// loadCatalog 按商品 ID、SKU ID 顺序读取共享锁；价格和可销售状态在同一事务内确定。
func loadCatalog(ctx context.Context, tx *sql.Tx, input Input) ([]allocation, error) {
	productIDs := make([]uint64, 0)
	seen := map[uint64]bool{}
	for _, line := range input.Items {
		var id uint64
		if err := tx.QueryRowContext(ctx, "SELECT product_id FROM product_skus WHERE id=?", line.SKUID).Scan(&id); err != nil {
			return nil, err
		}
		if !seen[id] {
			seen[id] = true
			productIDs = append(productIDs, id)
		}
	}
	sort.Slice(productIDs, func(i, j int) bool { return productIDs[i] < productIDs[j] })
	names := map[uint64]string{}
	for _, id := range productIDs {
		var name, state string
		if err := tx.QueryRowContext(ctx, "SELECT name,status FROM products WHERE id=? FOR SHARE", id).Scan(&name, &state); err != nil {
			return nil, err
		}
		if state != "active" {
			return nil, apiutil.Conflict("product_inactive", "商品尚未上架或已停售")
		}
		names[id] = name
	}
	lines := make([]allocation, 0, len(input.Items))
	for _, inputLine := range input.Items {
		line := allocation{SKUID: inputLine.SKUID, Quantity: inputLine.Quantity}
		var productID uint64
		var state string
		if err := tx.QueryRowContext(ctx, "SELECT product_id,name,sku_code,price,status FROM product_skus WHERE id=? FOR SHARE", line.SKUID).Scan(&productID, &line.SKUName, &line.SKUCode, &line.Price, &state); err != nil {
			return nil, err
		}
		if state != "active" {
			return nil, apiutil.Conflict("sku_inactive", "SKU 已停售")
		}
		line.ProductName = names[productID]
		if err := tx.QueryRowContext(ctx, "SELECT id FROM inventory WHERE warehouse_id=? AND sku_id=?", input.WarehouseID, line.SKUID).Scan(&line.InventoryID); err != nil {
			if err == sql.ErrNoRows {
				return nil, apiutil.Conflict("inventory_not_admitted", "SKU 尚未加入所选仓库")
			}
			return nil, err
		}
		lines = append(lines, line)
	}
	return lines, nil
}

// lockInventories 对全部库存排序去重后加锁，避免多 SKU 反向获取库存锁。
func lockInventories(ctx context.Context, tx *sql.Tx, lines []allocation) (map[uint64]inventory.LockedStock, error) {
	ids := make([]uint64, 0, len(lines))
	for _, line := range lines {
		ids = append(ids, line.InventoryID)
	}
	sort.Slice(ids, func(i, j int) bool { return ids[i] < ids[j] })
	stocks := make(map[uint64]inventory.LockedStock, len(ids))
	for _, id := range ids {
		if _, exists := stocks[id]; exists {
			continue
		}
		stock, err := inventory.Lock(ctx, tx, id)
		if err != nil {
			return nil, err
		}
		stocks[id] = stock
	}
	return stocks, nil
}

// loadReservations 仅定位当前订单的预留，数量在获取库存锁后重新读取。
func loadReservations(ctx context.Context, tx *sql.Tx, id uint64) ([]allocation, error) {
	rows, err := tx.QueryContext(ctx, "SELECT r.id,r.inventory_id,r.order_item_id FROM inventory_reservations r JOIN order_items i ON i.id=r.order_item_id WHERE i.order_id=? ORDER BY r.inventory_id,r.id", id)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	lines := make([]allocation, 0)
	for rows.Next() {
		var line allocation
		if err = rows.Scan(&line.ReservationID, &line.InventoryID, &line.ItemID); err != nil {
			return nil, err
		}
		lines = append(lines, line)
	}
	return lines, rows.Err()
}

// lockReservation 锁定预留并读取剩余数量，不能依赖事务外页面值。
func lockReservation(ctx context.Context, tx *sql.Tx, line *allocation) error {
	return tx.QueryRowContext(ctx, "SELECT quantity-released_quantity-consumed_quantity FROM inventory_reservations WHERE id=? FOR UPDATE", line.ReservationID).Scan(&line.Quantity)
}

// finishReservation 按固定操作写释放或消耗数量；SQL 列名只来自代码常量。
func finishReservation(ctx context.Context, tx *sql.Tx, line allocation, kind string, shipmentID uint64) error {
	column := "released_quantity"
	if kind == "consume" {
		column = "consumed_quantity"
	}
	if _, err := tx.ExecContext(ctx, "UPDATE inventory_reservations SET "+column+"="+column+"+? WHERE id=?", line.Quantity, line.ReservationID); err != nil {
		return err
	}
	if kind == "consume" {
		_, err := tx.ExecContext(ctx, "INSERT INTO shipment_items(shipment_id,order_item_id,reservation_id,quantity) VALUES(?,?,?,?)", shipmentID, line.ItemID, line.ReservationID, line.Quantity)
		return err
	}
	return nil
}

// setTerminal 只允许从待发货进入终态，同时写对应完成时间和版本。
func setTerminal(ctx context.Context, tx *sql.Tx, id uint64, state string) error {
	column := "cancelled_at"
	if state == "shipped" {
		column = "shipped_at"
	}
	_, err := tx.ExecContext(ctx, "UPDATE orders SET status=?,version=version+1,"+column+"=UTC_TIMESTAMP(6) WHERE id=? AND status='pending'", state, id)
	return err
}

// orderEvent 追加业务事件，不在此独立提交事务。
func orderEvent(ctx context.Context, tx *sql.Tx, id uint64, kind string, actor uint64, reason string) error {
	_, err := tx.ExecContext(ctx, "INSERT INTO order_events(order_id,type,operator_id,reason) VALUES(?,?,?,?)", id, kind, actor, reason)
	return err
}

// reservationEvent 追加预留变化；shipment 为 nil 时表示没有发货单来源。
func reservationEvent(ctx context.Context, tx *sql.Tx, id uint64, kind string, delta int64, actor uint64, shipment any) error {
	_, err := tx.ExecContext(ctx, "INSERT INTO reservation_events(reservation_id,type,quantity_change,operator_id,shipment_id) VALUES(?,?,?,?,?)", id, kind, delta, actor, shipment)
	return err
}
