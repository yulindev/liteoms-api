package warehouse

import (
	"context"
	"database/sql"
	"github.com/yulindev/liteoms-api/internal/apiutil"
)

// LockActive 在调用方事务中共享锁定仓库；阻止检查通过后被并发停用。
// 所有新库存、新预留、补货均先锁仓库，再获取商品或库存锁。
func LockActive(ctx context.Context, tx *sql.Tx, id uint64) error {
	var state string
	if err := tx.QueryRowContext(ctx, "SELECT status FROM warehouses WHERE id=? FOR SHARE", id).Scan(&state); err != nil {
		return err
	}
	if state != "active" {
		return apiutil.Conflict("warehouse_inactive", "仓库已停用")
	}
	return nil
}
