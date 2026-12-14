package access

import (
	"context"
	"database/sql"
	"github.com/yulindev/liteoms-api/internal/apiutil"
	"regexp"
)

// CodePattern 是不可变业务编码的统一格式，不接受空格、路径和脚本片段。
var CodePattern = regexp.MustCompile(`^[a-z][a-z0-9-]{0,63}$`)

// Role 保存角色基本字段，权限集合通过独立子资源替换。
type Role struct {
	RoleSummary
	Description string `json:"description"`
	Status      string `json:"status"`
	Version     uint64 `json:"version"`
}

// RoleInput 为角色基本资料的完整替换表示。
type RoleInput struct {
	Change
	Code        string `json:"code"`
	Name        string `json:"name"`
	Description string `json:"description"`
}

// PermissionInput 替换角色全部权限，遗漏能力即撤销，不隐式授权未来新增能力。
type PermissionInput struct {
	Change
	Permissions []Grant `json:"permissions"`
}

// SaveRole 创建或完整修改角色资料，更新时编码不可修改。
func (s Service) SaveRole(ctx context.Context, op Operator, id uint64, input RoleInput) (Result, error) {
	if !CodePattern.MatchString(input.Code) || !apiutil.Text(input.Name, 100, true) || !apiutil.Text(input.Description, 1000, false) {
		return Result{}, apiutil.Invalid
	}
	return s.mutate(ctx, op, "role:write", "role.save", id, input.Change, input, "", false, false, func(tx *sql.Tx) (Result, any, any, error) {
		var before Role
		if id == 0 {
			entry, err := tx.ExecContext(ctx, "INSERT INTO roles(code,name,description) VALUES(?,?,?)", input.Code, input.Name, input.Description)
			if err != nil {
				return Result{}, nil, nil, err
			}
			created, err := entry.LastInsertId()
			return Result{uint64(created), 1}, nil, input, err
		}
		err := tx.QueryRowContext(ctx, "SELECT code,name,description,status,version FROM roles WHERE id=? FOR UPDATE", id).Scan(&before.Code, &before.Name, &before.Description, &before.Status, &before.Version)
		if err != nil {
			return Result{}, nil, nil, err
		}
		if err = checkVersion(before.Version, input.Version); err != nil {
			return Result{}, nil, nil, err
		}
		if before.Code != input.Code {
			return Result{}, nil, nil, apiutil.Invalid
		}
		_, err = tx.ExecContext(ctx, "UPDATE roles SET name=?,description=?,version=version+1 WHERE id=?", input.Name, input.Description, id)
		return Result{id, before.Version + 1}, before, input, err
	})
}

// ReplacePermissions 只允许超级管理员修改授权；版本针对整个角色，集合不得重复。
func (s Service) ReplacePermissions(ctx context.Context, op Operator, id uint64, input PermissionInput) (Result, error) {
	if input.Permissions == nil || len(input.Permissions) > len(Catalog) {
		return Result{}, apiutil.Invalid
	}
	seen := map[string]bool{}
	for _, g := range input.Permissions {
		if !ValidGrant(g) || seen[g.Code] {
			return Result{}, apiutil.Invalid
		}
		seen[g.Code] = true
	}
	return s.mutate(ctx, op, "role:write", "role.permissions", id, input.Change, input, "", true, false, func(tx *sql.Tx) (Result, any, any, error) {
		var version uint64
		if err := tx.QueryRowContext(ctx, "SELECT version FROM roles WHERE id=? FOR UPDATE", id).Scan(&version); err != nil {
			return Result{}, nil, nil, err
		}
		if err := checkVersion(version, input.Version); err != nil {
			return Result{}, nil, nil, err
		}
		before, err := RoleGrants(ctx, tx, id)
		if err != nil {
			return Result{}, nil, nil, err
		}
		if _, err = tx.ExecContext(ctx, "DELETE FROM role_permissions WHERE role_id=?", id); err != nil {
			return Result{}, nil, nil, err
		}
		for _, g := range input.Permissions {
			if _, err = tx.ExecContext(ctx, "INSERT INTO role_permissions(role_id,permission_code,data_scope) VALUES(?,?,?)", id, g.Code, g.Scope); err != nil {
				return Result{}, nil, nil, err
			}
		}
		_, err = tx.ExecContext(ctx, "UPDATE roles SET version=version+1 WHERE id=?", id)
		return Result{id, version + 1}, before, input.Permissions, err
	})
}

// RoleGrants 读取角色的显式权限集合，包括停用角色的管理表示。
func RoleGrants(ctx context.Context, q Queryer, id uint64) ([]Grant, error) {
	rows, err := q.QueryContext(ctx, "SELECT permission_code,data_scope FROM role_permissions WHERE role_id=? ORDER BY permission_code", id)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Grant{}
	for rows.Next() {
		var g Grant
		if err = rows.Scan(&g.Code, &g.Scope); err != nil {
			return nil, err
		}
		out = append(out, g)
	}
	return out, rows.Err()
}
