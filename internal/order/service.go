package order

import (
	"bytes"
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"github.com/go-sql-driver/mysql"
	"github.com/yulindev/liteoms-api/internal/apiutil"
	"github.com/yulindev/liteoms-api/internal/inventory"
	"github.com/yulindev/liteoms-api/internal/warehouse"
)

// Service 统一拥有订单写事务，不在 repository 或库存内部提交。
type Service struct{ DB *sql.DB }

// Execute 校验命令，原子占用幂等键，再执行创建、取消或发货。
func (s Service) Execute(ctx context.Context, cmd Command) (Summary, error) {
	var out Summary
	cmd, err := cmd.Validate()
	if err != nil {
		return out, err
	}
	hash := cmd.digest()
	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return out, err
	}
	defer tx.Rollback()
	_, err = tx.ExecContext(ctx, "INSERT INTO order_requests(request_id,request_hash,operator_id) VALUES(?,?,?)", cmd.Input.RequestID, hash[:], cmd.Actor.ID)
	if err != nil {
		var duplicate *mysql.MySQLError
		if !errors.As(err, &duplicate) || duplicate.Number != 1062 {
			return out, err
		}
		// 与库存重放一致：先释放重复键共享锁，再读取已提交的不可变响应。
		if err = tx.Rollback(); err != nil {
			return out, err
		}
		var prior, body []byte
		if err = s.DB.QueryRowContext(ctx, "SELECT request_hash,response_body FROM order_requests WHERE request_id=?", cmd.Input.RequestID).Scan(&prior, &body); err != nil {
			return out, err
		}
		if !bytes.Equal(prior, hash[:]) {
			return out, apiutil.Conflict("idempotency_conflict", "请求标识已用于其他内容")
		}
		if len(body) == 0 {
			return out, errors.New("幂等结果缺失")
		}
		err = json.Unmarshal(body, &out)
		return out, err
	}
	if cmd.Kind == "create" {
		out, err = s.create(ctx, tx, cmd)
	} else {
		out, err = s.finish(ctx, tx, cmd)
	}
	if err != nil {
		return Summary{}, err
	}
	body, err := json.Marshal(out)
	if err != nil {
		return Summary{}, err
	}
	if _, err = tx.ExecContext(ctx, "UPDATE order_requests SET order_id=?,response_body=? WHERE request_id=?", out.ID, body, cmd.Input.RequestID); err != nil {
		return Summary{}, err
	}
	if err = tx.Commit(); err != nil {
		return Summary{}, err
	}
	return out, nil
}

// create 先取得仓库和目录共享锁，再按库存 ID 排序取得排他锁，任一明细不足整体回滚。
func (s Service) create(ctx context.Context, tx *sql.Tx, cmd Command) (Summary, error) {
	var out Summary
	if err := warehouse.LockActive(ctx, tx, cmd.Input.WarehouseID); err != nil {
		return out, err
	}
	lines, err := loadCatalog(ctx, tx, cmd.Input)
	if err != nil {
		return out, err
	}
	total := int64(0)
	for _, line := range lines {
		if line.Price > MaxAmount/line.Quantity || total > MaxAmount-line.Price*line.Quantity {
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
	random := make([]byte, 16)
	if _, err = rand.Read(random); err != nil {
		return out, err
	}
	entry, err := tx.ExecContext(ctx, "INSERT INTO orders(order_no,warehouse_id,created_by,customer_reference,remark,total_amount) VALUES(?,?,?,?,?,?)", "MO"+hex.EncodeToString(random), cmd.Input.WarehouseID, cmd.Actor.ID, cmd.Input.CustomerReference, cmd.Input.Remark, total)
	if err != nil {
		return out, err
	}
	orderID, err := entry.LastInsertId()
	if err != nil {
		return out, err
	}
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
		if err = inventory.ChangeReservation(ctx, tx, stocks[line.InventoryID], "reserve", line.Quantity, cmd.Actor.ID, 0); err != nil {
			return out, err
		}
		if err = reservationEvent(ctx, tx, uint64(reservationID), "reserve", line.Quantity, cmd.Actor.ID, nil); err != nil {
			return out, err
		}
	}
	if err = orderEvent(ctx, tx, uint64(orderID), "created", cmd.Actor.ID, ""); err != nil {
		return out, err
	}
	return readSummary(ctx, tx, uint64(orderID), false)
}

// finish 串行化同订单取消和发货；仅处理本订单剩余预留，不允许借用其他订单数量。
func (s Service) finish(ctx context.Context, tx *sql.Tx, cmd Command) (Summary, error) {
	out, err := readSummary(ctx, tx, cmd.OrderID, true)
	if err != nil {
		return out, err
	}
	if cmd.Actor.Role != "admin" && out.CreatedBy != cmd.Actor.ID {
		return Summary{}, &apiutil.Error{Status: 403, Code: "forbidden", Message: "没有订单访问权限"}
	}
	target, kind, event := "cancelled", "release", "cancelled"
	if cmd.Kind == "ship" {
		target, kind, event = "shipped", "consume", "shipped"
	}
	if out.Status == target {
		if cmd.Kind == "cancel" {
			var reason string
			if err = tx.QueryRowContext(ctx, "SELECT reason FROM order_events WHERE order_id=? AND type='cancelled' ORDER BY id LIMIT 1", out.ID).Scan(&reason); err != nil {
				return out, err
			}
			if reason != cmd.Input.Reason {
				return out, apiutil.Conflict("order_state_conflict", "该订单已按其他原因取消")
			}
		}
		return out, nil
	}
	if out.Status != "pending" {
		return out, apiutil.Conflict("order_state_conflict", "订单状态不允许此操作")
	}
	lines, err := loadReservations(ctx, tx, out.ID)
	if err != nil {
		return out, err
	}
	if len(lines) == 0 {
		return out, errors.New("订单缺少预留")
	}
	stocks, err := lockInventories(ctx, tx, lines)
	if err != nil {
		return out, err
	}
	// 库存锁之后统一读取预留锁；所有订单写入口已先锁订单，防止相同预留被并发处理。
	for i := range lines {
		if err = lockReservation(ctx, tx, &lines[i]); err != nil {
			return out, err
		}
		if lines[i].Quantity <= 0 {
			return out, apiutil.Conflict("reservation_conflict", "订单预留记录不完整")
		}
	}
	shipmentID := uint64(0)
	if cmd.Kind == "ship" {
		entry, e := tx.ExecContext(ctx, "INSERT INTO shipments(order_id,operator_id) VALUES(?,?)", out.ID, cmd.Actor.ID)
		if e != nil {
			return out, e
		}
		id, e := entry.LastInsertId()
		if e != nil {
			return out, e
		}
		shipmentID = uint64(id)
	}
	for _, line := range lines {
		if err = inventory.ChangeReservation(ctx, tx, stocks[line.InventoryID], kind, line.Quantity, cmd.Actor.ID, shipmentID); err != nil {
			return out, err
		}
		if err = finishReservation(ctx, tx, line, kind, shipmentID); err != nil {
			return out, err
		}
		var source any
		if shipmentID != 0 {
			source = shipmentID
		}
		if err = reservationEvent(ctx, tx, line.ReservationID, kind, -line.Quantity, cmd.Actor.ID, source); err != nil {
			return out, err
		}
	}
	if err = setTerminal(ctx, tx, out.ID, target); err != nil {
		return out, err
	}
	if err = orderEvent(ctx, tx, out.ID, event, cmd.Actor.ID, cmd.Input.Reason); err != nil {
		return out, err
	}
	return readSummary(ctx, tx, out.ID, false)
}
