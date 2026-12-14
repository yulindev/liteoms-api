package accesshttp

import (
	"github.com/gin-gonic/gin"
	"github.com/yulindev/liteoms-api/internal/access"
	"github.com/yulindev/liteoms-api/internal/apiutil"
)

// menus 返回完整管理树，停用节点仍可维护；导航裁剪由授权快照负责。
func (h Handler) menus(c *gin.Context) {
	out, err := access.LoadMenus(c.Request.Context(), h.DB)
	reply(c, gin.H{"items": out}, err)
}

// listQuery 转换 HTTP 参数；应用服务统一校验业务筛选条件。
func listQuery(c *gin.Context) (query access.ListQuery, err error) {
	query.Page, query.PageSize, err = apiutil.Page(c)
	query.Keyword, query.Status = c.Query("keyword"), c.Query("status")
	return
}

// roles 返回角色分页，接口层不直接执行 SQL。
func (h Handler) roles(c *gin.Context) {
	query, err := listQuery(c)
	if err != nil {
		apiutil.Fail(c, err)
		return
	}
	out, err := (access.Service{DB: h.DB}).ListRoles(c.Request.Context(), query)
	reply(c, out, err)
}

// role 返回指定角色基本资料。
func (h Handler) role(c *gin.Context) {
	id, err := apiutil.ID(c.Param("id"))
	if err != nil {
		apiutil.Fail(c, err)
		return
	}
	out, err := (access.Service{DB: h.DB}).GetRole(c.Request.Context(), id)
	reply(c, out, err)
}

// permissions 返回指定角色的版本和显式授权快照。
func (h Handler) permissions(c *gin.Context) {
	id, err := apiutil.ID(c.Param("id"))
	if err != nil {
		apiutil.Fail(c, err)
		return
	}
	out, err := (access.Service{DB: h.DB}).GetRolePermissions(c.Request.Context(), id)
	reply(c, out, err)
}

// users 复用同一应用查询处理用户列表及指定角色成员分页。
func (h Handler) users(c *gin.Context) {
	query, err := listQuery(c)
	if err == nil && c.Param("id") != "" {
		query.RoleID, err = apiutil.ID(c.Param("id"))
	}
	if err != nil {
		apiutil.Fail(c, err)
		return
	}
	out, err := (access.Service{DB: h.DB}).ListUsers(c.Request.Context(), query)
	reply(c, out, err)
}

// user 返回指定非删除账号及角色摘要。
func (h Handler) user(c *gin.Context) {
	id, err := apiutil.ID(c.Param("id"))
	if err != nil {
		apiutil.Fail(c, err)
		return
	}
	out, err := (access.Service{DB: h.DB}).GetUser(c.Request.Context(), id)
	reply(c, out, err)
}
