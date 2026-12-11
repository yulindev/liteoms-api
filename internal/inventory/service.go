package inventory

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"github.com/yulindev/liteoms-api/internal/dictionary"
	"github.com/yulindev/liteoms-api/internal/warehouse"
	"math"

	"github.com/go-sql-driver/mysql"
)

// command 是一次操作的身份、请求标识和库存变动内容。
type command struct {
	RequestID           string // RequestID 是一次操作的唯一标识，超时重试必须复用。
	InventoryID         uint64 // InventoryID 指向具体仓库库存，不是 SKU 或商品 ID。
	OperatorID          uint64 // OperatorID 来自可信登录身份，不能直接采用客户端传入值。
	Kind                string // Kind 为 receipt（补货）或 adjustment（盘点调整）。
	Quantity            int64  // Quantity 在补货中为增加件数，在盘点中为目标实际件数。
	Version             uint64 // Version 为盘点页面读取的版本；补货不校验旧页面版本，固定传 0。
	ReasonCode          string // 原因分类编码参与 V2 摘要。
	ReasonLabelSnapshot string // 服务端解析的显示快照，不参与摘要。
	Reason              string // Reason 为原始操作原因；盘点必填，补货可空。
}

// result 是操作结果，保存后用于相同请求的重放。
type result struct {
	InventoryID uint64 `json:"inventory_id"` // InventoryID 为被操作的仓库库存。
	OnHand      int64  `json:"on_hand"`      // OnHand 为本次完成后的实际库存，不是重试时的最新库存。
	Reserved    int64  `json:"reserved"`     // Reserved 为本次操作所见的预留库存。
	Version     uint64 `json:"version"`      // Version 为操作完成时版本，便于前端刷新前识别状态。
	Changed     bool   `json:"changed"`      // Changed 为 false 表示无变化盘点，没有新增流水或递增版本。
}

// errConflict 表示请求标识冲突。
var errConflict = errors.New("请求标识已用于其他操作")

// execute 在同一事务内处理幂等、库存更新、流水和首次结果。
// 调用方负责认证与授权；本函数检查命令合法性和库存规则，不自行授予管理员权限。
// ctx 贯穿查询和事务，调用方取消时数据库操作也可以取消。
func execute(ctx context.Context, db *sql.DB, cmd command) (result, error) {
	var out result // out 为首次操作结果，重放时从数据库恢复相同内容。
	// 第一步：无须数据库的校验先执行，非法内部调用也不能绕过。
	if err := cmd.validate(); err != nil {
		return out, err
	}
	// 所有入口统一检查库存存在，HTTP 适配器无需直接访问仓储。
	if err := stockExists(ctx, db, cmd.InventoryID); err != nil {
		return out, err
	}
	hash := requestDigestV2(cmd) // hash 使用固定 V2 协议，新字段不自动参与摘要。
	// 第二步：开启一个事务；后续写操作必须全部使用 tx，不能混入 db 写入。
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return out, err
	}
	// 所有提前返回都由此回滚；Commit 成功后的 Rollback 会返回已结束，不再改变数据。
	defer tx.Rollback()
	// 第三步：唯一键占用请求。新请求继续执行，重复键进入重放分支。
	err = claimRequest(ctx, tx, cmd, hash[:])
	if err != nil {
		var e *mysql.MySQLError
		// 仅将 MySQL 1062 识别为重复标识；锁超时、连接失败等保留为错误交给上层。
		if !errors.As(err, &e) || e.Number != 1062 {
			return out, err
		}
		// 先释放重复键检查的共享锁，避免多个重放请求同时升级排他锁造成死锁。
		if err := tx.Rollback(); err != nil {
			return out, err
		}
		// 首次请求记录提交后保持不可变，重放使用独立读取即可。
		priorHash, status, body, err := readRequest(ctx, db, cmd.RequestID)
		if err != nil {
			return out, err
		}
		if !bytes.Equal(priorHash, hash[:]) {
			// 只接受固定 V2 协议；相同请求标识对应不同内容时返回冲突。
			return out, errConflict
		}
		if !status.Valid || status.Int64 != 200 || len(body) == 0 {
			// 正常成功事务一定写入完整响应；不完整记录不能当作成功再次执行。
			return out, errors.New("请求结果未完成")
		}
		if err = json.Unmarshal(body, &out); err != nil {
			return out, err
		}
		return out, nil
	}
	// 补货先锁仓库，避免检查后被并发停用；重放不受后来启停影响。
	if cmd.Kind == "receipt" {
		var warehouseID uint64
		if err = tx.QueryRowContext(ctx, "SELECT warehouse_id FROM inventory WHERE id=?", cmd.InventoryID).Scan(&warehouseID); err != nil {
			return out, err
		}
		if err = warehouse.LockActive(ctx, tx, warehouseID); err != nil {
			return out, err
		}
	}
	if cmd.Kind == "adjustment" {
		cmd.ReasonLabelSnapshot, err = dictionary.ResolveActiveInTx(ctx, tx, "inventory_adjustment_reason", cmd.ReasonCode)
		if err != nil {
			return out, err
		}
	}
	// 第四步：只对新请求锁库存。重放必须先于版本校验，否则成功后的旧版本会被误拒绝。
	onHand, reserved, version, err := lockStock(ctx, tx, cmd.InventoryID)
	if err != nil {
		return out, err
	}
	// 第五步：纯规则函数根据最新库存计算目标值，不在规则内执行 SQL。
	op := operation{kind: cmd.Kind, quantity: cmd.Quantity, version: cmd.Version, reason: cmd.Reason}
	target, err := op.calculate(onHand, reserved, version)
	if err != nil {
		return out, err
	}
	changed := target != onHand // changed 决定是否写库存和流水。
	var movement any            // movement 初始为 nil（SQL NULL），数量变化后保存流水 ID。
	if changed {
		if version == math.MaxUint64 {
			return out, errors.New("库存版本超出范围")
		}
		err = updateStock(ctx, tx, cmd.InventoryID, target)
		if err != nil {
			return out, err
		}
		movement, err = insertMovement(ctx, tx, cmd, onHand, target)
		if err != nil {
			return out, err
		}
		version++ // 与数据库 UPDATE 中的 version+1 保持一致，用于首次响应。
	}
	out = result{InventoryID: cmd.InventoryID, OnHand: target, Reserved: reserved, Version: version, Changed: changed}
	// 第六步：无变化盘点也保存响应，使后续同请求返回一致结果，但不产生空流水。
	body, err := json.Marshal(out)
	if err != nil {
		return result{}, err
	}
	err = saveRequest(ctx, tx, cmd.RequestID, body, movement, cmd.InventoryID)
	if err != nil {
		return result{}, err
	}
	// 第七步：最后统一提交。提交报错时结果可能未知，客户端应使用原标识和内容重试。
	if err = tx.Commit(); err != nil {
		return result{}, err
	}
	return out, nil
}
