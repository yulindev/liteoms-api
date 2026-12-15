// Package dashboard 提供只读业务概览，写操作仍由所属业务模块负责。
package dashboard

import (
	"context"
	"database/sql"
	"github.com/yulindev/liteoms-api/internal/apiutil"
	"github.com/yulindev/liteoms-api/internal/identity"
	"time"
	_ "time/tzdata"
)

// Service 在一次快照中按可信能力和订单范围编排读取。
type Service struct{ DB *sql.DB }

// Overview 验证筛选并使用上海业务日；ctx 的截止时间由 HTTP 入口限制。
func (s Service) Overview(ctx context.Context, actor identity.Actor, query Query) (Overview, error) {
	out := Overview{Timezone: "Asia/Shanghai"}
	if !actor.Valid() || actor.Type != "user" {
		return out, &apiutil.Error{Status: 403, Code: "forbidden", Message: "没有查询权限"}
	}
	if query.Page < 1 || query.Page > 100000 || query.PageSize < 1 || query.PageSize > 100 {
		return out, apiutil.Invalid
	}
	location, err := time.LoadLocation(out.Timezone)
	if err != nil {
		return out, err
	}
	now := time.Now()
	local := now.In(location)
	from := time.Date(local.Year(), local.Month(), local.Day(), 0, 0, 0, 0, location)
	to := from.AddDate(0, 0, 1)
	out.GeneratedAt = now.UTC().Format(time.RFC3339Nano)
	out.TodayFrom = from.UTC().Format(time.RFC3339)
	out.TodayTo = to.UTC().Format(time.RFC3339)
	tx, err := s.DB.BeginTx(ctx, &sql.TxOptions{Isolation: sql.LevelRepeatableRead, ReadOnly: true})
	if err != nil {
		return out, err
	}
	defer tx.Rollback()
	if query.WarehouseID != 0 {
		var id uint64
		if err = tx.QueryRowContext(ctx, "SELECT id FROM warehouses WHERE id=?", query.WarehouseID).Scan(&id); err != nil {
			return out, err
		}
	}
	if actor.Can("order:read") {
		out.Orders, err = readOrders(ctx, tx, actor, query.WarehouseID, from.UTC(), to.UTC())
		if err != nil {
			return out, err
		}
	}
	if actor.Can("import:read") {
		out.Imports, err = readImports(ctx, tx, query.WarehouseID)
		if err != nil {
			return out, err
		}
	}
	if actor.Can("inventory:read") {
		out.Inventory, err = readInventory(ctx, tx, query)
		if err != nil {
			return out, err
		}
	}
	return out, tx.Commit()
}
