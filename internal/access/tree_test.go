package access

import "testing"

// TestScopesStayWithPermission 防止查询的全部范围错误扩大取消范围。
func TestScopesStayWithPermission(t *testing.T) {
	g := Grants{}
	g.Merge("order:read", "all")
	g.Merge("order:cancel", "own")
	g.Merge("order:read", "own")
	if !g.All("order:read") || g.All("order:cancel") || g.Can("order:ship") {
		t.Fatal("权限范围合并错误")
	}
	for _, grant := range []Grant{{"order:read", ""}, {"order:ship", "all"}, {"unknown", ""}} {
		if ValidGrant(grant) {
			t.Fatalf("接受无效授权 %+v", grant)
		}
	}
}

// TestTreeMoves 验证递归结构的循环、深度、页面叶子及路由唯一性。
func TestTreeMoves(t *testing.T) {
	root, dir := uint64(1), uint64(2)
	base := []Menu{{ID: 1, Code: "module", Type: "module", NameZH: "根", NameEN: "Root", Status: "active"}, {ID: 2, ParentID: &root, Code: "directory", Type: "directory", NameZH: "目录", NameEN: "Directory", Status: "active"}, {ID: 3, ParentID: &dir, Code: "page", Type: "page", RouteID: "orders", NameZH: "订单", NameEN: "Orders", Status: "active"}}
	if err := ValidateTree(base, 8); err != nil {
		t.Fatal(err)
	}
	if ValidateTree(base, 2) == nil {
		t.Fatal("未限制子树深度")
	}
	cycle := append([]Menu(nil), base...)
	cycle[1].ParentID = &dir
	if ValidateTree(cycle, 8) == nil {
		t.Fatal("未拒绝循环")
	}
	duplicate := append(append([]Menu(nil), base...), Menu{ID: 4, ParentID: &root, Code: "another", Type: "page", RouteID: "orders", NameZH: "重复", NameEN: "Duplicate", Status: "active"})
	if ValidateTree(duplicate, 8) == nil {
		t.Fatal("未拒绝重复路由")
	}
	tree, routes := Navigation(base, Grants{})
	if len(tree) != 0 || len(routes) != 0 {
		t.Fatal("未授权空模块未裁剪")
	}
	tree, routes = Navigation(base, Grants{"order:read": "own"})
	if len(tree) != 1 || len(routes) != 1 {
		t.Fatal("授权导航不完整")
	}
}
