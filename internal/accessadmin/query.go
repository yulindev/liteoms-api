package accessadmin

import (
	"database/sql"
	"github.com/gin-gonic/gin"
	"github.com/yulindev/liteoms-api/internal/access"
	"github.com/yulindev/liteoms-api/internal/apiutil"
)

// menus 返回完整管理树，停用节点仍可维护；导航裁剪由授权快照负责。
func (h Handler) menus(c *gin.Context) {
	out, err := access.LoadMenus(c.Request.Context(), h.DB)
	reply(c, gin.H{"items": out}, err)
}

// roles 限定分页和筛选，角色选项接口复用该分页协议。
func (h Handler) roles(c *gin.Context) {
	page, size, err := apiutil.Page(c)
	if err != nil {
		apiutil.Fail(c, err)
		return
	}
	keyword, status := c.Query("keyword"), c.Query("status")
	if !apiutil.Text(keyword, 100, false) || (status != "" && status != "active" && status != "inactive") {
		apiutil.Fail(c, apiutil.Invalid)
		return
	}
	where := " WHERE (?='' OR LOCATE(?,code)>0 OR LOCATE(?,name)>0) AND (?='' OR status=?)"
	args := []any{keyword, keyword, keyword, status, status}
	var total int
	if err = h.DB.QueryRowContext(c.Request.Context(), "SELECT COUNT(*) FROM roles"+where, args...).Scan(&total); err != nil {
		apiutil.Fail(c, err)
		return
	}
	rows, err := h.DB.QueryContext(c.Request.Context(), "SELECT id,code,name,description,status,version FROM roles"+where+" ORDER BY id LIMIT ? OFFSET ?", append(args, size, (page-1)*size)...)
	if err != nil {
		apiutil.Fail(c, err)
		return
	}
	defer rows.Close()
	items := []access.Role{}
	for rows.Next() {
		var row access.Role
		if err = rows.Scan(&row.ID, &row.Code, &row.Name, &row.Description, &row.Status, &row.Version); err != nil {
			apiutil.Fail(c, err)
			return
		}
		items = append(items, row)
	}
	reply(c, gin.H{"items": items, "total": total, "page": page, "page_size": size}, rows.Err())
}

// role 返回角色基本资料。
func (h Handler) role(c *gin.Context) {
	id, err := apiutil.ID(c.Param("id"))
	if err != nil {
		apiutil.Fail(c, err)
		return
	}
	var row access.Role
	err = h.DB.QueryRowContext(c.Request.Context(), "SELECT id,code,name,description,status,version FROM roles WHERE id=?", id).Scan(&row.ID, &row.Code, &row.Name, &row.Description, &row.Status, &row.Version)
	reply(c, row, err)
}

// permissions 在同一只读事务中返回角色版本及显式授权，避免基于混合版本覆盖权限。
func (h Handler) permissions(c *gin.Context) {
	id, err := apiutil.ID(c.Param("id"))
	if err != nil {
		apiutil.Fail(c, err)
		return
	}
	tx, err := h.DB.BeginTx(c.Request.Context(), &sql.TxOptions{Isolation: sql.LevelRepeatableRead, ReadOnly: true})
	if err != nil {
		apiutil.Fail(c, err)
		return
	}
	defer tx.Rollback()
	var version uint64
	if err = tx.QueryRowContext(c.Request.Context(), "SELECT version FROM roles WHERE id=?", id).Scan(&version); err != nil {
		apiutil.Fail(c, err)
		return
	}
	items, err := access.RoleGrants(c.Request.Context(), tx, id)
	if err == nil {
		err = tx.Commit()
	}
	reply(c, gin.H{"version": version, "permissions": items}, err)
}

// users 同时支持用户列表和指定角色成员分页，所有响应均不包含密码哈希。
func (h Handler) users(c *gin.Context) {
	page, size, err := apiutil.Page(c)
	if err != nil {
		apiutil.Fail(c, err)
		return
	}
	role := uint64(0)
	if c.Param("id") != "" {
		role, err = apiutil.ID(c.Param("id"))
		if err != nil {
			apiutil.Fail(c, err)
			return
		}
	}
	keyword, status := c.Query("keyword"), c.Query("status")
	if !apiutil.Text(keyword, 100, false) || (status != "" && status != "active" && status != "disabled") {
		apiutil.Fail(c, apiutil.Invalid)
		return
	}
	// 版本与角色集合必须来自同一个快照，避免用混合表示覆盖授权。
	tx, err := h.DB.BeginTx(c.Request.Context(), &sql.TxOptions{Isolation: sql.LevelRepeatableRead, ReadOnly: true})
	if err != nil {
		apiutil.Fail(c, err)
		return
	}
	defer tx.Rollback()
	where := " WHERE status<>'deleted' AND (?='' OR LOCATE(?,username)>0 OR LOCATE(?,display_name)>0) AND (?='' OR status=?) AND (?=0 OR EXISTS(SELECT 1 FROM user_roles ur WHERE ur.user_id=users.id AND ur.role_id=?))"
	args := []any{keyword, keyword, keyword, status, status, role, role}
	var total int
	if err = tx.QueryRowContext(c.Request.Context(), "SELECT COUNT(*) FROM users"+where, args...).Scan(&total); err != nil {
		apiutil.Fail(c, err)
		return
	}
	rows, err := tx.QueryContext(c.Request.Context(), "SELECT id,username,display_name,is_super_admin,status,version FROM users"+where+" ORDER BY id LIMIT ? OFFSET ?", append(args, size, (page-1)*size)...)
	if err != nil {
		apiutil.Fail(c, err)
		return
	}
	items := []access.ManagedUser{}
	for rows.Next() {
		var row access.ManagedUser
		if err = rows.Scan(&row.ID, &row.Username, &row.DisplayName, &row.SuperAdmin, &row.Status, &row.Version); err != nil {
			break
		}
		items = append(items, row)
	}
	if err == nil {
		err = rows.Err()
	}
	rows.Close()
	if err != nil {
		apiutil.Fail(c, err)
		return
	}
	for i := range items {
		items[i].Roles, err = access.LoadRoles(c.Request.Context(), tx, items[i].ID)
		if err != nil {
			apiutil.Fail(c, err)
			return
		}
	}
	reply(c, gin.H{"items": items, "total": total, "page": page, "page_size": size}, tx.Commit())
}

// user 返回非删除账号详情及其已分配角色摘要。
func (h Handler) user(c *gin.Context) {
	id, err := apiutil.ID(c.Param("id"))
	if err != nil {
		apiutil.Fail(c, err)
		return
	}
	// 单条资料和多角色同样采用一致性快照。
	tx, err := h.DB.BeginTx(c.Request.Context(), &sql.TxOptions{Isolation: sql.LevelRepeatableRead, ReadOnly: true})
	if err != nil {
		apiutil.Fail(c, err)
		return
	}
	defer tx.Rollback()
	var row access.ManagedUser
	err = tx.QueryRowContext(c.Request.Context(), "SELECT id,username,display_name,is_super_admin,status,version FROM users WHERE id=? AND status<>'deleted'", id).Scan(&row.ID, &row.Username, &row.DisplayName, &row.SuperAdmin, &row.Status, &row.Version)
	if err == nil {
		row.Roles, err = access.LoadRoles(c.Request.Context(), tx, id)
	}
	if err == nil {
		err = tx.Commit()
	}
	reply(c, row, err)
}
