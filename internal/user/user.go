// Package user 保留用户模块注册入口，管理事务统一复用授权服务。
package user

import (
	"database/sql"
	"github.com/gin-gonic/gin"
	"github.com/yulindev/liteoms-api/internal/accessadmin"
	"github.com/yulindev/liteoms-api/internal/auth"
)

// Handler 提供用户管理 API 注册入口。
type Handler struct{ DB *sql.DB }

// Register 注册新版多角色用户接口，不保留旧单角色协议。
func (h Handler) Register(r *gin.Engine, a auth.Handler) {
	(accessadmin.Handler{DB: h.DB}).RegisterUsers(r, a)
}
