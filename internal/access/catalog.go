// Package access 定义权限目录、授权快照和菜单结构，不依赖 HTTP 会话。
package access

// Permission 是代码维护的能力定义；Scope 表示是否需要按该能力单独授权数据范围。
type Permission struct {
	Code    string `json:"code"`
	Name    string `json:"name"`
	RouteID string `json:"route_id"`
	Scoped  bool   `json:"scoped"`
}

// Catalog 是唯一权限目录，数据库只保存授权关系，不能创建任意能力代码。
var Catalog = []Permission{
	{"product:read", "查询商品", "products", false}, {"product:create", "创建商品", "products", false}, {"product:update", "编辑商品", "products", false}, {"product:status", "商品状态", "products", false},
	{"sku:read", "查询规格", "products", false}, {"sku:write", "维护规格", "products", false},
	{"warehouse:read", "查询仓库", "warehouses", false}, {"warehouse:write", "维护仓库", "warehouses", false}, {"warehouse:status", "仓库状态", "warehouses", false}, {"warehouse:default", "设置默认仓库", "warehouses", false},
	{"inventory:read", "查询库存", "inventory", false}, {"inventory:admit", "商品入仓", "inventory", false}, {"inventory:receipt", "补货", "inventory", false}, {"inventory:adjust", "盘点调整", "inventory", false},
	{"order:read", "查询订单", "orders", true}, {"order:create", "创建订单", "orders", false}, {"order:cancel", "取消订单", "orders", true}, {"order:ship", "出库发货", "orders", false},
	{"channel:read", "查询渠道", "channels", false}, {"channel:store-write", "维护店铺", "channels", false}, {"channel:mapping-write", "维护映射", "channels", false},
	{"import:read", "查询导入任务", "imports", false}, {"import:submit", "提交导入", "imports", false}, {"import:retry", "重试导入", "imports", false}, {"import:reparse", "重新解析", "imports", false},
	{"dictionary:read", "查询字典管理", "dictionaries", false}, {"dictionary:write", "维护字典", "dictionaries", false}, {"dictionary:status", "字典状态", "dictionaries", false},
	{"user:read", "查询用户", "users", false}, {"user:create", "创建用户", "users", false}, {"user:update", "编辑用户", "users", false}, {"user:status", "用户状态", "users", false}, {"user:delete", "删除用户", "users", false}, {"user:reset-password", "重置密码", "users", false},
	{"role:read", "查询角色", "roles", false}, {"role:write", "维护角色", "roles", false}, {"role:status", "角色状态", "roles", false},
	{"menu:read", "查询菜单", "menus", false}, {"menu:write", "维护菜单", "menus", false}, {"menu:status", "菜单状态", "menus", false},
}

// Grant 是单一能力的授权范围；普通能力的 Scope 必须为空。
type Grant struct {
	Code  string `json:"code"`
	Scope string `json:"scope"`
}

// Grants 按能力合并多个角色；同一能力的 all 覆盖 own，绝不跨能力合并范围。
type Grants map[string]string

// Can 判断是否存在能力，空范围也代表有效的非范围权限。
func (g Grants) Can(code string) bool { _, ok := g[code]; return ok }

// All 判断当前能力是否被授权全部数据。
func (g Grants) All(code string) bool { return g.Can(code) && g[code] == "all" }

// Merge 合并同一个能力的范围。
func (g Grants) Merge(code, scope string) {
	if prior, ok := g[code]; !ok || prior != "all" {
		g[code] = scope
	}
}

// Definition 查找已登记能力。
func Definition(code string) (Permission, bool) {
	for _, p := range Catalog {
		if p.Code == code {
			return p, true
		}
	}
	return Permission{}, false
}

// ValidGrant 拒绝未知能力以及不匹配的范围。
func ValidGrant(g Grant) bool {
	p, ok := Definition(g.Code)
	return ok && ((!p.Scoped && g.Scope == "") || (p.Scoped && (g.Scope == "own" || g.Scope == "all")))
}
