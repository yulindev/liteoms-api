package access_test

import (
	"context"
	"github.com/yulindev/liteoms-api/internal/access"
	"github.com/yulindev/liteoms-api/internal/testutil"
	"testing"
)

// TestAuthorizationMutations 使用真实隔离库验证范围合并、幂等、版本、撤权和受保护身份。
func TestAuthorizationMutations(t *testing.T) {
	db := testutil.Database(t)
	ctx := context.Background()
	service := access.Service{DB: db}
	super := access.Operator{ID: 1}
	role, err := service.SaveRole(ctx, super, 0, access.RoleInput{Change: access.Change{RequestID: "role-create"}, Code: "query-all", Name: "全量查询"})
	if err != nil {
		t.Fatal(err)
	}
	grantInput := access.PermissionInput{Change: access.Change{RequestID: "role-grant", Version: 1}, Permissions: []access.Grant{{Code: "order:read", Scope: "all"}, {Code: "user:read"}, {Code: "role:write"}}}
	granted, err := service.ReplacePermissions(ctx, super, role.ID, grantInput)
	if err != nil {
		t.Fatal(err)
	}
	assigned, err := service.ReplaceUserRoles(ctx, super, 2, access.RolesInput{Change: access.Change{RequestID: "user-roles", Version: 1}, RoleIDs: []uint64{1, role.ID}})
	if err != nil {
		t.Fatal(err)
	}
	grants, err := access.LoadGrants(ctx, db, 2, false)
	if err != nil {
		t.Fatal(err)
	}
	if !grants.All("order:read") || grants.All("order:cancel") || !grants.Can("order:create") {
		t.Fatal("授权并集跨能力扩大范围")
	}
	if _, err = service.ReplacePermissions(ctx, access.Operator{ID: 2}, role.ID, access.PermissionInput{Change: access.Change{RequestID: "escalate", Version: granted.Version}, Permissions: []access.Grant{{Code: "order:ship"}}}); err == nil {
		t.Fatal("普通角色写权限能够自行授权")
	}
	replay, err := service.ReplaceUserRoles(ctx, super, 2, access.RolesInput{Change: access.Change{RequestID: "user-roles", Version: 1}, RoleIDs: []uint64{1, role.ID}})
	if err != nil || replay != assigned {
		t.Fatal("相同请求未重放", err)
	}
	if _, err = service.ReplaceUserRoles(ctx, super, 2, access.RolesInput{Change: access.Change{RequestID: "user-roles", Version: 1}, RoleIDs: []uint64{1}}); err == nil {
		t.Fatal("相同幂等键不同请求未冲突")
	}
	if _, err = service.SetStatus(ctx, super, "role", role.ID, access.StatusInput{Change: access.Change{RequestID: "role-disable", Version: granted.Version}, Status: "inactive"}); err != nil {
		t.Fatal(err)
	}
	grants, err = access.LoadGrants(ctx, db, 2, false)
	if err != nil || grants.All("order:read") || grants.Can("user:read") {
		t.Fatal("停用角色能力未立即剔除", err)
	}
	if _, err = service.SetStatus(ctx, super, "user", 1, access.StatusInput{Change: access.Change{RequestID: "disable-super", Version: 1}, Status: "disabled"}); err == nil {
		t.Fatal("受保护超级管理员被停用")
	}
	var audit, requests int
	if err = db.QueryRow("SELECT COUNT(*) FROM access_audit_logs").Scan(&audit); err != nil {
		t.Fatal(err)
	}
	if err = db.QueryRow("SELECT COUNT(*) FROM access_requests").Scan(&requests); err != nil {
		t.Fatal(err)
	}
	if audit != 4 || requests != 4 {
		t.Fatalf("失败或重放重复审计：%d %d", audit, requests)
	}
}

// TestMenuVersionAndPasswordReplay 验证移动子树、冲突版本以及秘密字段安全重放。
func TestMenuVersionAndPasswordReplay(t *testing.T) {
	db := testutil.Database(t)
	ctx := context.Background()
	s := access.Service{DB: db}
	op := access.Operator{ID: 1}
	menus, err := access.LoadMenus(ctx, db)
	if err != nil {
		t.Fatal(err)
	}
	var root, orders access.Menu
	for _, m := range menus {
		if m.Code == "module-orders" {
			root = m
		}
		if m.RouteID == "orders" {
			orders = m
		}
	}
	dir, err := s.SaveMenu(ctx, op, 0, access.MenuInput{Change: access.Change{RequestID: "directory-create"}, ParentID: &root.ID, Code: "nested", Type: "directory", NameZH: "履约", NameEN: "Fulfillment"})
	if err != nil {
		t.Fatal(err)
	}
	input := access.MenuInput{Change: access.Change{RequestID: "move-orders", Version: orders.Version}, ParentID: &dir.ID, Code: orders.Code, Type: orders.Type, NameZH: orders.NameZH, NameEN: orders.NameEN, IconKey: orders.IconKey, RouteID: orders.RouteID, Sort: orders.Sort}
	if _, err = s.SaveMenu(ctx, op, orders.ID, input); err != nil {
		t.Fatal(err)
	}
	input.RequestID = "stale-move"
	if _, err = s.SaveMenu(ctx, op, orders.ID, input); err == nil {
		t.Fatal("过期移动未冲突")
	}
	snapshot, err := access.LoadSnapshot(ctx, db, 2)
	if err != nil {
		t.Fatal(err)
	}
	if len(snapshot.RouteIDs) != 2 || snapshot.NavigationRevision != 3 {
		t.Fatalf("导航修订或裁剪错误 %+v", snapshot)
	}
	password := access.PasswordInput{Change: access.Change{RequestID: "reset-password", Version: 1}, Password: "test-password-strong"}
	result, err := s.ResetPassword(ctx, op, 2, password)
	if err != nil {
		t.Fatal(err)
	}
	replay, err := s.ResetPassword(ctx, op, 2, password)
	if err != nil || result != replay {
		t.Fatal("秘密请求未正确重放", err)
	}
	password.Password = "different-password"
	if _, err = s.ResetPassword(ctx, op, 2, password); err == nil {
		t.Fatal("同键不同密码未冲突")
	}
	var leaked int
	if err = db.QueryRow("SELECT COUNT(*) FROM access_audit_logs WHERE CAST(after_body AS CHAR) LIKE '%test-password%'").Scan(&leaked); err != nil || leaked != 0 {
		t.Fatal("秘密字段泄露到审计", err)
	}
}
