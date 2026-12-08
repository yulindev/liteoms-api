package inventory

import (
	"context"
	"database/sql"
)

// stockExists 查询库存是否存在；缺失时返回 sql.ErrNoRows。
// 这是普通读取，不代替写事务内 lockStock 的最终存在性检查和行锁。
func stockExists(ctx context.Context, db *sql.DB, skuID uint64) error {
	var id uint64 // id 是查询到的 SKU 标识。
	return db.QueryRowContext(ctx, "SELECT sku_id FROM inventory WHERE sku_id=?", skuID).Scan(&id)
}

// lockStock 在调用方事务中锁定库存，返回实际库存、预留库存和版本。
// FOR UPDATE 的锁保持到事务提交或回滚；同 SKU 的其他写事务需要等待。
// 补货使用锁定后的最新值，防止两个请求从同一个旧值计算并互相覆盖。
func lockStock(ctx context.Context, tx *sql.Tx, skuID uint64) (int64, int64, uint64, error) {
	var onHand, reserved int64 // onHand 和 reserved 分别是实际件数及已预留件数。
	var version uint64         // version 为当前锁定记录的版本。
	err := tx.QueryRowContext(ctx, "SELECT on_hand,reserved,version FROM inventory WHERE sku_id=? FOR UPDATE", skuID).Scan(&onHand, &reserved, &version)
	return onHand, reserved, version, err
}

// updateStock 更新锁定的库存并递增版本；事务提交由调用方负责。
// 不修改 reserved；目标数量及库存约束须由服务在同一行锁下事先验证。
func updateStock(ctx context.Context, tx *sql.Tx, skuID uint64, target int64) error {
	_, err := tx.ExecContext(ctx, "UPDATE inventory SET on_hand=?,version=version+1 WHERE sku_id=?", target, skuID)
	return err
}

// claimRequest 使用唯一键占用请求标识，事务结束时决定是否生效。
// 刚插入时响应为 NULL；只有业务与响应全部完成才提交，因此正常流程不会留下已提交的半成品。
// 参数化 SQL 的 ? 由驱动绑定，外部字符串不会直接拼接为 SQL。
func claimRequest(ctx context.Context, tx *sql.Tx, cmd command, hash []byte) error {
	_, err := tx.ExecContext(ctx, "INSERT INTO inventory_requests (request_id,request_hash,operator_id,operation_type,sku_id) VALUES (?,?,?,?,?)", cmd.RequestID, hash, cmd.OperatorID, cmd.Kind, cmd.SKUID)
	return err
}

// readRequest 读取已经提交且不再修改的首次请求结果。
func readRequest(ctx context.Context, db *sql.DB, id string) ([]byte, sql.NullInt64, []byte, error) {
	var hash, body []byte    // hash 用于比较请求内容，body 保存首次成功响应。
	var status sql.NullInt64 // status.Valid 区分 SQL NULL 与实际状态码。
	err := db.QueryRowContext(ctx, "SELECT request_hash,response_status,response_body FROM inventory_requests WHERE request_id=?", id).Scan(&hash, &status, &body)
	return hash, status, body, err
}

// insertMovement 在事务中写入库存变化流水。
// before 与 after 均为实际件数；after-before 为有符号变化量，盘亏时为负数。
// 这里只追加流水，不能在此独立提交，否则无法与库存更新保持原子性。
func insertMovement(ctx context.Context, tx *sql.Tx, cmd command, before, after int64) (int64, error) {
	entry, err := tx.ExecContext(ctx, "INSERT INTO inventory_movements (sku_id,type,quantity_change,before_on_hand,after_on_hand,operator_id,reason) VALUES (?,?,?,?,?,?,?)", cmd.SKUID, cmd.Kind, after-before, before, after, cmd.OperatorID, cmd.Reason)
	if err != nil {
		return 0, err
	}
	return entry.LastInsertId()
}

// saveRequest 保存成功响应和可选的流水标识。
// body 为首次结果 JSON；movement 为 nil 表示无变化盘点没有对应流水。
// 服务层随后提交事务，后续重试仅读取结果，不更新这条已完成记录。
func saveRequest(ctx context.Context, tx *sql.Tx, id string, body []byte, movement any) error {
	_, err := tx.ExecContext(ctx, "UPDATE inventory_requests SET response_status=200,response_body=?,movement_id=? WHERE request_id=?", body, movement, id)
	return err
}
