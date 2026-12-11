package inventory

import (
	"context"
	"database/sql"
	"strings"
)

// literalPattern 转义 LIKE 特殊字符，实现字面关键词匹配。
// ! 为 SQL 中指定的转义符，因此它自身也要转义；用户输入 % 或 _ 不会扩展成通配查询。
func literalPattern(value string) string {
	return "%" + strings.NewReplacer("!", "!!", "%", "!%", "_", "!_").Replace(value) + "%"
}

// selectStocks 管理库存 SQL、扫描和游标释放。
// JOIN 将 SKU 的商品名称和库存合并为一条结果；库存按 SKU 管理，不按商品汇总。
// OFFSET=(页码-1)*每页数量，ORDER BY 库存 ID DESC 保证固定数据下分页顺序稳定。
func selectStocks(ctx context.Context, db *sql.DB, q stockQuery) ([]stockItem, int64, error) {
	name, code := literalPattern(q.Name), literalPattern(q.SKUCode)                                                                                                                                                                               // name 和 code 为转义参数。
	where := " FROM inventory i JOIN product_skus s ON s.id=i.sku_id JOIN products p ON p.id=s.product_id JOIN warehouses w ON w.id=i.warehouse_id WHERE (?=0 OR i.warehouse_id=?) AND p.name LIKE ? ESCAPE '!' AND s.sku_code LIKE ? ESCAPE '!'" // where 为共用过滤条件。
	var total int64                                                                                                                                                                                                                               // total 为符合条件的记录数量。
	if err := db.QueryRowContext(ctx, "SELECT COUNT(*)"+where, q.WarehouseID, q.WarehouseID, name, code).Scan(&total); err != nil {
		return nil, 0, err
	}
	rows, err := db.QueryContext(ctx, "SELECT s.price,i.id,s.id,w.id,w.name,s.name,s.sku_code,p.name,i.on_hand,i.reserved,i.version"+where+" ORDER BY i.id DESC LIMIT ? OFFSET ?", q.WarehouseID, q.WarehouseID, name, code, q.PageSize, (q.Page-1)*q.PageSize) // rows 为当前页游标。
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()
	// 非 nil 空切片可序列化为 []，保持前端列表契约，不返回 null。
	items := make([]stockItem, 0) // items 确保空列表为 []。
	for rows.Next() {
		var item stockItem // item 保存当前行。
		if err := rows.Scan(&item.Price, &item.InventoryID, &item.SKUID, &item.WarehouseID, &item.WarehouseName, &item.SKUName, &item.SKUCode, &item.ProductName, &item.OnHand, &item.Reserved, &item.Version); err != nil {
			return nil, 0, err
		}
		items = append(items, item)
	}
	// Next 返回 false 既可能是结束，也可能是读取失败；必须额外检查 Err。
	if err := rows.Err(); err != nil {
		return nil, 0, err
	}
	return items, total, nil
}

// selectMovements 按流水 ID 倒序读取指定库存的流水。
// 仅返回传入 SKU 的流水；所有查询都使用参数绑定，分页范围由服务层事先检查。
func selectMovements(ctx context.Context, db *sql.DB, id uint64, q pageQuery) ([]movementItem, int64, error) {
	var total int64 // total 为该 SKU 流水数量。
	if err := db.QueryRowContext(ctx, "SELECT COUNT(*) FROM inventory_movements WHERE inventory_id=?", id).Scan(&total); err != nil {
		return nil, 0, err
	}
	rows, err := db.QueryContext(ctx, "SELECT id,type,quantity_change,before_on_hand,after_on_hand,operator_id,reason,reason_code,reason_label_snapshot,created_at FROM inventory_movements WHERE inventory_id=? ORDER BY id DESC LIMIT ? OFFSET ?", id, q.PageSize, (q.Page-1)*q.PageSize) // rows 为流水游标。
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()
	items := make([]movementItem, 0) // items 确保空列表为 []。
	for rows.Next() {
		var item movementItem // item 保存当前流水。
		if err := rows.Scan(&item.ID, &item.Type, &item.QuantityChange, &item.BeforeOnHand, &item.AfterOnHand, &item.OperatorID, &item.Reason, &item.ReasonCode, &item.ReasonLabelSnapshot, &item.CreatedAt); err != nil {
			return nil, 0, err
		}
		item.CreatedAt = item.CreatedAt.UTC() // 对外统一 UTC，JSON 序列化为带时区的时间文本。
		items = append(items, item)
	}
	if err := rows.Err(); err != nil {
		return nil, 0, err
	}
	return items, total, nil
}
