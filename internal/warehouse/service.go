package warehouse

import (
	"context"
	"database/sql"
	"github.com/yulindev/liteoms-api/internal/apiutil"
)

// Input 是仓库可编辑表示，编码在创建后不可修改。
type Input struct {
	Code string `json:"code"` // 创建后不可修改的业务编码
	Name string `json:"name"` // 供用户识别的名称
}

// Service 管理配置事务，默认设置单例行串行化仓库配置变更。
type Service struct{ DB *sql.DB }

// Save 创建或更新仓库；id=0 表示创建，第一座仓库自动成为默认。
func (s Service) Save(ctx context.Context, id uint64, input Input) (uint64, error) {
	if id > 9007199254740991 || !apiutil.Code(input.Code, 64) || !apiutil.Text(input.Name, 200, true) {
		return 0, apiutil.Invalid
	}
	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return 0, err
	}
	defer tx.Rollback()
	current, err := lockSettings(ctx, tx)
	if err != nil {
		return 0, err
	}
	if id == 0 {
		entry, e := tx.ExecContext(ctx, "INSERT INTO warehouses(code,name) VALUES(?,?)", input.Code, input.Name)
		if e != nil {
			return 0, e
		}
		generated, e := entry.LastInsertId()
		if e != nil {
			return 0, e
		}
		id = uint64(generated)
		if !current.Valid {
			_, err = tx.ExecContext(ctx, "UPDATE warehouse_settings SET default_warehouse_id=? WHERE id=1", id)
		}
	} else {
		var code string
		if err = tx.QueryRowContext(ctx, "SELECT code FROM warehouses WHERE id=? FOR UPDATE", id).Scan(&code); err != nil {
			return 0, err
		}
		if code != input.Code {
			return 0, apiutil.Invalid
		}
		_, err = tx.ExecContext(ctx, "UPDATE warehouses SET name=? WHERE id=?", input.Name, id)
	}
	if err != nil {
		return 0, err
	}
	if err = tx.Commit(); err != nil {
		return 0, err
	}
	return id, nil
}

// Configure 切换默认或替换状态；默认仓库不可停用，停用仓库不可设为默认。
func (s Service) Configure(ctx context.Context, id uint64, state string, setDefault bool) error {
	if id == 0 || id > 9007199254740991 || (!setDefault && state != "active" && state != "inactive") {
		return apiutil.Invalid
	}
	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	current, err := lockSettings(ctx, tx)
	if err != nil {
		return err
	}
	var existing string
	if err = tx.QueryRowContext(ctx, "SELECT status FROM warehouses WHERE id=? FOR UPDATE", id).Scan(&existing); err != nil {
		return err
	}
	if setDefault {
		if existing != "active" {
			return apiutil.Conflict("warehouse_inactive", "默认仓库必须启用")
		}
		_, err = tx.ExecContext(ctx, "UPDATE warehouse_settings SET default_warehouse_id=? WHERE id=1", id)
	} else {
		if state == "inactive" && current.Valid && uint64(current.Int64) == id {
			return apiutil.Conflict("default_warehouse", "请先切换默认仓库")
		}
		_, err = tx.ExecContext(ctx, "UPDATE warehouses SET status=? WHERE id=?", state, id)
	}
	if err != nil {
		return err
	}
	return tx.Commit()
}

// lockSettings 是仓库配置事务的第一把锁，不被订单和库存写操作获取。
func lockSettings(ctx context.Context, tx *sql.Tx) (sql.NullInt64, error) {
	var current sql.NullInt64
	err := tx.QueryRowContext(ctx, "SELECT default_warehouse_id FROM warehouse_settings WHERE id=1 FOR UPDATE").Scan(&current)
	return current, err
}
