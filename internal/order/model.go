// Package order 提供数量驱动的订单创建、取消和发货，共同事务由应用用例持有。
package order

import (
	"github.com/yulindev/liteoms-api/internal/apiutil"
	"github.com/yulindev/liteoms-api/internal/identity"
	"sort"
)

// 数量、单价、总额边界分别为行数、件数、分和 JS 安全整数。
const (
	MaxLines          = 50
	MaxQuantity int64 = 100000
	MaxPrice    int64 = 100000000000
	MaxAmount   int64 = 9007199254740991
)

// Recipient 为不可变收货快照，电话和邮编按字符串保存以保留前导零。
type Recipient struct {
	Name        string `json:"name"`
	Phone       string `json:"phone"`
	Province    string `json:"province"`
	City        string `json:"city"`
	District    string `json:"district"`
	AddressLine string `json:"address_line"`
	PostalCode  string `json:"postal_code"`
}

// Validate 对快照做完整长度、必填、UTF-8 和电话字符校验，不限定单一国家手机号。
func (r Recipient) Validate() error {
	if !apiutil.Text(r.Name, 100, true) || !apiutil.Text(r.Phone, 40, true) || !apiutil.Text(r.AddressLine, 500, true) || !apiutil.Text(r.Province, 100, false) || !apiutil.Text(r.City, 100, false) || !apiutil.Text(r.District, 100, false) || !apiutil.Text(r.PostalCode, 20, false) {
		return apiutil.Invalid
	}
	digits := 0
	for _, ch := range r.Phone {
		if ch >= '0' && ch <= '9' {
			digits++
			continue
		}
		if ch != '+' && ch != '-' && ch != ' ' && ch != '(' && ch != ')' {
			return apiutil.Invalid
		}
	}
	if digits < 3 {
		return apiutil.Invalid
	}
	return nil
}

// LineInput 为手工创建输入，不允许客户端指定价格。
type LineInput struct {
	SKUID    uint64 `json:"sku_id"`
	Quantity int64  `json:"quantity"`
}

// CreateInput 是固定手工创建协议的业务字段；可选文本缺省统一为空字符串。
type CreateInput struct {
	RequestID         string      `json:"request_id"`
	WarehouseID       uint64      `json:"warehouse_id"`
	CustomerReference string      `json:"customer_reference"`
	Remark            string      `json:"remark"`
	Recipient         Recipient   `json:"recipient"`
	Items             []LineInput `json:"items"`
}

// FulfillmentLine 按订单明细选择本次数量，不能使用 SKU ID 代替订单明细 ID。
type FulfillmentLine struct {
	OrderItemID uint64 `json:"order_item_id"`
	Quantity    int64  `json:"quantity"`
}

// FulfillmentInput 固定取消/发货协议，指针版本区分未传与合法零版本。
type FulfillmentInput struct {
	RequestID       string            `json:"request_id"`
	ExpectedVersion *uint64           `json:"expected_order_version"`
	Items           []FulfillmentLine `json:"items"`
	Reason          string            `json:"reason"`
	ReasonCode      string            `json:"reason_code,omitempty"` // 原因分类，取消必填；空值不参与发货原有摘要表示。
	CarrierName     string            `json:"carrier_name"`
	TrackingNo      string            `json:"tracking_no"`
	Remark          string            `json:"remark"`
}

// PlanLine 是内部规范化输入，渠道提供已校验的成交价格，手工价格由目录读取。
type PlanLine struct {
	SKUID    uint64 `json:"sku_id"`
	Quantity int64  `json:"quantity"`
	Price    *int64 `json:"price"`
}

// CreatePlan 是手工和渠道共同使用的内部创建计划，绝不直接绑定 HTTP 正文。
type CreatePlan struct {
	Source            string     `json:"source"`
	WarehouseID       uint64     `json:"warehouse_id"`
	CustomerReference string     `json:"customer_reference"`
	Remark            string     `json:"remark"`
	Recipient         Recipient  `json:"recipient"`
	Items             []PlanLine `json:"items"`
}

