package inventory

import "time"

// pageQuery 保存页码及每页数量；Page 从 1 开始，PageSize 为单页上限内的条数。
type pageQuery struct{ Page, PageSize int }

// stockQuery 保存库存筛选及分页；Name 为商品名称，SKUCode 为规格编号，均按字面关键词匹配。
type stockQuery struct {
	pageQuery
	Name, SKUCode string
	WarehouseID   uint64 // WarehouseID 为可选仓库筛选。
}

// stockItem 为库存查询结果；数量单位为件，Available 由服务层计算。
type stockItem struct {
	Price         int64  `json:"price"` // Price 为当前 SKU 单价，单位为分。
	InventoryID   uint64 `json:"id"`
	SKUID         uint64 `json:"sku_id"`
	WarehouseID   uint64 `json:"warehouse_id"`
	WarehouseName string `json:"warehouse_name"`
	SKUName       string `json:"sku_name"`     // InventoryID 用于选择要操作的库存资源。
	SKUCode       string `json:"sku_code"`     // SKUCode 为可读的规格编号。
	ProductName   string `json:"product_name"` // ProductName 为所属商品名称。
	OnHand        int64  `json:"on_hand"`      // OnHand 为实际在库件数。
	Reserved      int64  `json:"reserved"`     // Reserved 为预留件数，由订单事务维护。
	Available     int64  `json:"available"`    // Available=OnHand-Reserved，不单独存储。
	Version       uint64 `json:"version"`      // Version 为盘点提交所需的并发版本。
}

// movementItem 为库存流水；CreatedAt 使用 UTC。
// ID 标识流水本身；Type 区分补货或盘点；OperatorID 来自可信身份。
// QuantityChange=AfterOnHand-BeforeOnHand，正数表示增加，负数表示减少。
// Reason 保留原因原文，流水只追加；商品信息后续修改不会改写这些数量事实。
type movementItem struct {
	ID                  uint64    `json:"id"`
	Type                string    `json:"type"`
	QuantityChange      int64     `json:"quantity_change"`
	BeforeOnHand        int64     `json:"before_on_hand"`
	AfterOnHand         int64     `json:"after_on_hand"`
	OperatorID          uint64    `json:"operator_id"`
	Reason              string    `json:"reason"`
	ReasonCode          string    `json:"reason_code"`
	ReasonLabelSnapshot string    `json:"reason_label_snapshot"`
	CreatedAt           time.Time `json:"created_at"`
}

// queryPage 为统一分页结果，Items 空时输出数组。
// Total 是所有匹配记录数，不是本页长度；Page 和 PageSize 回显已验证的请求分页。
type queryPage[T any] struct {
	Items    []T   `json:"items"`
	Total    int64 `json:"total"`
	Page     int   `json:"page"`
	PageSize int   `json:"page_size"`
}
