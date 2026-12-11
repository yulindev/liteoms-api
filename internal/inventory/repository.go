package inventory

import (
	"context"
	"database/sql"
)

// 数据库 API 阅读说明：
//
// db（*sql.DB）是数据库连接池句柄，不是一条固定连接。
// db.QueryRowContext 等调用由连接池取得连接执行，不会自动加入 service.go 中已经开启的 tx。
// 本文件用 db 做事务外的存在性检查，以及重复请求回滚后读取首次结果。
//
// tx（*sql.Tx）是一项已经开启的数据库事务，生命周期内绑定同一条连接。
// service.go 使用 db.BeginTx 创建 tx，再将它传入本文件；事务内操作必须使用这个 tx。
// 本文件不负责 Commit（提交）或 Rollback（回滚），统一由服务层决定整体是否生效。
// tx.ExecContext 返回 nil 只代表这条语句执行成功，不代表整个事务已提交。
//
// 方法名中的 Context 表示接收 ctx，可传递请求取消或截止时间。
// 具体何时中断受驱动及数据库执行状态影响；调用方仍要处理错误，并结束事务。
// 参数中的 ? 按顺序绑定后续实参。例如 "WHERE inventory_id=?" 对应后面的 skuID。
// QueryRowContext 用于预期一行的查询；ExecContext 用于不返回结果集的写入。

// stockExists 查询库存是否存在；缺失时返回 sql.ErrNoRows。
// 这是普通读取，不代替写事务内 lockStock 的最终存在性检查和行锁。
func stockExists(ctx context.Context, db *sql.DB, skuID uint64) error {
	var id uint64 // id 是查询到的 SKU 标识。
	// db.QueryRowContext(ctx, SQL, 参数...) 返回 *sql.Row，查询错误延后由 Scan 返回。
	// Scan(&id) 将查询列写入 id；&id 是变量地址，Scan 需要通过地址修改变量。
	// Scan 的目标数量和顺序须对应 SELECT 的列。本查询只有 inventory_id 一列，因此只有 &id。
	// 没有记录时 Scan 返回 sql.ErrNoRows；有记录且转换成功返回 nil。
	// QueryRowContext 若遇到多行只扫描第一行，Scan 会关闭底层结果，本调用不需要手动 Close。
	return db.QueryRowContext(ctx, "SELECT id FROM inventory WHERE id=?", skuID).Scan(&id)
}

// lockStock 在调用方事务中锁定库存，返回实际库存、预留库存和版本。
// FOR UPDATE 的锁保持到事务提交或回滚；同库存的其他写事务需要等待。
// 补货使用锁定后的最新值，防止两个请求从同一个旧值计算并互相覆盖。
func lockStock(ctx context.Context, tx *sql.Tx, skuID uint64) (int64, int64, uint64, error) {
	var onHand, reserved int64 // onHand 和 reserved 分别是实际件数及已预留件数。
	var version uint64         // version 为当前锁定记录的版本。
	// tx.QueryRowContext 的调用形式与 db 相同，但 SQL 在已有事务和连接中执行。
	// FOR UPDATE 是 MySQL SQL 语法，不是 Go API；它使读到的库存行保持锁定直到事务结束。
	// Scan 按 SELECT 顺序读取三列：on_hand → onHand，reserved → reserved，version → version。
	// 查询、锁等待、取消、缺少记录或类型转换错误，都通过最终的 err 返回服务层。
	err := tx.QueryRowContext(ctx, "SELECT on_hand,reserved,version FROM inventory WHERE id=? FOR UPDATE", skuID).Scan(&onHand, &reserved, &version)
	return onHand, reserved, version, err
}

// updateStock 更新锁定的库存并递增版本；事务提交由调用方负责。
// 不修改 reserved；目标数量及库存约束须由服务在同一行锁下事先验证。
func updateStock(ctx context.Context, tx *sql.Tx, skuID uint64, target int64) error {
	// ExecContext 执行 UPDATE，返回 (sql.Result, error)，不会返回可逐行读取的查询结果。
	// sql.Result 可通过 RowsAffected() 查看影响行数；这里前面已锁定目标行，只使用 err。
	// _ 表示不接收 Result，不是忽略错误；err 仍然返回给服务层，失败时由服务层回滚。
	// 两个 ? 按顺序对应 target、skuID；version=version+1 直接由数据库计算。
	_, err := tx.ExecContext(ctx, "UPDATE inventory SET on_hand=?,version=version+1 WHERE id=?", target, skuID)
	return err
}

