// Package identity 表达可信的人工或系统执行身份，不接受 HTTP 正文直接指定系统身份。
package identity

import (
	"fmt"
	"github.com/yulindev/liteoms-api/internal/auth"
)

// Actor 的 Type 区分 user/system，Key 是稳定审计标识；Role 只用于人工权限，不进入请求摘要。
type Actor struct {
	Type, Key, Role string
	UserID          *uint64
}

// User 从已认证会话构造人工身份。
func User(user auth.User) Actor {
	return Actor{Type: "user", Key: fmt.Sprintf("user:%d", user.ID), Role: user.Role, UserID: &user.ID}
}

// ImportWorker 是唯一受支持的系统身份，仅供内部应用用例调用。
func ImportWorker() Actor { return Actor{Type: "system", Key: "system:import_worker"} }

// Valid 防止内部调用误把缺失人工身份当成系统执行。
func (a Actor) Valid() bool {
	if a.Type == "system" {
		return a.Key == "system:import_worker" && a.UserID == nil && a.Role == ""
	}
	return a.Type == "user" && a.UserID != nil && *a.UserID > 0 && *a.UserID <= 9007199254740991 && a.Key == fmt.Sprintf("user:%d", *a.UserID) && (a.Role == "admin" || a.Role == "operator")
}
