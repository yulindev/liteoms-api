package warehouse

import (
	"context"
	"database/sql"
	"strings"
)

// warehouseColumns 为列表与详情共用的安全字段，不返回任何凭据。
const warehouseColumns = "SELECT w.id,w.code,w.name,w.status,COALESCE(w.id=s.default_warehouse_id,0) FROM warehouses w CROSS JOIN warehouse_settings s"

// selectWarehouse 以参数化主键读取启用或停用仓库及默认标记。
func selectWarehouse(ctx context.Context, db *sql.DB, id uint64) (out Item, err error) {
	err = db.QueryRowContext(ctx, warehouseColumns+" WHERE w.id=?", id).Scan(&out.ID, &out.Code, &out.Name, &out.Status, &out.IsDefault)
	return
}

// selectWarehouses 将百分号和下划线作为字面字符，并保持稳定 ID 排序。
func selectWarehouses(ctx context.Context, db *sql.DB, q Query) ([]Item, int64, error) {
	pattern := "%" + strings.NewReplacer("!", "!!", "%", "!%", "_", "!_").Replace(q.Keyword) + "%"
	where := " WHERE (w.name LIKE ? ESCAPE '!' OR w.code LIKE ? ESCAPE '!') AND (?='' OR w.status=?)"
	args := []any{pattern, pattern, q.Status, q.Status}
	rows, err := db.QueryContext(ctx, warehouseColumns+where+" ORDER BY w.id LIMIT ? OFFSET ?", append(args, q.PageSize, (q.Page-1)*q.PageSize)...)
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()
	items := []Item{}
	for rows.Next() {
		var item Item
		if err = rows.Scan(&item.ID, &item.Code, &item.Name, &item.Status, &item.IsDefault); err != nil {
			return nil, 0, err
		}
		items = append(items, item)
	}
	if err = rows.Err(); err != nil {
		return nil, 0, err
	}
	var total int64
	err = db.QueryRowContext(ctx, "SELECT COUNT(*) FROM warehouses w"+where, args...).Scan(&total)
	return items, total, err
}