// Normalize 校验并返回排序后的副本；价格来源与订单来源严格绑定。
func (p CreatePlan) Normalize() (CreatePlan, error) {
	if p.Source != "manual" && p.Source != "channel" {
		return p, apiutil.Invalid
	}
	if p.WarehouseID == 0 || p.WarehouseID > 9007199254740991 || !apiutil.Text(p.CustomerReference, 200, false) || !apiutil.Text(p.Remark, 1000, false) || len(p.Items) < 1 || len(p.Items) > MaxLines {
		return p, apiutil.Invalid
	}
	if err := p.Recipient.Validate(); err != nil {
		return p, err
	}
	p.Items = append([]PlanLine(nil), p.Items...)
	sort.Slice(p.Items, func(i, j int) bool { return p.Items[i].SKUID < p.Items[j].SKUID })
	for i, line := range p.Items {
		if line.SKUID == 0 || line.SKUID > 9007199254740991 || line.Quantity < 1 || line.Quantity > MaxQuantity || (i > 0 && p.Items[i-1].SKUID == line.SKUID) {
			return p, apiutil.Invalid
		}
		if p.Source == "manual" && line.Price != nil {
			return p, apiutil.Invalid
		}
		if p.Source == "channel" && (line.Price == nil || *line.Price < 0 || *line.Price > MaxPrice) {
			return p, apiutil.Invalid
		}
	}
	return p, nil
}

// normalizeCreate 统一摘要中的明细顺序，不修改页面传入的原切片。
func normalizeCreate(v CreateInput) (CreateInput, error) {
	if !apiutil.RequestPattern.MatchString(v.RequestID) {
		return v, apiutil.Invalid
	}
	plan := CreatePlan{Source: "manual", WarehouseID: v.WarehouseID, CustomerReference: v.CustomerReference, Remark: v.Remark, Recipient: v.Recipient}
	for _, line := range v.Items {
		plan.Items = append(plan.Items, PlanLine{SKUID: line.SKUID, Quantity: line.Quantity})
	}
	plan, err := plan.Normalize()
	if err != nil {
		return v, err
	}
	v.Items = make([]LineInput, len(plan.Items))
	for i, line := range plan.Items {
		v.Items[i] = LineInput{line.SKUID, line.Quantity}
	}
	return v, nil
}

// normalizeFulfillment 按明细排序并验证操作专属字段，空文本与缺省文本语义一致。
func normalizeFulfillment(v FulfillmentInput, kind string) (FulfillmentInput, error) {
	if !apiutil.RequestPattern.MatchString(v.RequestID) || v.ExpectedVersion == nil || *v.ExpectedVersion > 9007199254740991 || len(v.Items) < 1 || len(v.Items) > MaxLines || !apiutil.Text(v.Reason, 1000, false) || !apiutil.Text(v.CarrierName, 100, false) || !apiutil.Text(v.TrackingNo, 100, false) || !apiutil.Text(v.Remark, 1000, false) {
		return v, apiutil.Invalid
	}
	if kind == "cancel" {
		if !apiutil.Text(v.ReasonCode, 64, true) || !apiutil.Text(v.Reason, 1000, true) || v.CarrierName != "" || v.TrackingNo != "" || v.Remark != "" {
			return v, apiutil.Invalid
		}
	} else if kind != "ship" || v.Reason != "" || v.ReasonCode != "" {
		return v, apiutil.Invalid
	}
	v.Items = append([]FulfillmentLine(nil), v.Items...)
	sort.Slice(v.Items, func(i, j int) bool { return v.Items[i].OrderItemID < v.Items[j].OrderItemID })
	for i, line := range v.Items {
		if line.OrderItemID == 0 || line.OrderItemID > 9007199254740991 || line.Quantity < 1 || line.Quantity > MaxQuantity || (i > 0 && v.Items[i-1].OrderItemID == line.OrderItemID) {
			return v, apiutil.Invalid
		}
	}
	return v, nil
}

// Summary 仅返回订单摘要和数量/金额进度，不泄露收货正文。
type Summary struct {
	ID                   uint64  `json:"id"`
	OrderNo              string  `json:"order_no"`
	SourceType           string  `json:"source_type"`
	WarehouseID          uint64  `json:"warehouse_id"`
	WarehouseName        string  `json:"warehouse_name"`
	CreatedBy            *uint64 `json:"created_by"`
	CustomerReference    string  `json:"customer_reference"`
	Remark               string  `json:"remark"`
	Currency             string  `json:"currency"`
	TotalAmount          int64   `json:"total_amount"`
	Lifecycle            string  `json:"lifecycle"`
	Version              uint64  `json:"version"`
	CreatedAt            string  `json:"created_at"`
	ClosedAt             *string `json:"closed_at"`
	OrderedQuantity      int64   `json:"ordered_quantity"`
	RemainingQuantity    int64   `json:"remaining_quantity"`
	CancelledQuantity    int64   `json:"cancelled_quantity"`
	ShippedQuantity      int64   `json:"shipped_quantity"`
	CancelledAmount      int64   `json:"cancelled_amount"`
	ShippedAmount        int64   `json:"shipped_amount"`
	RemainingAmount      int64   `json:"remaining_amount"`
	FulfillmentProgress  string  `json:"fulfillment_progress"`
	CancellationProgress string  `json:"cancellation_progress"`
	Outcome              string  `json:"outcome"`
}

