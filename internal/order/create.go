package order

import (
	"context"
	"database/sql"
	"github.com/yulindev/liteoms-api/internal/apiutil"
	"github.com/yulindev/liteoms-api/internal/identity"
	"github.com/yulindev/liteoms-api/internal/inventory"
	"github.com/yulindev/liteoms-api/internal/warehouse"
)

// CreateInTx 是共同创建核心，绝不 Begin/Commit；调用方必须将来源关联与执行结果一起提交。
// plan 已由来源适配器准备，但仍完整校验；requestID 仅作为业务追溯，不控制外部去重。
func CreateInTx(ctx context.Context, tx *sql.Tx, actor identity.Actor, plan CreatePlan, requestID string) (Summary, error) {
	var out Summary
	plan, err := plan.Normalize()
	if err != nil {
		return out, err
	}
	if !actor.Valid() || !apiutil.RequestPattern.MatchString(requestID) || (plan.Source == "manual" && !actor.Can("order:create")) || (plan.Source == "channel" && actor.Type != "system") {
		return out, apiutil.Invalid
	}
	if err = warehouse.LockActive(ctx, tx, plan.WarehouseID); err != nil {
		return out, err
	}
	lines, err := loadCatalog(ctx, tx, plan)
	if err != nil {
		return out, err
	}
	total := int64(0)
	for _, line := range lines {
		if line.Price < 0 || line.Price > MaxPrice || line.Price > MaxAmount/line.Quantity || total > MaxAmount-line.Price*line.Quantity {
			return out, apiutil.Invalid
		}
		total += line.Price * line.Quantity
	}
	stocks, err := lockInventories(ctx, tx, lines)
	if err != nil {
		return out, err
	}
	for _, line := range lines {
		stock := stocks[line.InventoryID]
		if stock.OnHand-stock.Reserved < line.Quantity {
			return out, apiutil.Conflict("insufficient_stock", "所选仓库可用库存不足")
		}
	}
	no, err := number("MO")
	if err != nil {
		return out, err
	}
	entry, err := tx.ExecContext(ctx, "INSERT INTO orders(order_no,source_type,warehouse_id,created_by,customer_reference,remark,total_amount) VALUES(?,?,?,?,?,?,?)", no, plan.Source, plan.WarehouseID, actor.UserID, plan.CustomerReference, plan.Remark, total)
	if err != nil {
		return out, err
	}
	orderID, err := entry.LastInsertId()
	if err != nil {
		return out, err
	}
	r := plan.Recipient
	if _, err = tx.ExecContext(ctx, "INSERT INTO order_recipients(order_id,name,phone,province,city,district,address_line,postal_code) VALUES(?,?,?,?,?,?,?,?)", orderID, r.Name, r.Phone, r.Province, r.City, r.District, r.AddressLine, r.PostalCode); err != nil {
		return out, err
	}
	// 创建输入拒绝重复 SKU，同仓唯一库存保证每条库存只处理一次。
	for _, line := range lines {
		entry, err = tx.ExecContext(ctx, "INSERT INTO order_items(order_id,sku_id,product_name,sku_name,sku_code,price,quantity) VALUES(?,?,?,?,?,?,?)", orderID, line.SKUID, line.ProductName, line.SKUName, line.SKUCode, line.Price, line.Quantity)
		if err != nil {
			return out, err
		}
		itemID, e := entry.LastInsertId()
		if e != nil {
			return out, e
		}
		entry, err = tx.ExecContext(ctx, "INSERT INTO inventory_reservations(order_item_id,inventory_id,quantity) VALUES(?,?,?)", itemID, line.InventoryID, line.Quantity)
		if err != nil {
			return out, err
		}
		reservationID, e := entry.LastInsertId()
		if e != nil {
			return out, e
		}
		if err = inventory.ChangeReservation(ctx, tx, stocks[line.InventoryID], "reserve", line.Quantity, 0, 0); err != nil {
			return out, err
		}
		if err = reservationEvent(ctx, tx, uint64(reservationID), "reserve", line.Quantity, actor, requestID, nil, nil); err != nil {
			return out, err
		}
	}
	if err = orderEvent(ctx, tx, uint64(orderID), "created", actor, requestID, "", nil, nil); err != nil {
		return out, err
	}
	return readSummary(ctx, tx, uint64(orderID), false)
}
