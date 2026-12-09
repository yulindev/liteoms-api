package inventory

import (
	"context"
	"database/sql"
	"github.com/gin-gonic/gin"
	"github.com/yulindev/liteoms-api/internal/apiutil"
	"github.com/yulindev/liteoms-api/internal/warehouse"
)

// MaxStock 是每条仓库库存允许的最大件数，前后端及数据库保持一致。
const MaxStock int64 = 1000000

// LockedStock 表示调用方事务中已经锁定的库存快照，不能跨事务复用。
type LockedStock struct {
	ID               uint64
	OnHand, Reserved int64
	Version          uint64
}

// Lock 取得库存排他锁；多条调用必须按 ID 升序，事务由订单应用服务管理。
func Lock(ctx context.Context, tx *sql.Tx, id uint64) (LockedStock, error) {
	onHand, reserved, version, err := lockStock(ctx, tx, id)
	return LockedStock{id, onHand, reserved, version}, err
}

// ChangeReservation 处理预留、释放或出库，调用方负责校验预留归属并写对应预留记录。
// 本函数只执行库存职责，不提交事务；任何现有量或预留量变化都会递增版本。
func ChangeReservation(ctx context.Context, tx *sql.Tx, stock LockedStock, kind string, quantity int64, actor, shipmentID uint64) error {
	if quantity <= 0 {
		return apiutil.Invalid
	}
	onHand, reserved := stock.OnHand, stock.Reserved
	switch kind {
	case "reserve":
		if onHand-reserved < quantity {
			return apiutil.Conflict("insufficient_stock", "可用库存不足")
		}
		reserved += quantity
	case "release":
		if reserved < quantity {
			return apiutil.Conflict("reservation_conflict", "预留数量不足")
		}
		reserved -= quantity
	case "consume":
		if reserved < quantity || onHand < quantity {
			return apiutil.Conflict("reservation_conflict", "预留数量不足")
		}
		reserved -= quantity
		onHand -= quantity
	default:
		return apiutil.Invalid
	}
	if onHand < 0 || onHand > MaxStock || reserved < 0 || reserved > onHand {
		return apiutil.Invalid
	}
	if _, err := tx.ExecContext(ctx, "UPDATE inventory SET on_hand=?,reserved=?,version=version+1 WHERE id=?", onHand, reserved, stock.ID); err != nil {
		return err
	}
	if kind == "consume" {
		_, err := tx.ExecContext(ctx, "INSERT INTO inventory_movements(inventory_id,type,quantity_change,before_on_hand,after_on_hand,operator_id,reason,shipment_id) VALUES(?,'shipment',?,?,?,?,?,?)", stock.ID, -quantity, stock.OnHand, onHand, actor, "订单发货", shipmentID)
		return err
	}
	return nil
}

// admit 显式把 SKU 加入仓库，重复加入返回原库存标识，不修改数量。
func (h Handler) admit(c *gin.Context) {
	var input struct {
		WarehouseID uint64 `json:"warehouse_id"`
		SKUID       uint64 `json:"sku_id"`
	}
	if apiutil.Decode(c, &input) != nil || input.WarehouseID == 0 || input.SKUID == 0 || input.WarehouseID > 9007199254740991 || input.SKUID > 9007199254740991 {
		apiutil.Fail(c, apiutil.Invalid)
		return
	}
	ctx := c.Request.Context()
	tx, err := h.DB.BeginTx(ctx, nil)
	if err != nil {
		apiutil.Fail(c, err)
		return
	}
	defer tx.Rollback()
	err = warehouse.LockActive(ctx, tx, input.WarehouseID)
	var sku uint64
	if err == nil {
		err = tx.QueryRowContext(ctx, "SELECT id FROM product_skus WHERE id=? FOR SHARE", input.SKUID).Scan(&sku)
	}
	if err == nil {
		_, err = tx.ExecContext(ctx, "INSERT INTO inventory(warehouse_id,sku_id) VALUES(?,?) ON DUPLICATE KEY UPDATE id=LAST_INSERT_ID(id)", input.WarehouseID, input.SKUID)
	}
	var id uint64
	if err == nil {
		err = tx.QueryRowContext(ctx, "SELECT id FROM inventory WHERE warehouse_id=? AND sku_id=?", input.WarehouseID, input.SKUID).Scan(&id)
	}
	if err == nil {
		err = tx.Commit()
	}
	if err != nil {
		apiutil.Fail(c, err)
		return
	}
	c.JSON(200, gin.H{"id": id})
}
