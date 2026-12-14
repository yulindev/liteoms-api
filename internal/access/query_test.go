package access_test

import (
	"context"
	"database/sql"
	"errors"
	"testing"

	"github.com/yulindev/liteoms-api/internal/access"
	"github.com/yulindev/liteoms-api/internal/apiutil"
	"github.com/yulindev/liteoms-api/internal/testutil"
)

// TestManagementQueryValidation 验证无需数据库即可拒绝非法分页和筛选状态。
func TestManagementQueryValidation(t *testing.T) {
	service := access.Service{} // service 无连接池，非法输入应在访问数据库之前返回。
	cases := []access.ListQuery{
		{Page: 0, PageSize: 20}, {Page: 100001, PageSize: 20},
		{Page: 1, PageSize: 0}, {Page: 1, PageSize: 101},
		{Page: 1, PageSize: 20, Status: "deleted"},
	} // cases 覆盖两个管理列表共有的输入边界。
	for _, query := range cases {
		if _, err := service.ListRoles(context.Background(), query); !errors.Is(err, apiutil.Invalid) {
			t.Fatalf("角色查询未拒绝非法条件：%+v %v", query, err)
		}
		if _, err := service.ListUsers(context.Background(), query); !errors.Is(err, apiutil.Invalid) {
			t.Fatalf("用户查询未拒绝非法条件：%+v %v", query, err)
		}
	}
}

// TestManagementQueries 使用真实隔离库验证筛选、分页、角色集合和不存在资源。
func TestManagementQueries(t *testing.T) {
	db := testutil.Database(t) // db 仅包含本测试夹具，不操作演示库。
	service := access.Service{DB: db}
	ctx := context.Background()
	query := access.ListQuery{Page: 1, PageSize: 1}
	roles, err := service.ListRoles(ctx, query)
	if err != nil || len(roles.Items) != 1 || roles.Total < 1 || roles.Page != 1 || roles.PageSize != 1 {
		t.Fatalf("角色分页错误：%+v %v", roles, err)
	}
	role, err := service.GetRole(ctx, roles.Items[0].ID)
	if err != nil || role != roles.Items[0] {
		t.Fatalf("角色详情与列表不一致：%+v %v", role, err)
	}
	permissions, err := service.GetRolePermissions(ctx, role.ID)
	if err != nil || permissions.Version != role.Version || len(permissions.Permissions) == 0 {
		t.Fatalf("角色授权快照错误：%+v %v", permissions, err)
	}
	query.Keyword, query.Status = role.Code, "active"
	filtered, err := service.ListRoles(ctx, query)
	if err != nil || len(filtered.Items) != 1 || filtered.Items[0].ID != role.ID {
		t.Fatalf("角色筛选错误：%+v %v", filtered, err)
	}
	query = access.ListQuery{Page: 1, PageSize: 1, RoleID: 1, Status: "active"}
	users, err := service.ListUsers(ctx, query)
	if err != nil || users.Total != 2 || len(users.Items) != 1 || users.Items[0].ID != 2 || len(users.Items[0].Roles) != 1 {
		t.Fatalf("角色成员分页错误：%+v %v", users, err)
	}
	user, err := service.GetUser(ctx, 2)
	if err != nil || user.Username != users.Items[0].Username || len(user.Roles) != 1 || user.Roles[0].ID != 1 {
		t.Fatalf("用户详情错误：%+v %v", user, err)
	}
	query.Page = 2
	users, err = service.ListUsers(ctx, query)
	if err != nil || users.Total != 2 || len(users.Items) != 1 || users.Items[0].ID != 3 {
		t.Fatalf("第二页成员错误：%+v %v", users, err)
	}
	query.Keyword = "不存在的用户"
	users, err = service.ListUsers(ctx, query)
	if err != nil || users.Items == nil || len(users.Items) != 0 || users.Total != 0 {
		t.Fatalf("空列表协议错误：%+v %v", users, err)
	}
	if _, err = db.ExecContext(ctx, "UPDATE users SET status='deleted' WHERE id=3"); err != nil {
		t.Fatal(err)
	}
	if _, err = service.GetUser(ctx, 3); !errors.Is(err, sql.ErrNoRows) {
		t.Fatalf("删除账号仍可读取：%v", err)
	}
	if _, err = service.GetRole(ctx, 999999); !errors.Is(err, sql.ErrNoRows) {
		t.Fatalf("缺失角色错误不正确：%v", err)
	}
	if _, err = service.GetRolePermissions(ctx, 999999); !errors.Is(err, sql.ErrNoRows) {
		t.Fatalf("缺失角色授权错误不正确：%v", err)
	}
}
