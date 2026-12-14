package access

import "context"

// listRoles 使用调用方快照读取总数及角色分页，外部输入全部绑定为 SQL 参数。
func listRoles(ctx context.Context, q Queryer, filter ListQuery) ([]Role, int, error) {
	where := " WHERE (?='' OR LOCATE(?,code)>0 OR LOCATE(?,name)>0) AND (?='' OR status=?)"
	args := []any{filter.Keyword, filter.Keyword, filter.Keyword, filter.Status, filter.Status}
	var total int // total 是筛选后的角色总数。
	if err := q.QueryRowContext(ctx, "SELECT COUNT(*) FROM roles"+where, args...).Scan(&total); err != nil {
		return nil, 0, err
	}
	rows, err := q.QueryContext(ctx, "SELECT id,code,name,description,status,version FROM roles"+where+" ORDER BY id LIMIT ? OFFSET ?", append(args, filter.PageSize, (filter.Page-1)*filter.PageSize)...)
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()
	items := []Role{} // items 为空时仍序列化为空数组。
	for rows.Next() {
		var row Role // row 是当前记录的基本资料。
		if err = rows.Scan(&row.ID, &row.Code, &row.Name, &row.Description, &row.Status, &row.Version); err != nil {
			return nil, 0, err
		}
		items = append(items, row)
	}
	return items, total, rows.Err()
}

// loadRole 读取 id 对应角色，不限制启用状态。
func loadRole(ctx context.Context, q Queryer, id uint64) (row Role, err error) {
	err = q.QueryRowContext(ctx, "SELECT id,code,name,description,status,version FROM roles WHERE id=?", id).Scan(&row.ID, &row.Code, &row.Name, &row.Description, &row.Status, &row.Version)
	return
}

// loadRoleVersion 读取角色版本，与授权集合共用调用方事务。
func loadRoleVersion(ctx context.Context, q Queryer, id uint64) (version uint64, err error) {
	err = q.QueryRowContext(ctx, "SELECT version FROM roles WHERE id=?", id).Scan(&version)
	return
}

// listUsers 返回账号分页，角色摘要由应用层继续在同一事务中加载。
func listUsers(ctx context.Context, q Queryer, filter ListQuery) ([]ManagedUser, int, error) {
	where := " WHERE status<>'deleted' AND (?='' OR LOCATE(?,username)>0 OR LOCATE(?,display_name)>0) AND (?='' OR status=?) AND (?=0 OR EXISTS(SELECT 1 FROM user_roles ur WHERE ur.user_id=users.id AND ur.role_id=?))"
	args := []any{filter.Keyword, filter.Keyword, filter.Keyword, filter.Status, filter.Status, filter.RoleID, filter.RoleID}
	var total int // total 不包含逻辑删除账号。
	if err := q.QueryRowContext(ctx, "SELECT COUNT(*) FROM users"+where, args...).Scan(&total); err != nil {
		return nil, 0, err
	}
	rows, err := q.QueryContext(ctx, "SELECT id,username,display_name,is_super_admin,status,version FROM users"+where+" ORDER BY id LIMIT ? OFFSET ?", append(args, filter.PageSize, (filter.Page-1)*filter.PageSize)...)
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()
	items := []ManagedUser{} // items 不包含密码或会话信息。
	for rows.Next() {
		var row ManagedUser // row 是当前账号的可展示字段。
		if err = rows.Scan(&row.ID, &row.Username, &row.DisplayName, &row.SuperAdmin, &row.Status, &row.Version); err != nil {
			return nil, 0, err
		}
		items = append(items, row)
	}
	return items, total, rows.Err()
}

// loadUser 读取指定非删除账号，不选择密码摘要字段。
func loadUser(ctx context.Context, q Queryer, id uint64) (row ManagedUser, err error) {
	err = q.QueryRowContext(ctx, "SELECT id,username,display_name,is_super_admin,status,version FROM users WHERE id=? AND status<>'deleted'", id).Scan(&row.ID, &row.Username, &row.DisplayName, &row.SuperAdmin, &row.Status, &row.Version)
	return
}
