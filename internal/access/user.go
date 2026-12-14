package access

import (
	"context"
	"database/sql"
	"github.com/yulindev/liteoms-api/internal/apiutil"
	"golang.org/x/crypto/bcrypt"
	"strings"
)

// ManagedUser 不返回密码摘要，角色集合由子资源管理。
type ManagedUser struct {
	ID          uint64        `json:"id"`
	Username    string        `json:"username"`
	DisplayName string        `json:"display_name"`
	SuperAdmin  bool          `json:"is_super_admin"`
	Status      string        `json:"status"`
	Version     uint64        `json:"version"`
	Roles       []RoleSummary `json:"roles"`
}

// UserInput 创建账号时要求密码；编辑基本资料不允许修改账号及密码。
type UserInput struct {
	Change
	Username    string `json:"username"`
	DisplayName string `json:"display_name"`
	Password    string `json:"password,omitempty"`
}

// RolesInput 完整替换一个普通用户的角色集合。
type RolesInput struct {
	Change
	RoleIDs []uint64 `json:"role_ids"`
}

// PasswordInput 管理员重置普通账号密码，成功后撤销其全部会话。
type PasswordInput struct {
	Change
	Password string `json:"password"`
}

// StatusInput 是状态子资源的完整表示。
type StatusInput struct {
	Change
	Status string `json:"status"`
}

// readUser 在共同管理事务中锁定目标，超级管理员不允许管理接口修改。
func readUser(ctx context.Context, tx *sql.Tx, id uint64) (ManagedUser, error) {
	var u ManagedUser
	err := tx.QueryRowContext(ctx, "SELECT id,username,display_name,is_super_admin,status,version FROM users WHERE id=? AND status<>'deleted' FOR UPDATE", id).Scan(&u.ID, &u.Username, &u.DisplayName, &u.SuperAdmin, &u.Status, &u.Version)
	if err == nil && u.SuperAdmin {
		err = forbidden()
	}
	return u, err
}

// SaveUser 创建无角色账号，分配角色独立确认；资料编辑保留已有密码。
func (s Service) SaveUser(ctx context.Context, op Operator, id uint64, input UserInput) (Result, error) {
	if input.Username == "" || len(input.Username) > 64 || strings.TrimSpace(input.Username) != input.Username || !apiutil.Text(input.DisplayName, 100, true) || (id == 0 && (len(input.Password) < 8 || len(input.Password) > 72)) || (id != 0 && input.Password != "") {
		return Result{}, apiutil.Invalid
	}
	permission := "user:update"
	if id == 0 {
		permission = "user:create"
	}
	safeInput := input
	safeInput.Password = ""
	return s.mutate(ctx, op, permission, "user.save", id, input.Change, safeInput, input.Password, false, false, func(tx *sql.Tx) (Result, any, any, error) {
		safe := map[string]string{"username": input.Username, "display_name": input.DisplayName}
		if id == 0 {
			hash, err := bcrypt.GenerateFromPassword([]byte(input.Password), bcrypt.DefaultCost)
			if err != nil {
				return Result{}, nil, nil, err
			}
			entry, err := tx.ExecContext(ctx, "INSERT INTO users(username,display_name,password_hash,status) VALUES(?,?,?,'active')", input.Username, input.DisplayName, string(hash))
			if err != nil {
				return Result{}, nil, nil, err
			}
			created, err := entry.LastInsertId()
			return Result{uint64(created), 1}, nil, safe, err
		}
		before, err := readUser(ctx, tx, id)
		if err != nil {
			return Result{}, nil, nil, err
		}
		if err = checkVersion(before.Version, input.Version); err != nil {
			return Result{}, nil, nil, err
		}
		if before.Username != input.Username {
			return Result{}, nil, nil, apiutil.Invalid
		}
		_, err = tx.ExecContext(ctx, "UPDATE users SET display_name=?,version=version+1 WHERE id=?", input.DisplayName, id)
		return Result{id, before.Version + 1}, before, safe, err
	})
}

