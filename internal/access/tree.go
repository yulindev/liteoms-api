package access

import "fmt"

// ValidateTree 校验整棵树，包括移动子树后的深度；maxDepth 来自服务配置，默认八层。
func ValidateTree(menus []Menu, maxDepth int) error {
	if maxDepth < 1 {
		return fmt.Errorf("菜单最大层级无效")
	}
	// 节点、路由和编码索引使父子验证与顺序无关。
	nodes := map[uint64]Menu{}
	routes := map[string]bool{}
	codes := map[string]bool{}
	for _, m := range menus {
		if m.ID == 0 || nodes[m.ID].ID != 0 || m.Code == "" || codes[m.Code] || !IconKeys[m.IconKey] || m.NameZH == "" || m.NameEN == "" || (m.Status != "active" && m.Status != "inactive") {
			return fmt.Errorf("菜单字段无效或重复")
		}
		if m.Type != "module" && m.Type != "directory" && m.Type != "page" {
			return fmt.Errorf("菜单类型无效")
		}
		if m.Type == "page" {
			if _, ok := RoutePermissions[m.RouteID]; !ok || routes[m.RouteID] {
				return fmt.Errorf("页面标识无效或重复")
			}
			routes[m.RouteID] = true
		} else if m.RouteID != "" {
			return fmt.Errorf("只有页面允许关联路由")
		}
		nodes[m.ID] = m
		codes[m.Code] = true
	}
	for _, m := range menus {
		seen := map[uint64]bool{}
		current := m
		depth := 1
		if (m.Type == "module") != (m.ParentID == nil) {
			return fmt.Errorf("模块必须位于根层，其他节点必须位于模块内")
		}
		for current.ParentID != nil {
			if seen[current.ID] {
				return fmt.Errorf("菜单不能形成循环")
			}
			seen[current.ID] = true
			parent, ok := nodes[*current.ParentID]
			if !ok || parent.Type == "page" {
				return fmt.Errorf("父节点不存在或页面不能拥有子节点")
			}
			depth++
			if depth > maxDepth {
				return fmt.Errorf("菜单超过最大层级 %d", maxDepth)
			}
			current = parent
		}
	}
	return nil
}

// Navigation 自底向上裁剪停用和未授权页面；父级仅聚合，不产生任何权限。
func Navigation(menus []Menu, grants Grants) ([]Menu, []string) {
	routes := []string{}
	var children func(*uint64) []Menu
	children = func(parent *uint64) []Menu {
		out := []Menu{}
		for _, m := range menus {
			if m.Status != "active" || (parent == nil) != (m.ParentID == nil) || (parent != nil && *parent != *m.ParentID) {
				continue
			}
			m.Children = []Menu{}
			if m.Type == "page" {
				permission, ok := RoutePermissions[m.RouteID]
				if !ok || (permission != "" && !grants.Can(permission)) {
					continue
				}
				routes = append(routes, m.RouteID)
			} else {
				m.Children = children(&m.ID)
				if len(m.Children) == 0 {
					continue
				}
			}
			out = append(out, m)
		}
		return out
	}
	return children(nil), routes
}
