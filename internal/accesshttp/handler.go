// Package accesshttp 适配菜单、角色和用户管理的 HTTP 协议，事务规则由 access 服务维护。
package accesshttp

import (
	"database/sql"
	"github.com/gin-gonic/gin"
	"github.com/yulindev/liteoms-api/internal/access"
	"github.com/yulindev/liteoms-api/internal/apiutil"
	"github.com/yulindev/liteoms-api/internal/auth"
)

// Handler 持有管理服务所需连接池和菜单深度配置。
type Handler struct {
	DB       *sql.DB
	MaxDepth int
}

// operator 从可信认证上下文取得操作身份，不能从正文注入。
func operator(c *gin.Context) access.Operator {
	u, _ := auth.CurrentUser(c)
	return access.Operator{ID: u.ID}
}

// reply 统一管理响应和安全错误。
func reply(c *gin.Context, out any, err error) {
	if err != nil {
		apiutil.Fail(c, err)
		return
	}
	c.JSON(200, out)
}

// Register 统一注册菜单、角色和用户管理接口，认证与业务授权仍按具体能力检查。
func (h Handler) Register(r *gin.Engine, a auth.Handler) {
	h.registerUsers(r, a)
	r.GET("/permissions/tree", a.Authenticate(), auth.Require("role:read", "menu:read"), func(c *gin.Context) {
		menus, err := access.LoadMenus(c.Request.Context(), h.DB)
		if err != nil {
			apiutil.Fail(c, err)
			return
		}
		c.JSON(200, gin.H{"items": access.Catalog, "tree": access.PermissionTree(menus)})
	})
	menus := r.Group("/menus", a.Authenticate())
	menus.GET("/tree", auth.Require("menu:read"), h.menus)
	menus.GET("/route-options", auth.Require("menu:read"), func(c *gin.Context) {
		c.JSON(200, gin.H{"items": access.RoutePermissions, "icon_keys": access.IconKeys})
	})
	menus.POST("", auth.Require("menu:write"), h.write("menu"))
	menus.PUT("/:id", auth.Require("menu:write"), h.write("menu"))
	menus.PUT("/:id/status", auth.Require("menu:status"), h.status("menu"))
	roles := r.Group("/roles", a.Authenticate())
	roles.GET("", auth.Require("role:read"), h.roles)
	roles.GET("/:id", auth.Require("role:read"), h.role)
	roles.GET("/:id/permissions", auth.Require("role:read"), h.permissions)
	roles.GET("/:id/users", auth.Require("role:read"), h.users)
	roles.POST("", auth.Require("role:write"), h.write("role"))
	roles.PUT("/:id", auth.Require("role:write"), h.write("role"))
	roles.PUT("/:id/status", auth.Require("role:status"), h.status("role"))
	roles.PUT("/:id/permissions", auth.Require("role:write"), h.write("permissions"))
}

// registerUsers 注册用户资料、角色分配和账号状态管理接口。
func (h Handler) registerUsers(r *gin.Engine, a auth.Handler) {
	g := r.Group("/users", a.Authenticate())
	g.GET("", auth.Require("user:read"), h.users)
	g.GET("/:id", auth.Require("user:read"), h.user)
	g.POST("", auth.Require("user:create"), h.write("user"))
	g.PUT("/:id", auth.Require("user:update"), h.write("user"))
	g.PUT("/:id/roles", auth.Require("user:update"), h.write("user-roles"))
	g.PUT("/:id/status", auth.Require("user:status"), h.status("user"))
	g.POST("/:id/password-resets", auth.Require("user:reset-password"), h.write("password"))
	g.DELETE("/:id", auth.Require("user:delete"), h.status("user"))
}

// write 严格解码不同资源的固定 DTO，不使用任意字段更新。
func (h Handler) write(kind string) gin.HandlerFunc {
	return func(c *gin.Context) {
		id := uint64(0)
		var err error
		if c.Param("id") != "" {
			id, err = apiutil.ID(c.Param("id"))
			if err != nil {
				apiutil.Fail(c, err)
				return
			}
		}
		service := access.Service{DB: h.DB, MaxDepth: h.MaxDepth}
		var out access.Result
		switch kind {
		case "menu":
			var input access.MenuInput
			err = apiutil.Decode(c, &input)
			if err == nil {
				out, err = service.SaveMenu(c.Request.Context(), operator(c), id, input)
			}
		case "role":
			var input access.RoleInput
			err = apiutil.Decode(c, &input)
			if err == nil {
				out, err = service.SaveRole(c.Request.Context(), operator(c), id, input)
			}
		case "permissions":
			var input access.PermissionInput
			err = apiutil.Decode(c, &input)
			if err == nil {
				out, err = service.ReplacePermissions(c.Request.Context(), operator(c), id, input)
			}
		case "user":
			var input access.UserInput
			err = apiutil.Decode(c, &input)
			if err == nil {
				out, err = service.SaveUser(c.Request.Context(), operator(c), id, input)
			}
		case "user-roles":
			var input access.RolesInput
			err = apiutil.Decode(c, &input)
			if err == nil {
				out, err = service.ReplaceUserRoles(c.Request.Context(), operator(c), id, input)
			}
		case "password":
			var input access.PasswordInput
			err = apiutil.Decode(c, &input)
			if err == nil {
				out, err = service.ResetPassword(c.Request.Context(), operator(c), id, input)
			}
		}
		reply(c, out, err)
	}
}

// status 删除操作同样携带版本和幂等键，删除是受审计的账号状态变更。
func (h Handler) status(resource string) gin.HandlerFunc {
	return func(c *gin.Context) {
		id, err := apiutil.ID(c.Param("id"))
		if err != nil {
			apiutil.Fail(c, err)
			return
		}
		var input access.StatusInput
		if err = apiutil.Decode(c, &input); err != nil {
			apiutil.Fail(c, err)
			return
		}
		if c.Request.Method == "DELETE" {
			input.Status = "deleted"
		}
		out, err := (access.Service{DB: h.DB}).SetStatus(c.Request.Context(), operator(c), resource, id, input)
		reply(c, out, err)
	}
}