// Item 返回快照与从预留汇总的数量事实。
type Item struct {
	ID          uint64 `json:"id"`
	SKUID       uint64 `json:"sku_id"`
	ProductName string `json:"product_name"`
	SKUName     string `json:"sku_name"`
	SKUCode     string `json:"sku_code"`
	Price       int64  `json:"price"`
	Quantity    int64  `json:"quantity"`
	Reserved    int64  `json:"remaining_reserved"`
	Released    int64  `json:"released_quantity"`
	Consumed    int64  `json:"consumed_quantity"`
}

// DocumentLine 是已完成单据的明细事实，绑定具体预留与订单明细。
type DocumentLine struct {
	OrderItemID   uint64 `json:"order_item_id"`
	ReservationID uint64 `json:"reservation_id"`
	Quantity      int64  `json:"quantity"`
	SKUCode       string `json:"sku_code"`
	SKUName       string `json:"sku_name"`
}

// Document 统一查询表示，但取消和发货在数据库与用例中分别建模。
type Document struct {
	ID                  uint64         `json:"id"`
	Number              string         `json:"number"`
	Kind                string         `json:"kind"`
	OrderID             uint64         `json:"order_id"`
	OperatorID          uint64         `json:"operator_id"`
	Reason              string         `json:"reason"`
	ReasonCode          string         `json:"reason_code"`
	ReasonLabelSnapshot string         `json:"reason_label_snapshot"`
	CarrierName         string         `json:"carrier_name"`
	TrackingNo          string         `json:"tracking_no"`
	Remark              string         `json:"remark"`
	CreatedAt           string         `json:"created_at"`
	Items               []DocumentLine `json:"items"`
}

// Event 记录可信身份和本次请求、单据来源，系统执行不伪装人工用户。
type Event struct {
	ID                  uint64  `json:"id"`
	Type                string  `json:"type"`
	ActorType           string  `json:"actor_type"`
	ActorKey            string  `json:"actor_key"`
	OperatorID          *uint64 `json:"operator_id"`
	Reason              string  `json:"reason"`
	ReasonCode          string  `json:"reason_code"`
	ReasonLabelSnapshot string  `json:"reason_label_snapshot"`
	RequestID           string  `json:"request_id"`
	ShipmentID          *uint64 `json:"shipment_id"`
	CancellationID      *uint64 `json:"cancellation_id"`
	CreatedAt           string  `json:"created_at"`
}

// Detail 使用一致性快照组合当前摘要、快照和有限历史；更多历史通过分页接口读取。
type Detail struct {
	Summary
	Recipient     Recipient  `json:"recipient"`
	Items         []Item     `json:"items"`
	Shipments     []Document `json:"shipments"`
	Cancellations []Document `json:"cancellations"`
	Events        []Event    `json:"events"`
}

// MutationResult 是首次成功响应，重试返回原单据和原订单版本，最新状态另行查询。
type MutationResult struct {
	Order    Summary   `json:"order"`
	Document *Document `json:"document"`
}

// access 在查询和写入中统一限制人工资源范围，系统只允许内部创建渠道订单。
func access(a identity.Actor, s Summary, permissions ...string) error {
	permission := "order:read"
	if len(permissions) > 0 {
		permission = permissions[0]
	}
	if !a.Can(permission) {
		return &apiutil.Error{Status: 403, Code: "forbidden", Message: "没有订单访问权限"}
	}
	if !a.Grants.All(permission) && permission != "order:ship" && (s.SourceType != "manual" || s.CreatedBy == nil || *s.CreatedBy != *a.UserID) {
		return &apiutil.Error{Status: 403, Code: "forbidden", Message: "没有订单访问权限"}
	}
	return nil
}
