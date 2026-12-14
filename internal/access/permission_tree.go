package access

// PermissionNode 将导航层级和能力树组合用于角色授权，父节点仅用于聚合操作。
type PermissionNode struct {
	Key        string           `json:"key"`
	NameZH     string           `json:"name_zh"`
	NameEN     string           `json:"name_en"`
	Permission string           `json:"permission"`
	Scoped     bool             `json:"scoped"`
	Children   []PermissionNode `json:"children"`
}

// PermissionTree 包含停用菜单下的能力，避免导航隐藏导致已有授权无法撤销。
func PermissionTree(menus []Menu) []PermissionNode {
	var build func(*uint64) []PermissionNode
	build = func(parent *uint64) []PermissionNode {
		out := []PermissionNode{}
		for _, m := range menus {
			if (parent == nil) != (m.ParentID == nil) || (parent != nil && *parent != *m.ParentID) {
				continue
			}
			node := PermissionNode{Key: "menu:" + m.Code, NameZH: m.NameZH, NameEN: m.NameEN, Children: []PermissionNode{}}
			if m.Type == "page" {
				for _, p := range Catalog {
					if p.RouteID == m.RouteID {
						node.Children = append(node.Children, PermissionNode{Key: p.Code, NameZH: p.Name, NameEN: p.Code, Permission: p.Code, Scoped: p.Scoped, Children: []PermissionNode{}})
					}
				}
			} else {
				node.Children = build(&m.ID)
			}
			if len(node.Children) > 0 {
				out = append(out, node)
			}
		}
		return out
	}
	return build(nil)
}
