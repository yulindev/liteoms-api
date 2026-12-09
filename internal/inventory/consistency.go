package inventory

import (
	"context"
	"database/sql"
	"fmt"
)

// CheckConsistency 在同一个只读快照中核对数量、终态与金额；只报告，不自动修复。
func CheckConsistency(ctx context.Context, db *sql.DB) ([]string, error) {
	tx, err := db.BeginTx(ctx, &sql.TxOptions{Isolation: sql.LevelRepeatableRead, ReadOnly: true})
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	issues := make([]string, 0)
	checks := []struct{ name, query string }{
		{"库存预留不一致", "SELECT i.id FROM inventory i WHERE i.reserved<>(SELECT COALESCE(SUM(r.quantity-r.released_quantity-r.consumed_quantity),0) FROM inventory_reservations r WHERE r.inventory_id=i.id)"},
		{"预留消耗不一致", "SELECT r.id FROM inventory_reservations r WHERE r.consumed_quantity<>(SELECT COALESCE(SUM(s.quantity),0) FROM shipment_items s WHERE s.reservation_id=r.id)"},
		{"终态存在剩余预留", "SELECT DISTINCT o.id FROM orders o JOIN order_items i ON i.order_id=o.id JOIN inventory_reservations r ON r.order_item_id=i.id WHERE o.status IN ('cancelled','shipped') AND r.quantity-r.released_quantity-r.consumed_quantity<>0"},
		{"订单金额不一致", "SELECT o.id FROM orders o WHERE o.total_amount<>(SELECT COALESCE(SUM(i.price*i.quantity),0) FROM order_items i WHERE i.order_id=o.id)"},
		{"库存数量非法", "SELECT id FROM inventory WHERE on_hand<0 OR on_hand>1000000 OR reserved<0 OR reserved>on_hand"},
		{"预留数量非法", "SELECT id FROM inventory_reservations WHERE quantity<=0 OR released_quantity<0 OR consumed_quantity<0 OR released_quantity+consumed_quantity>quantity"},
	}
	for _, check := range checks {
		rows, e := tx.QueryContext(ctx, check.query)
		if e != nil {
			return nil, e
		}
		for rows.Next() {
			var id uint64
			if err = rows.Scan(&id); err != nil {
				break
			}
			issues = append(issues, fmt.Sprintf("%s: %d", check.name, id))
		}
		if err == nil {
			err = rows.Err()
		}
		rows.Close()
		if err != nil {
			return nil, err
		}
	}
	if err = tx.Commit(); err != nil {
		return nil, err
	}
	return issues, nil
}
