package access

// RoleSummary 是认证和用户列表使用的角色摘要，不包含授予能力。
type RoleSummary struct {
	ID   uint64 `json:"id"`
	Code string `json:"code"`
	Name string `json:"name"`
}

// Menu 是服务端维护的导航节点；仅页面关联稳定路由标识，路径与组件由前端注册表决定。
type Menu struct {
	ID        uint64  `json:"id"`
	ParentID  *uint64 `json:"parent_id"`
	Code      string  `json:"code"`
	Type      string  `json:"type"`
	NameZH    string  `json:"name_zh"`
	NameEN    string  `json:"name_en"`
	IconKey   string  `json:"icon_key"`
	RouteID   string  `json:"route_id"`
	Sort      int     `json:"sort"`
	Status    string  `json:"status"`
	Version   uint64  `json:"version"`
	Protected bool    `json:"protected"`
	Children  []Menu  `json:"children"`
}

// Snapshot 是同一只读事务内生成的授权与导航快照。
type Snapshot struct {
	SuperAdmin         bool     `json:"is_super_admin"` // SuperAdmin 控制不可委托的授权管理入口。
	AccessRevision     uint64   `json:"access_revision"`
	NavigationRevision uint64   `json:"navigation_revision"`
	Permissions        []string `json:"permissions"`
	DataScopes         Grants   `json:"data_scopes"`
	RouteIDs           []string `json:"route_ids"`
	Navigation         []Menu   `json:"navigation"`
}

// RoutePermissions 将已知页面映射到读取权限；首页始终开放给已登录用户。
var RoutePermissions = map[string]string{"home": "", "products": "product:read", "inventory": "inventory:read", "warehouses": "warehouse:read", "orders": "order:read", "channels": "channel:read", "imports": "import:read", "dictionaries": "dictionary:read", "users": "user:read", "roles": "role:read", "menus": "menu:read"}

// IconKeys 仅允许前端内置图标键，不接收任意图标组件路径。
var IconKeys = map[string]bool{"": true, "home": true, "product": true, "stock": true, "warehouse": true, "order": true, "channel": true, "import": true, "dictionary": true, "user": true, "role": true, "menu": true}
