// Package identity 表达可信的人工或系统执行身份，不接受 HTTP 正文直接指定系统身份。
package identity

import (
	"fmt"
	"github.com/yulindev/liteoms-api/internal/access"
	"github.com/yulindev/liteoms-api/internal/auth"
)

// Actor 的 Type 区分 user/system，Key 是稳定审计标识；能力仅用于人工授权，不进入请求摘要。
type Actor struct {
	Type, Key string
	Grants    access.Grants // Grants 由可信认证入口装载，不参与幂等摘要。
	UserID    *uint64
}

// User 从已认证会话构造人工身份。
func User(user auth.User) Actor {
	return Actor{Type: "user", Key: fmt.Sprintf("user:%d", user.ID), Grants: user.Grants, UserID: &user.ID}
}

// ImportWorker 是唯一受支持的系统身份，仅供内部应用用例调用。
func ImportWorker() Actor { return Actor{Type: "system", Key: "system:import_worker"} }

// Valid 防止内部调用误把缺失人工身份当成系统执行。
func (a Actor) Valid() bool {
	if a.Type == "system" {
		return a.Key == "system:import_worker" && a.UserID == nil && len(a.Grants) == 0
	}
	return a.Type == "user" && a.UserID != nil && *a.UserID > 0 && *a.UserID <= 9007199254740991 && a.Key == fmt.Sprintf("user:%d", *a.UserID) && a.Grants != nil
}

// Can 判断可信人工身份是否拥有单个能力；系统任务不能借此获取人工授权。
func (a Actor) Can(code string) bool { return a.Valid() && a.Type == "user" && a.Grants.Can(code) }
