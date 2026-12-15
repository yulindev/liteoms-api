package order

import (
	"context"
	"database/sql"
	"github.com/yulindev/liteoms-api/internal/apiutil"
	"github.com/yulindev/liteoms-api/internal/dictionary"
	"github.com/yulindev/liteoms-api/internal/identity"
	"github.com/yulindev/liteoms-api/internal/inventory"
	"sort"
)

// Fulfill 取消或发货指定数量，新请求检查页面版本；已成功请求先重放原结果。
func (s Service) Fulfill(ctx context.Context, actor identity.Actor, id uint64, kind string, input FulfillmentInput) (MutationResult, error) {
	if !actor.Valid() || actor.Type != "user" || id == 0 || id > 9007199254740991 {
		return MutationResult{}, apiutil.Invalid
	}
	permission := "order:cancel"
	if kind == "ship" {
		permission = "order:ship"
	}
	if !actor.Can(permission) {
		return MutationResult{}, &apiutil.Error{Status: 403, Code: "forbidden", Message: "没有执行此订单操作的权限"}
	}
	input, err := normalizeFulfillment(input, kind)
	if err != nil {
		return MutationResult{}, err
	}
	// 资源归属不可修改，但角色可能变化；成功请求重放也必须服从当前访问范围。
	if err = authorizeFulfillment(ctx, s.DB, actor, id, permission); err != nil {
		return MutationResult{}, err
	}
	return s.transact(ctx, actor, input.RequestID, kind, id, input, func(tx *sql.Tx) (MutationResult, error) { return fulfillInTx(ctx, tx, actor, id, kind, input) })
}

// fulfillInTx 在订单锁后按库存和预留顺序校验数量，再生成单据和数量事实。
func fulfillInTx(ctx context.Context, tx *sql.Tx, actor identity.Actor, id uint64, kind string, input FulfillmentInput) (MutationResult, error) {
	var out MutationResult
	// 请求占用后先锁字典类型、选项，再锁订单和库存，统一管理与业务锁序。
	var reasonLabel string
	var err error
	if kind == "cancel" {
		reasonLabel, err = dictionary.ResolveActiveInTx(ctx, tx, "order_cancel_reason", input.ReasonCode)
		if err != nil {
			return out, err
		}
	}
	summary, err := readSummary(ctx, tx, id, true)
	if err != nil {
		return out, err
	}
	permission := "order:cancel"
	if kind == "ship" {
		permission = "order:ship"
	}
	if err = access(actor, summary, permission); err != nil {
		return out, err
	}
	if summary.Version != *input.ExpectedVersion {
		return out, apiutil.Conflict("order_version_conflict", "订单已变化，请刷新后重新确认")
	}
	if summary.Lifecycle != "open" {
		return out, apiutil.Conflict("order_closed", "订单已经处理完成")
	}
	if summary.Version >= 9007199254740991 {
		return out, apiutil.Invalid
	}
	all, err := loadReservations(ctx, tx, id, summary.WarehouseID)
	if err != nil {
		return out, err
	}
	wanted := map[uint64]int64{}
	for _, line := range input.Items {
		wanted[line.OrderItemID] = line.Quantity
	}
	selected := make([]allocation, 0)
	found := map[uint64]bool{}
	for _, line := range all {
		if _, ok := wanted[line.ItemID]; ok {
			selected = append(selected, line)
			found[line.ItemID] = true
		}
	}
	if len(found) != len(wanted) {
		return out, apiutil.Conflict("order_item_mismatch", "明细不属于当前订单或没有预留")
	}
	stocks, err := lockInventories(ctx, tx, selected)
	if err != nil {
		return out, err
	}
	for i := range selected {
		if err = tx.QueryRowContext(ctx, "SELECT quantity-released_quantity-consumed_quantity FROM inventory_reservations WHERE id=? FOR UPDATE", selected[i].ReservationID).Scan(&selected[i].Quantity); err != nil {
			return out, err
		}
	}
	// 先核对每个订单明细的剩余合计，再分配本次数量；不能消耗其他订单预留。
	available := map[uint64]int64{}
	for _, line := range selected {
		available[line.ItemID] += line.Quantity
	}
	for item, quantity := range wanted {
		if available[item] < quantity {
			return out, apiutil.Conflict("quantity_exceeded", "本次数量超过剩余预留")
		}
	}
	allocations := make([]allocation, 0)
	totals := map[uint64]int64{}
	for _, line := range selected {
		take := wanted[line.ItemID]
		if take > line.Quantity {
			take = line.Quantity
		}
		if take == 0 {
			continue
		}
		line.Quantity = take
		allocations = append(allocations, line)
		wanted[line.ItemID] -= take
		totals[line.InventoryID] += take
	}
	docID, err := createDocument(ctx, tx, actor, id, kind, input)
	if err != nil {
		return out, err
	}
	if kind == "cancel" {
		if _, err = tx.ExecContext(ctx, "UPDATE order_cancellations SET reason_code=?,reason_label_snapshot=? WHERE id=?", input.ReasonCode, reasonLabel, docID); err != nil {
			return out, err
		}
	}
	operation, event, column := "release", "cancelled", "released_quantity"
	var shipment, cancellation any
	if kind == "ship" {
		operation, event, column = "consume", "shipped", "consumed_quantity"
		shipment = docID
	} else {
		cancellation = docID
	}
	ids := make([]uint64, 0, len(totals))
	for stockID := range totals {
		ids = append(ids, stockID)
	}
	sort.Slice(ids, func(i, j int) bool { return ids[i] < ids[j] })
	for _, stockID := range ids {
		if err = inventory.ChangeReservation(ctx, tx, stocks[stockID], operation, totals[stockID], *actor.UserID, func() uint64 {
			if kind == "ship" {
				return docID
			}
			return 0
		}()); err != nil {
			return out, err
		}
	}
	for _, line := range allocations {
		if _, err = tx.ExecContext(ctx, "UPDATE inventory_reservations SET "+column+"="+column+"+? WHERE id=?", line.Quantity, line.ReservationID); err != nil {
			return out, err
		}
		if err = insertDocumentLine(ctx, tx, docID, kind, line); err != nil {
			return out, err
		}
		if err = reservationEvent(ctx, tx, line.ReservationID, operation, -line.Quantity, actor, input.RequestID, shipment, cancellation); err != nil {
			return out, err
		}
	}
	var remaining int64
	if err = tx.QueryRowContext(ctx, "SELECT COALESCE(SUM(r.quantity-r.released_quantity-r.consumed_quantity),0) FROM inventory_reservations r JOIN order_items i ON i.id=r.order_item_id WHERE i.order_id=?", id).Scan(&remaining); err != nil {
		return out, err
	}
	if _, err = tx.ExecContext(ctx, "UPDATE orders SET version=version+1,lifecycle=IF(?=0,'closed','open'),closed_at=IF(?=0,UTC_TIMESTAMP(6),NULL) WHERE id=?", remaining, remaining, id); err != nil {
		return out, err
	}
	if err = orderEvent(ctx, tx, id, event, actor, input.RequestID, input.Reason, shipment, cancellation); err != nil {
		return out, err
	}
	if kind == "cancel" {
		if _, err = tx.ExecContext(ctx, "UPDATE order_events SET reason_code=?,reason_label_snapshot=? WHERE order_id=? AND request_id=?", input.ReasonCode, reasonLabel, id, input.RequestID); err != nil {
			return out, err
		}
	}
	out.Order, err = readSummary(ctx, tx, id, false)
	if err != nil {
		return out, err
	}
	doc, err := readDocument(ctx, tx, docID, kind)
	out.Document = &doc
	return out, err
}

