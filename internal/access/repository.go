package access

import (
	"context"
	"database/sql"
	"sort"
)

// Queryer 允许连接池与事务共用读取方法，快照内不得切回连接池。
type Queryer interface {
	QueryContext(context.Context, string, ...any) (*sql.Rows, error)
	QueryRowContext(context.Context, string, ...any) *sql.Row
}

// LoadGrants 只合并启用角色，禁用角色的能力在下一次请求立即失效。
func LoadGrants(ctx context.Context, q Queryer, userID uint64, super bool) (Grants, error) {
	grants := Grants{}
	if super {
		for _, p := range Catalog {
			scope := ""
			if p.Scoped {
				scope = "all"
			}
			grants[p.Code] = scope
		}
		return grants, nil
	}
	rows, err := q.QueryContext(ctx, "SELECT rp.permission_code,rp.data_scope FROM user_roles ur JOIN roles r ON r.id=ur.role_id AND r.status='active' JOIN role_permissions rp ON rp.role_id=r.id WHERE ur.user_id=?", userID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var g Grant
		if err = rows.Scan(&g.Code, &g.Scope); err != nil {
			return nil, err
		}
		if ValidGrant(g) {
			grants.Merge(g.Code, g.Scope)
		}
	}
	return grants, rows.Err()
}

// LoadRoles 返回已分配角色摘要（含停用角色），角色状态不会隐式删除关系；展示层不据此推导权限。
func LoadRoles(ctx context.Context, q Queryer, userID uint64) ([]RoleSummary, error) {
	rows, err := q.QueryContext(ctx, "SELECT r.id,r.code,r.name FROM user_roles ur JOIN roles r ON r.id=ur.role_id WHERE ur.user_id=? ORDER BY r.id", userID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []RoleSummary{}
	for rows.Next() {
		var r RoleSummary
		if err = rows.Scan(&r.ID, &r.Code, &r.Name); err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

// LoadMenus 按管理排序读取完整菜单，空路由统一为空字符串。
func LoadMenus(ctx context.Context, q Queryer) ([]Menu, error) {
	rows, err := q.QueryContext(ctx, "SELECT id,parent_id,code,type,name_zh,name_en,icon_key,COALESCE(route_id,''),sort,status,version,is_protected FROM menus ORDER BY sort,id")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Menu{}
	for rows.Next() {
		var m Menu
		if err = rows.Scan(&m.ID, &m.ParentID, &m.Code, &m.Type, &m.NameZH, &m.NameEN, &m.IconKey, &m.RouteID, &m.Sort, &m.Status, &m.Version, &m.Protected); err != nil {
			return nil, err
		}
		m.Children = []Menu{}
		out = append(out, m)
	}
	return out, rows.Err()
}

// LoadSnapshot 在一个一致性快照内检查当前账号、能力、修订号与导航，权限读取失败时关闭访问。
func LoadSnapshot(ctx context.Context, db *sql.DB, userID uint64) (Snapshot, error) {
	out := Snapshot{}
	tx, err := db.BeginTx(ctx, &sql.TxOptions{Isolation: sql.LevelRepeatableRead, ReadOnly: true})
	if err != nil {
		return out, err
	}
	defer tx.Rollback()
	var super bool
	if err = tx.QueryRowContext(ctx, "SELECT is_super_admin FROM users WHERE id=? AND status='active'", userID).Scan(&super); err != nil {
		return out, err
	}
	if err = tx.QueryRowContext(ctx, "SELECT authorization_revision,navigation_revision FROM access_state WHERE id=1").Scan(&out.AccessRevision, &out.NavigationRevision); err != nil {
		return out, err
	}
	out.DataScopes, err = LoadGrants(ctx, tx, userID, super)
	out.SuperAdmin = super
	if err != nil {
		return out, err
	}
	menus, err := LoadMenus(ctx, tx)
	if err != nil {
		return out, err
	}
	if err = ValidateTree(menus, 64); err != nil {
		return out, err
	}
	out.Navigation, out.RouteIDs = Navigation(menus, out.DataScopes)
	out.Permissions = []string{}
	for code := range out.DataScopes {
		out.Permissions = append(out.Permissions, code)
	}
	sort.Strings(out.Permissions)
	return out, tx.Commit()
}
