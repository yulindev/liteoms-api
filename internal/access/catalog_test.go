package access

import (
	"context"
	"github.com/yulindev/liteoms-api/internal/apiutil"
	"os"
	"strings"
	"testing"
)

// TestCatalogMigration 验证代码能力目录与身份与权限初始迁移种子一致，避免可选能力无法授权。
func TestCatalogMigration(t *testing.T) {
	data, err := os.ReadFile("../../migrations/000002_identity_access.up.sql")
	if err != nil {
		t.Fatal(err)
	}
	seen := map[string]bool{}
	for _, p := range Catalog {
		if seen[p.Code] {
			t.Fatalf("能力代码重复：%s", p.Code)
		}
		seen[p.Code] = true
		if _, ok := RoutePermissions[p.RouteID]; !ok {
			t.Fatalf("能力关联未知页面：%s", p.Code)
		}
		if !strings.Contains(string(data), "('"+p.Code+"','"+p.Name+"','"+p.RouteID+"',") {
			t.Fatalf("迁移缺少能力：%s", p.Code)
		}
	}
}

// TestMissingCollections 不允许缺省或 null 集合被解释为清空全部授权。
func TestMissingCollections(t *testing.T) {
	s := Service{}
	if _, err := s.ReplacePermissions(context.Background(), Operator{ID: 1}, 1, PermissionInput{}); err != apiutil.Invalid {
		t.Fatal("缺省能力集合未拒绝", err)
	}
	if _, err := s.ReplaceUserRoles(context.Background(), Operator{ID: 1}, 2, RolesInput{}); err != apiutil.Invalid {
		t.Fatal("缺省角色集合未拒绝", err)
	}
}
