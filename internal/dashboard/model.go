package dashboard

import "time"

// Query 持有仓库条件与库存概览页码，零仓库表示全部。
type Query struct {
	WarehouseID    uint64
	Page, PageSize int
}

// Overview 是同一只读快照下的授权业务概览，无权限区块不返回。
type Overview struct {
	GeneratedAt string     `json:"generated_at"`
	Timezone    string     `json:"timezone"`
	TodayFrom   string     `json:"today_from"`
	TodayTo     string     `json:"today_to"`
	Orders      *Orders    `json:"orders,omitempty"`
	Imports     *Imports   `json:"imports,omitempty"`
	Inventory   *Inventory `json:"inventory,omitempty"`
}

// Orders 使用单数订单而非明细数，Scope 表达查询数据范围。
type Orders struct {
	Scope    string         `json:"scope"`
	Today    int64          `json:"today"`
	First    int64          `json:"first"`
	Continue int64          `json:"continue"`
	Items    []PendingOrder `json:"items"`
}

// PendingOrder 不包含收件资料，仅提供最早待发货摘要。
type PendingOrder struct {
	ID        uint64    `json:"id"`
	Number    string    `json:"number"`
	Warehouse string    `json:"warehouse"`
	Source    string    `json:"source"`
	Remaining int64     `json:"remaining"`
	Shipped   int64     `json:"shipped"`
	CreatedAt time.Time `json:"created_at"`
}

// Imports 以任务项计数，未知解析仓库仅在全部仓库范围可见。
type Imports struct {
	Blocked int64       `json:"blocked"`
	Failed  int64       `json:"failed"`
	Items   []Exception `json:"items"`
}

// Exception 按任务项创建时间排序，不将该时间冒充异常发生时间。
type Exception struct {
	ID        uint64    `json:"id"`
	Number    string    `json:"number"`
	Store     string    `json:"store"`
	Status    string    `json:"status"`
	Code      string    `json:"code"`
	Category  string    `json:"category"`
	Message   string    `json:"message"`
	CreatedAt time.Time `json:"created_at"`
}

// Inventory 保存完整筛选范围的总量及独立仓库分页，不以当前页替代总体。
type Inventory struct {
	Records   int64       `json:"records"`
	OnHand    int64       `json:"on_hand"`
	Reserved  int64       `json:"reserved"`
	Available int64       `json:"available"`
	Total     int64       `json:"total"`
	Page      int         `json:"page"`
	PageSize  int         `json:"page_size"`
	Items     []Warehouse `json:"items"`
}

// Warehouse 汇总停用及启用仓库的实际库存，数量单位为件。
type Warehouse struct {
	ID        uint64 `json:"id"`
	Name      string `json:"name"`
	Status    string `json:"status"`
	Records   int64  `json:"records"`
	OnHand    int64  `json:"on_hand"`
	Reserved  int64  `json:"reserved"`
	Available int64  `json:"available"`
}
