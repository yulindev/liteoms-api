package access

import (
	"context"
	"database/sql"
	"github.com/yulindev/liteoms-api/internal/apiutil"
)

// ListQuery 是管理列表查询条件；RoleID 为零表示不限制用户所属角色。
type ListQuery struct {
	Page     int    // Page 从一开始，最多十万页。
	PageSize int    // PageSize 每页一至一百条。
	Keyword  string // Keyword 匹配编码、账号或名称。
	Status   string // Status 为空时不限状态。
	RoleID   uint64 // RoleID 仅用于用户及角色成员列表。
}

// PageResult 保留统一分页协议，空列表使用空数组。
type PageResult[T any] struct {
	Items    []T `json:"items"`     // Items 是当前页记录。
	Total    int `json:"total"`     // Total 是筛选后的总数。
	Page     int `json:"page"`      // Page 是当前页码。
	PageSize int `json:"page_size"` // PageSize 是每页数量。
}

// RolePermissions 将角色版本与显式授权绑定为同一快照。
type RolePermissions struct {
	Version     uint64  `json:"version"`     // Version 用于并发修改校验。
	Permissions []Grant `json:"permissions"` // Permissions 不从菜单反推。
}

// validate 校验分页及筛选边界，避免非 HTTP 调用绕过输入约束。
func (q ListQuery) validate(inactive string) error {
	if q.Page < 1 || q.Page > 100000 || q.PageSize < 1 || q.PageSize > 100 || !apiutil.Text(q.Keyword, 100, false) || (q.Status != "" && q.Status != "active" && q.Status != inactive) {
		return apiutil.Invalid
	}
	return nil
}

// readSnapshot 统一管理只读事务；read 必须始终使用传入的 tx，失败回滚。
func (s Service) readSnapshot(ctx context.Context, read func(tx *sql.Tx) error) error {
	tx, err := s.DB.BeginTx(ctx, &sql.TxOptions{Isolation: sql.LevelRepeatableRead, ReadOnly: true})
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err = read(tx); err != nil {
		return err
	}
	return tx.Commit()
}

// ListRoles 返回角色分页，计数与明细来自同一快照；调用入口负责读取权限检查。
func (s Service) ListRoles(ctx context.Context, query ListQuery) (out PageResult[Role], err error) {
	if err = query.validate("inactive"); err != nil {
		return out, err
	}
	out.Page, out.PageSize = query.Page, query.PageSize
	err = s.readSnapshot(ctx, func(tx *sql.Tx) error {
		out.Items, out.Total, err = listRoles(ctx, tx, query)
		return err
	})
	return
}

// GetRole 返回指定角色，不存在时保留 sql.ErrNoRows 供统一错误层转换。
func (s Service) GetRole(ctx context.Context, id uint64) (Role, error) {
	return loadRole(ctx, s.DB, id)
}

// GetRolePermissions 返回指定角色版本及授权，防止混合版本覆盖。
func (s Service) GetRolePermissions(ctx context.Context, id uint64) (out RolePermissions, err error) {
	err = s.readSnapshot(ctx, func(tx *sql.Tx) error {
		out.Version, err = loadRoleVersion(ctx, tx, id)
		if err != nil {
			return err
		}
		out.Permissions, err = RoleGrants(ctx, tx, id)
		return err
	})
	return
}

// ListUsers 返回非删除账号及角色摘要，计数、版本和角色关系来自同一快照。
func (s Service) ListUsers(ctx context.Context, query ListQuery) (out PageResult[ManagedUser], err error) {
	if err = query.validate("disabled"); err != nil {
		return out, err
	}
	out.Page, out.PageSize = query.Page, query.PageSize
	err = s.readSnapshot(ctx, func(tx *sql.Tx) error {
		out.Items, out.Total, err = listUsers(ctx, tx, query)
		if err != nil {
			return err
		}
		for i := range out.Items {
			out.Items[i].Roles, err = LoadRoles(ctx, tx, out.Items[i].ID)
			if err != nil {
				return err
			}
		}
		return nil
	})
	return
}

// GetUser 在同一快照读取非删除账号及多角色，不读取密码摘要。
func (s Service) GetUser(ctx context.Context, id uint64) (out ManagedUser, err error) {
	err = s.readSnapshot(ctx, func(tx *sql.Tx) error {
		out, err = loadUser(ctx, tx, id)
		if err != nil {
			return err
		}
		out.Roles, err = LoadRoles(ctx, tx, id)
		return err
	})
	return
}