// claimRequest 使用唯一键占用请求标识，事务结束时决定是否生效。
// 占位时响应和库存外键为 NULL，避免外键共享锁升级导致并发死锁；只有业务与响应全部完成才提交，因此正常流程不会留下已提交的半成品。
// 参数化 SQL 的 ? 由驱动绑定，外部字符串不会直接拼接为 SQL。
func claimRequest(ctx context.Context, tx *sql.Tx, cmd command, hash []byte) error {
	// INSERT 只占用 request_id；saveRequest 在锁定库存并完成业务后再关联库存外键。
	// 唯一键重复、外键不满足等错误会由 err 返回；ExecContext 不替业务层决定如何响应。
	// 当前服务只将 MySQL 1062 识别为请求标识重复，其余错误沿调用链返回。
	// hash 是二进制摘要，驱动按 []byte 参数绑定，不需要手工拼接 SQL 或转成十六进制文本。
	_, err := tx.ExecContext(ctx, "INSERT INTO inventory_requests (request_id,request_hash,operator_id,operation_type) VALUES (?,?,?,?)", cmd.RequestID, hash, cmd.OperatorID, cmd.Kind)
	return err
}

// readRequest 读取已经提交且不再修改的首次请求结果。
func readRequest(ctx context.Context, db *sql.DB, id string) ([]byte, sql.NullInt64, []byte, error) {
	var hash, body []byte    // hash 用于比较请求内容，body 保存首次成功响应。
	var status sql.NullInt64 // status.Valid 区分 SQL NULL 与实际状态码。
	// sql.NullInt64 是可接收 SQL NULL 的整数类型，包含 Int64（数值）和 Valid（是否非 NULL）。
	// Valid=false 表示没有数值，不能把它当成有效状态码 0；服务会检查首次响应是否完整。
	// BINARY 摘要与 JSON 正文扫描到 []byte，分别由服务比较摘要和 json.Unmarshal 解析。
	// 这里使用 db 普通读取：重复请求自己的事务已回滚，不再持有原事务的锁。
	err := db.QueryRowContext(ctx, "SELECT request_hash,response_status,response_body FROM inventory_requests WHERE request_id=?", id).Scan(&hash, &status, &body)
	return hash, status, body, err
}

// insertMovement 在事务中写入库存变化流水。
// before 与 after 均为实际件数；after-before 为有符号变化量，盘亏时为负数。
// 这里只追加流水，不能在此独立提交，否则无法与库存更新保持原子性。
func insertMovement(ctx context.Context, tx *sql.Tx, cmd command, before, after int64) (int64, error) {
	// entry 是本次 INSERT 的 sql.Result，保存执行结果元信息，不是库存流水对象本身。
	entry, err := tx.ExecContext(ctx, "INSERT INTO inventory_movements (inventory_id,type,quantity_change,before_on_hand,after_on_hand,operator_id,reason,reason_code,reason_label_snapshot) VALUES (?,?,?,?,?,?,?,?,?)", cmd.InventoryID, cmd.Kind, after-before, before, after, cmd.OperatorID, cmd.Reason, cmd.ReasonCode, cmd.ReasonLabelSnapshot)
	if err != nil {
		return 0, err
	}
	// LastInsertId() 返回此次插入生成的 AUTO_INCREMENT 主键及可能的错误。
	// 该值用于关联 inventory_requests.movement_id，不代表插入条数或库存数量。
	// 取得主键也不等于事务已提交；事务回滚时这条流水会撤销，自增编号可能留下空档。
	return entry.LastInsertId()
}

// saveRequest 保存成功响应和可选的流水标识。
// body 为首次结果 JSON；movement 为 nil 表示无变化盘点没有对应流水。
// 服务层随后提交事务，后续重试仅读取结果，不更新这条已完成记录。
func saveRequest(ctx context.Context, tx *sql.Tx, id string, body []byte, movement any, inventoryID uint64) error {
	// 用当前 tx 保存首次结果，确保它与库存和流水在一次 Commit 中生效。
	// body 通过参数绑定写入 JSON 字段；movement 为 nil 时，驱动将该参数写成 SQL NULL。
	// 调用只返回语句错误，事务是否成功仍以服务层的 Commit 结果为准。
	_, err := tx.ExecContext(ctx, "UPDATE inventory_requests SET response_status=200,response_body=?,movement_id=?,inventory_id=? WHERE request_id=?", body, movement, inventoryID, id)
	return err
}