// createDocument 只根据服务端常量选择单据表，不将外部字段作为 SQL 标识符。
func createDocument(ctx context.Context, tx *sql.Tx, actor identity.Actor, orderID uint64, kind string, input FulfillmentInput) (uint64, error) {
	prefix := "CA"
	if kind == "ship" {
		prefix = "SH"
	}
	no, err := number(prefix)
	if err != nil {
		return 0, err
	}
	var entry sql.Result
	if kind == "ship" {
		entry, err = tx.ExecContext(ctx, "INSERT INTO shipments(shipment_no,order_id,operator_id,carrier_name,tracking_no,remark) VALUES(?,?,?,?,?,?)", no, orderID, *actor.UserID, input.CarrierName, input.TrackingNo, input.Remark)
	} else {
		entry, err = tx.ExecContext(ctx, "INSERT INTO order_cancellations(cancellation_no,order_id,operator_id,reason) VALUES(?,?,?,?)", no, orderID, *actor.UserID, input.Reason)
	}
	if err != nil {
		return 0, err
	}
	id, err := entry.LastInsertId()
	return uint64(id), err
}

// insertDocumentLine 保存具体预留分配的数量事实，事务失败时与库存一起撤销。
func insertDocumentLine(ctx context.Context, tx *sql.Tx, id uint64, kind string, line allocation) error {
	table, column := "order_cancellation_items", "cancellation_id"
	if kind == "ship" {
		table, column = "shipment_items", "shipment_id"
	}
	_, err := tx.ExecContext(ctx, "INSERT INTO "+table+"("+column+",order_item_id,reservation_id,quantity) VALUES(?,?,?,?)", id, line.ItemID, line.ReservationID, line.Quantity)
	return err
}