// ReplaceUserRoles 超级管理员才能分配角色，拒绝不存在、停用和重复的角色。
func (s Service) ReplaceUserRoles(ctx context.Context, op Operator, id uint64, input RolesInput) (Result, error) {
	if input.RoleIDs == nil || len(input.RoleIDs) > 100 {
		return Result{}, apiutil.Invalid
	}
	seen := map[uint64]bool{}
	for _, role := range input.RoleIDs {
		if role == 0 || role > 9007199254740991 || seen[role] {
			return Result{}, apiutil.Invalid
		}
		seen[role] = true
	}
	return s.mutate(ctx, op, "user:update", "user.roles", id, input.Change, input, "", true, false, func(tx *sql.Tx) (Result, any, any, error) {
		before, err := readUser(ctx, tx, id)
		if err != nil {
			return Result{}, nil, nil, err
		}
		if err = checkVersion(before.Version, input.Version); err != nil {
			return Result{}, nil, nil, err
		}
		before.Roles, err = LoadRoles(ctx, tx, id)
		if err != nil {
			return Result{}, nil, nil, err
		}
		for _, role := range input.RoleIDs {
			var found uint64
			if err = tx.QueryRowContext(ctx, "SELECT id FROM roles WHERE id=? AND (status='active' OR EXISTS(SELECT 1 FROM user_roles ur WHERE ur.role_id=roles.id AND ur.user_id=?))", role, id).Scan(&found); err != nil {
				return Result{}, nil, nil, err
			}
		}
		if _, err = tx.ExecContext(ctx, "DELETE FROM user_roles WHERE user_id=?", id); err != nil {
			return Result{}, nil, nil, err
		}
		for _, role := range input.RoleIDs {
			if _, err = tx.ExecContext(ctx, "INSERT INTO user_roles(user_id,role_id) VALUES(?,?)", id, role); err != nil {
				return Result{}, nil, nil, err
			}
		}
		_, err = tx.ExecContext(ctx, "UPDATE users SET version=version+1 WHERE id=?", id)
		return Result{id, before.Version + 1}, before, input.RoleIDs, err
	})
}

// ResetPassword 不记录密码明文；幂等成功重放不会重复撤销后续新登录会话。
func (s Service) ResetPassword(ctx context.Context, op Operator, id uint64, input PasswordInput) (Result, error) {
	if len(input.Password) < 8 || len(input.Password) > 72 {
		return Result{}, apiutil.Invalid
	}
	return s.mutate(ctx, op, "user:reset-password", "user.password-reset", id, input.Change, input.Change, input.Password, false, false, func(tx *sql.Tx) (Result, any, any, error) {
		before, err := readUser(ctx, tx, id)
		if err != nil {
			return Result{}, nil, nil, err
		}
		if err = checkVersion(before.Version, input.Version); err != nil {
			return Result{}, nil, nil, err
		}
		hash, err := bcrypt.GenerateFromPassword([]byte(input.Password), bcrypt.DefaultCost)
		if err != nil {
			return Result{}, nil, nil, err
		}
		if _, err = tx.ExecContext(ctx, "UPDATE users SET password_hash=?,version=version+1 WHERE id=?", string(hash), id); err != nil {
			return Result{}, nil, nil, err
		}
		_, err = tx.ExecContext(ctx, "DELETE FROM sessions WHERE user_id=?", id)
		return Result{id, before.Version + 1}, nil, map[string]bool{"password_reset": true}, err
	})
}

// SetStatus 只接受内部资源枚举；软删除账号仍保留业务审计引用。
func (s Service) SetStatus(ctx context.Context, op Operator, resource string, id uint64, input StatusInput) (Result, error) {
	if resource != "user" && resource != "role" && resource != "menu" {
		return Result{}, apiutil.Invalid
	}
	if input.Status != "active" && input.Status != "inactive" && !(resource == "user" && (input.Status == "disabled" || input.Status == "deleted")) {
		return Result{}, apiutil.Invalid
	}
	if resource == "user" && input.Status == "inactive" {
		return Result{}, apiutil.Invalid
	}
	permission := resource + ":status"
	if input.Status == "deleted" {
		permission = "user:delete"
	}
	return s.mutate(ctx, op, permission, resource+".status", id, input.Change, input, "", false, resource == "menu", func(tx *sql.Tx) (Result, any, any, error) {
		var version uint64
		var prior string
		var protected bool
		query := "SELECT version,status,FALSE FROM roles WHERE id=? FOR UPDATE"
		if resource == "user" {
			query = "SELECT version,status,is_super_admin FROM users WHERE id=? AND status<>'deleted' FOR UPDATE"
		}
		if resource == "menu" {
			query = "SELECT version,status,is_protected FROM menus WHERE id=? FOR UPDATE"
		}
		if err := tx.QueryRowContext(ctx, query, id).Scan(&version, &prior, &protected); err != nil {
			return Result{}, nil, nil, err
		}
		if protected {
			return Result{}, nil, nil, forbidden()
		}
		if err := checkVersion(version, input.Version); err != nil {
			return Result{}, nil, nil, err
		}
		// 表名仅来自上方固定内部枚举，不拼接客户端输入。
		_, err := tx.ExecContext(ctx, "UPDATE "+resource+"s SET status=?,version=version+1 WHERE id=?", input.Status, id)
		if err != nil {
			return Result{}, nil, nil, err
		}
		if resource == "user" && input.Status != "active" {
			_, err = tx.ExecContext(ctx, "DELETE FROM sessions WHERE user_id=?", id)
		}
		return Result{id, version + 1}, map[string]string{"status": prior}, map[string]string{"status": input.Status}, err
	})
}
