package inventory

import (
	"context"
	"database/sql"
	"fmt"
)

// quantityCheck 的 SQL 固定输出资源、期望和实际；只读取同一事务快照。
type quantityCheck struct{ code, name, query string }

// quantityChecks 基于入仓为零、初始补货有流水的统一基线核对实际库存和预留事件。
var quantityChecks = []quantityCheck{
	{"stock_balance", "库存与流水余额不一致", "SELECT i.id,COALESCE(SUM(m.quantity_change),0),i.on_hand FROM inventory i LEFT JOIN inventory_movements m ON m.inventory_id=i.id GROUP BY i.id HAVING i.on_hand<>COALESCE(SUM(m.quantity_change),0)"},
	{"movement_delta", "流水变化值错误", "SELECT id,after_on_hand-before_on_hand,quantity_change FROM inventory_movements WHERE after_on_hand-before_on_hand<>quantity_change"},
	{"movement_chain", "流水数量不连续", "SELECT id,expected,before_on_hand FROM (SELECT id,before_on_hand,COALESCE(LAG(after_on_hand) OVER(PARTITION BY inventory_id ORDER BY id),0) expected FROM inventory_movements) m WHERE expected<>before_on_hand"},
	{"movement_latest", "库存与最新流水不一致", "SELECT i.id,COALESCE(m.after_on_hand,0),i.on_hand FROM inventory i LEFT JOIN (SELECT inventory_id,after_on_hand,ROW_NUMBER() OVER(PARTITION BY inventory_id ORDER BY id DESC) n FROM inventory_movements) m ON m.inventory_id=i.id AND m.n=1 WHERE i.on_hand<>COALESCE(m.after_on_hand,0)"},
	{"shipment_movement", "出库明细与流水不一致", "SELECT d.shipment_id,d.quantity,COALESCE(m.quantity,0) FROM (SELECT s.shipment_id,r.inventory_id,SUM(s.quantity) quantity FROM shipment_items s JOIN inventory_reservations r ON r.id=s.reservation_id GROUP BY s.shipment_id,r.inventory_id) d LEFT JOIN (SELECT shipment_id,inventory_id,-SUM(quantity_change) quantity FROM inventory_movements WHERE type='shipment' GROUP BY shipment_id,inventory_id) m ON m.shipment_id=d.shipment_id AND m.inventory_id=d.inventory_id WHERE d.quantity<>COALESCE(m.quantity,0)"},
	{"orphan_shipment_movement", "出库流水缺少对应明细", "SELECT m.id,0,m.quantity_change FROM inventory_movements m WHERE m.type='shipment' AND NOT EXISTS(SELECT 1 FROM shipment_items s JOIN inventory_reservations r ON r.id=s.reservation_id WHERE s.shipment_id=m.shipment_id AND r.inventory_id=m.inventory_id)"},
	{"movement_kind", "流水类型或方向错误", "SELECT id,0,quantity_change FROM inventory_movements WHERE type NOT IN ('receipt','adjustment','shipment') OR (type='receipt' AND quantity_change<=0) OR (type='shipment' AND quantity_change>=0) OR (type='adjustment' AND quantity_change=0) OR (type<>'shipment' AND shipment_id IS NOT NULL)"},
	{"reserve_event", "预留事件与原数量不一致", "SELECT r.id,r.quantity,COALESCE(SUM(e.quantity_change),0) FROM inventory_reservations r LEFT JOIN reservation_events e ON e.reservation_id=r.id AND e.type='reserve' GROUP BY r.id HAVING r.quantity<>COALESCE(SUM(e.quantity_change),0)"},
	{"release_event", "释放事件与释放量不一致", "SELECT r.id,r.released_quantity,-COALESCE(SUM(e.quantity_change),0) FROM inventory_reservations r LEFT JOIN reservation_events e ON e.reservation_id=r.id AND e.type='release' GROUP BY r.id HAVING r.released_quantity<>-COALESCE(SUM(e.quantity_change),0)"},
	{"consume_event", "消耗事件与出库量不一致", "SELECT r.id,r.consumed_quantity,-COALESCE(SUM(e.quantity_change),0) FROM inventory_reservations r LEFT JOIN reservation_events e ON e.reservation_id=r.id AND e.type='consume' GROUP BY r.id HAVING r.consumed_quantity<>-COALESCE(SUM(e.quantity_change),0)"},
}

// checkQuantities 完整读取并释放每个游标，错误时停止报告，不把未完成检查当作通过。
func checkQuantities(ctx context.Context, tx *sql.Tx) ([]string, error) {
	issues := make([]string, 0)
	for _, check := range quantityChecks {
		rows, err := tx.QueryContext(ctx, check.query)
		if err != nil {
			return nil, err
		}
		for rows.Next() {
			var resource, expected, actual string
			if err = rows.Scan(&resource, &expected, &actual); err != nil {
				break
			}
			issues = append(issues, fmt.Sprintf("%s %s: id=%s 期望=%s 实际=%s", check.code, check.name, resource, expected, actual))
		}
		if err == nil {
			err = rows.Err()
		}
		rows.Close()
		if err != nil {
			return nil, err
		}
	}
	return issues, nil
}
