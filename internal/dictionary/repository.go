package dictionary

import (
	"context"
	"database/sql"
	"github.com/yulindev/liteoms-api/internal/apiutil"
	"time"
)

// reader 可由连接池或同一事务实现，辅助查询不得擅自切回连接池。
type reader interface {
	QueryRowContext(context.Context, string, ...any) *sql.Row
	QueryContext(context.Context, string, ...any) (*sql.Rows, error)
}

// rowScanner 兼容单行和结果游标。
type rowScanner interface{ Scan(...any) error }

// columns 为类型和选项统一扫描顺序，固定 SQL 不接收外部列名。
func columns(parent uint64) string {
	if parent == 0 {
		return "id,0,code,name,'',description,source,status,sort_order,version,created_at,updated_at"
	}
	return "id,type_id,code,'',label,description,'',status,sort_order,version,created_at,updated_at"
}

// scanRecord 转换 UTC 时间并补充服务端能力。
func scanRecord(row rowScanner) (Record, error) {
	var out Record
	var created, updated time.Time
	err := row.Scan(&out.ID, &out.TypeID, &out.Code, &out.Name, &out.Label, &out.Description, &out.Source, &out.Status, &out.SortOrder, &out.Version, &created, &updated)
	out.CreatedAt = created.UTC().Format(time.RFC3339Nano)
	out.UpdatedAt = updated.UTC().Format(time.RFC3339Nano)
	out.Capabilities = Capabilities{true, true}
	return out, err
}

// readRecord 强制父子归属，锁定读取只供持有事务的服务使用。
func readRecord(ctx context.Context, q reader, parent, id uint64, lock bool) (Record, error) {
	table := "dictionary_types"
	where := "id=?"
	args := []any{id}
	if parent != 0 {
		table = "dictionary_items"
		where += " AND type_id=?"
		args = append(args, parent)
	}
	sqlText := "SELECT " + columns(parent) + " FROM " + table + " WHERE " + where
	if lock {
		sqlText += " FOR UPDATE"
	}
	out, err := scanRecord(q.QueryRowContext(ctx, sqlText, args...))
	if err == sql.ErrNoRows {
		code := "dictionary_type_not_found"
		if parent != 0 {
			code = "dictionary_item_not_found"
		}
		err = &apiutil.Error{Status: 404, Code: code, Message: "字典记录不存在"}
	}
	return out, err
}

// List 使用只读快照读取总数和当前页，停用类型仍可维护。
func (s Service) List(ctx context.Context, parent uint64, v Query) (Page, error) {
	out := Page{Items: []Record{}}
	if v.Page < 1 || v.Page > 100000 || v.PageSize < 1 || v.PageSize > 100 || !apiutil.Text(v.Keyword, 100, false) || (v.Status != "" && v.Status != "active" && v.Status != "inactive") || (v.Source != "" && v.Source != "builtin" && v.Source != "custom") || (parent != 0 && v.Source != "") {
		return out, apiutil.Invalid
	}
	tx, err := s.DB.BeginTx(ctx, &sql.TxOptions{ReadOnly: true, Isolation: sql.LevelRepeatableRead})
	if err != nil {
		return out, err
	}
	defer tx.Rollback()
	if parent != 0 {
		if _, err = readRecord(ctx, tx, 0, parent, false); err != nil {
			return out, err
		}
	}
	table, name := "dictionary_types", "name"
	where := "1=1"
	args := []any{}
	if parent != 0 {
		table, name = "dictionary_items", "label"
		where = "type_id=?"
		args = append(args, parent)
	}
	if v.Keyword != "" {
		where += " AND (INSTR(" + name + ",?)>0 OR INSTR(code,?)>0)"
		args = append(args, v.Keyword, v.Keyword)
	}
	if v.Status != "" {
		where += " AND status=?"
		args = append(args, v.Status)
	}
	if v.Source != "" {
		where += " AND source=?"
		args = append(args, v.Source)
	}
	if err = tx.QueryRowContext(ctx, "SELECT COUNT(*) FROM "+table+" WHERE "+where, args...).Scan(&out.Total); err != nil {
		return out, err
	}
	args = append(args, v.PageSize, (v.Page-1)*v.PageSize)
	rows, err := tx.QueryContext(ctx, "SELECT "+columns(parent)+" FROM "+table+" WHERE "+where+" ORDER BY sort_order,id LIMIT ? OFFSET ?", args...)
	if err != nil {
		return out, err
	}
	defer rows.Close()
	for rows.Next() {
		item, e := scanRecord(rows)
		if e != nil {
			return out, e
		}
		out.Items = append(out.Items, item)
	}
	if err = rows.Err(); err != nil {
		return out, err
	}
	rows.Close()
	return out, tx.Commit()
}

// Detail 可独立定位当前分页以外的类型或选项。
func (s Service) Detail(ctx context.Context, parent, id uint64) (Record, error) {
	return readRecord(ctx, s.DB, parent, id, false)
}

// ResolveActiveInTx 按类型再选项加共享锁，锁一直持有到业务事务提交，防止校验后被停用。
func ResolveActiveInTx(ctx context.Context, tx *sql.Tx, typeCode, itemCode string) (string, error) {
	var typeID uint64
	var status, label string
	if !codePattern.MatchString(itemCode) {
		return "", apiutil.Invalid
	}
	err := tx.QueryRowContext(ctx, "SELECT id,status FROM dictionary_types WHERE code=? FOR SHARE", typeCode).Scan(&typeID, &status)
	if err == sql.ErrNoRows {
		return "", &apiutil.Error{Status: 404, Code: "dictionary_type_not_found", Message: "字典类型不存在"}
	}
	if err != nil {
		return "", err
	}
	if status != "active" {
		return "", apiutil.Conflict("dictionary_type_inactive", "字典类型已停用")
	}
	err = tx.QueryRowContext(ctx, "SELECT label,status FROM dictionary_items WHERE type_id=? AND code=? FOR SHARE", typeID, itemCode).Scan(&label, &status)
	if err == sql.ErrNoRows {
		return "", apiutil.Conflict("dictionary_item_not_found", "字典选项不存在")
	}
	if err != nil {
		return "", err
	}
	if status != "active" {
		return "", apiutil.Conflict("dictionary_item_inactive", "字典选项已停用")
	}
	return label, nil
}
