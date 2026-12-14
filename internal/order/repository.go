package order

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"github.com/yulindev/liteoms-api/internal/apiutil"
	"github.com/yulindev/liteoms-api/internal/identity"
	"github.com/yulindev/liteoms-api/internal/inventory"
	"sort"
)

// authorizeFulfillment 在读取幂等响应前校验当前角色范围；普通读取不改变共同写事务的锁顺序。
// 订单来源和创建人不可变，事务内仍会在订单锁之后再次检查权限。
func authorizeFulfillment(ctx context.Context, q queryer, actor identity.Actor, id uint64, permission string) error {
	if actor.Can(permission) && (actor.Grants.All(permission) || permission == "order:ship") {
		return nil
	}
	var scope Summary
	var owner sql.NullInt64
	if err := q.QueryRowContext(ctx, "SELECT source_type,created_by FROM orders WHERE id=?", id).Scan(&scope.SourceType, &owner); err != nil {
		return err
	}
	if owner.Valid {
		value := uint64(owner.Int64)
		scope.CreatedBy = &value
	}
	return access(actor, scope, permission)
}

// queryer 允许只读 SQL 接收事务或连接池；写方法只接收 *sql.Tx。
type queryer interface {
	QueryRowContext(context.Context, string, ...any) *sql.Row
	QueryContext(context.Context, string, ...any) (*sql.Rows, error)
}

// allocation 为事务内目录/预留定位，Quantity 在创建中为订购量，在履约中为剩余量。
type allocation struct {
	ItemID, SKUID, InventoryID, ReservationID uint64
	ProductName, SKUName, SKUCode             string
	Price, Quantity                           int64
}

// number 生成不可预测的业务单号；唯一性最终由数据库唯一键保证。
func number(prefix string) (string, error) {
	raw := make([]byte, 16)
	if _, err := rand.Read(raw); err != nil {
		return "", err
	}
	return prefix + hex.EncodeToString(raw), nil
}

// loadCatalog 先商品、后 SKU 共享锁；手工用目录价格，渠道用计划中的成交价格。
func loadCatalog(ctx context.Context, tx *sql.Tx, input CreatePlan) ([]allocation, error) {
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
		if input.Source == "channel" {
			line.Price = *inputLine.Price
		}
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

// lockInventories 去重排序后锁定库存，调用方对每条库存聚合写入一次。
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

// loadReservations 校验 SKU 和仓库归属，再定位当前订单分配，数量随后持锁重读。
func loadReservations(ctx context.Context, tx *sql.Tx, orderID, warehouseID uint64) ([]allocation, error) {
	rows, err := tx.QueryContext(ctx, "SELECT r.id,r.inventory_id,r.order_item_id,i.sku_id,s.sku_id,s.warehouse_id FROM inventory_reservations r JOIN order_items i ON i.id=r.order_item_id JOIN inventory s ON s.id=r.inventory_id WHERE i.order_id=? ORDER BY r.inventory_id,r.id", orderID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	lines := make([]allocation, 0)
	for rows.Next() {
		var line allocation
		var sku, warehouse uint64
		if err = rows.Scan(&line.ReservationID, &line.InventoryID, &line.ItemID, &line.SKUID, &sku, &warehouse); err != nil {
			return nil, err
		}
		if sku != line.SKUID || warehouse != warehouseID {
			return nil, apiutil.Conflict("reservation_integrity", "库存分配归属不一致")
		}
		lines = append(lines, line)
	}
	return lines, rows.Err()
}

// reservationEvent 记录与库存变更同事务的数量事件，系统预留的人工 ID 为 SQL NULL。
func reservationEvent(ctx context.Context, tx *sql.Tx, id uint64, kind string, delta int64, actor identity.Actor, requestID string, shipment, cancellation any) error {
	_, err := tx.ExecContext(ctx, "INSERT INTO reservation_events(reservation_id,type,quantity_change,actor_type,actor_key,operator_id,request_id,shipment_id,cancellation_id) VALUES(?,?,?,?,?,?,?,?,?)", id, kind, delta, actor.Type, actor.Key, actor.UserID, requestID, shipment, cancellation)
	return err
}

// orderEvent 把单据与请求串联到订单时间线，原因只作为安全文本展示。
func orderEvent(ctx context.Context, tx *sql.Tx, id uint64, kind string, actor identity.Actor, requestID, reason string, shipment, cancellation any) error {
	_, err := tx.ExecContext(ctx, "INSERT INTO order_events(order_id,type,actor_type,actor_key,operator_id,request_id,reason,shipment_id,cancellation_id) VALUES(?,?,?,?,?,?,?,?,?)", id, kind, actor.Type, actor.Key, actor.UserID, requestID, reason, shipment, cancellation)
	return err
}
