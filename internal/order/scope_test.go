package order

import (
	rights "github.com/yulindev/liteoms-api/internal/access"
	"github.com/yulindev/liteoms-api/internal/identity"
	"testing"
)

// TestPermissionScopes 验证全量查询不会扩大取消范围，且 own 不包含渠道订单。
func TestPermissionScopes(t *testing.T) {
	owner, other := uint64(2), uint64(3)
	actor := identity.Actor{Type: "user", Key: "user:2", UserID: &owner, Grants: rights.Grants{"order:read": "all", "order:cancel": "own"}}
	foreign := Summary{SourceType: "manual", CreatedBy: &other}
	if err := access(actor, foreign); err != nil {
		t.Fatal("全量读取被拒绝", err)
	}
	if access(actor, foreign, "order:cancel") == nil {
		t.Fatal("查询范围扩大到取消范围")
	}
	own := Summary{SourceType: "manual", CreatedBy: &owner}
	if err := access(actor, own, "order:cancel"); err != nil {
		t.Fatal("本人取消被拒绝", err)
	}
	own.SourceType = "channel"
	if access(actor, own, "order:cancel") == nil {
		t.Fatal("本人范围包含渠道订单")
	}
	if access(actor, foreign, "order:ship") == nil {
		t.Fatal("缺失发货能力仍能发货")
	}
	delete(actor.Grants, "order:read")
	own.SourceType = "manual"
	if access(actor, own) == nil {
		t.Fatal("归属检查替代了能力检查")
	}
}
