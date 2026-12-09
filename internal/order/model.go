// Package order 实现手工订单的事务编排，库存数量写入交给 inventory 模块。
package order

import (
	"crypto/sha256"
	"encoding/json"
	"github.com/yulindev/liteoms-api/internal/apiutil"
	"github.com/yulindev/liteoms-api/internal/auth"
	"sort"
)

// MaxLines、MaxQuantity 与 MaxAmount 分别限制明细数、每行件数和总金额（分）。
const (
	MaxLines          = 50
	MaxQuantity int64 = 100000
	MaxAmount   int64 = 9007199254740991
)

// LineInput 是下单 SKU 和件数，不接受客户端价格。
type LineInput struct {
	SKUID    uint64 `json:"sku_id"`   // 全局 SKU 标识，与库存标识不同
	Quantity int64  `json:"quantity"` // 件数，具体含义由操作类型决定
}

// Input 是首版订单写请求；创建与取消、发货接受的字段由 Validate 区分。
type Input struct {
	RequestID         string      `json:"request_id"`                   // 一次操作的幂等标识，重试必须复用
	WarehouseID       uint64      `json:"warehouse_id,omitempty"`       // 明确指定的履约仓库标识
	CustomerReference string      `json:"customer_reference,omitempty"` // 客户参考信息，不参与金额计算
	Remark            string      `json:"remark,omitempty"`             // 订单备注，最多一千字符
	Items             []LineInput `json:"items,omitempty"`              // 订单明细或原始下单明细
	Reason            string      `json:"reason,omitempty"`             // 取消或操作原因原文
}

// Command 绑定可信操作者、操作种类和路径目标，均不从正文取值。
type Command struct {
	Actor   auth.User
	Kind    string
	OrderID uint64
	Input   Input
}

// Validate 校验并规范化副本；对明细排序不会修改调用方的原切片。
func (c Command) Validate() (Command, error) {
	v := c.Input
	if c.Actor.ID == 0 || (c.Actor.Role != "admin" && c.Actor.Role != "operator") || !apiutil.RequestPattern.MatchString(v.RequestID) || !apiutil.Text(v.Remark, 1000, false) || !apiutil.Text(v.CustomerReference, 200, false) || !apiutil.Text(v.Reason, 1000, false) {
		return c, apiutil.Invalid
	}
	if c.Kind == "create" {
		if c.OrderID != 0 || v.WarehouseID == 0 || v.WarehouseID > 9007199254740991 || len(v.Items) == 0 || len(v.Items) > MaxLines || v.Reason != "" {
			return c, apiutil.Invalid
		}
		c.Input.Items = append([]LineInput(nil), v.Items...)
		sort.Slice(c.Input.Items, func(i, j int) bool { return c.Input.Items[i].SKUID < c.Input.Items[j].SKUID })
		for i, line := range c.Input.Items {
			if line.SKUID == 0 || line.SKUID > 9007199254740991 || line.Quantity <= 0 || line.Quantity > MaxQuantity || (i > 0 && line.SKUID == c.Input.Items[i-1].SKUID) {
				return c, apiutil.Invalid
			}
		}
	} else {
		if c.OrderID == 0 || c.OrderID > 9007199254740991 || v.WarehouseID != 0 || len(v.Items) != 0 || v.Remark != "" || v.CustomerReference != "" {
			return c, apiutil.Invalid
		}
		switch c.Kind {
		case "cancel":
			if !apiutil.Text(v.Reason, 1000, true) {
				return c, apiutil.Invalid
			}
		case "ship":
			if c.Actor.Role != "admin" {
				return c, &apiutil.Error{Status: 403, Code: "forbidden", Message: "仅管理员可发货"}
			}
			if v.Reason != "" {
				return c, apiutil.Invalid
			}
		default:
			return c, apiutil.Invalid
		}
	}
	return c, nil
}

// digest 固定 liteoms.order.v1 协议，显式选取业务字段，角色本身不参与业务摘要。
func (c Command) digest() [32]byte {
	payload := struct {
		Schema  string `json:"schema"`
		ActorID uint64 `json:"actor_id"`
		Kind    string `json:"kind"`     // 服务端确定的业务操作类型
		OrderID uint64 `json:"order_id"` // 路径指定的订单标识，创建时为零
		Input   Input  `json:"input"`    // 经严格解析的业务请求内容
	}{"liteoms.order.v1", c.Actor.ID, c.Kind, c.OrderID, c.Input}
	data, _ := json.Marshal(payload)
	return sha256.Sum256(data)
}

// Summary 为订单列表和首次成功响应；金额单位为分，时间使用 UTC 文本。
type Summary struct {
	ID                uint64 `json:"id"`                 // 内部资源标识，接口使用安全整数
	OrderNo           string `json:"order_no"`           // 服务端生成的唯一订单号
	WarehouseID       uint64 `json:"warehouse_id"`       // 明确指定的履约仓库标识
	WarehouseName     string `json:"warehouse_name"`     // 当前仓库展示名称
	CreatedBy         uint64 `json:"created_by"`         // 来自登录身份的创建人标识
	CustomerReference string `json:"customer_reference"` // 客户参考信息，不参与金额计算
	Remark            string `json:"remark"`             // 订单备注，最多一千字符
	Currency          string `json:"currency"`           // 币种，首版固定 CNY
	TotalAmount       int64  `json:"total_amount"`       // 后端计算的订单总额，单位为分
	Status            string `json:"status"`             // 当前业务状态，允许值由服务校验
	Version           uint64 `json:"version"`            // 并发版本，数量或状态变化时递增
	CreatedAt         string `json:"created_at"`         // UTC 时间文本
}

// Item 展示快照、预留数量和首版履约进度，后续可扩展部分处理。
type Item struct {
	ID          uint64 `json:"id"`                 // 内部资源标识，接口使用安全整数
	SKUID       uint64 `json:"sku_id"`             // 全局 SKU 标识，与库存标识不同
	ProductName string `json:"product_name"`       // 下单时商品名称快照
	SKUName     string `json:"sku_name"`           // 下单时规格名称快照
	SKUCode     string `json:"sku_code"`           // 下单时规格编码快照
	Price       int64  `json:"price"`              // 成交单价或目录单价，单位为分
	Quantity    int64  `json:"quantity"`           // 件数，具体含义由操作类型决定
	Reserved    int64  `json:"remaining_reserved"` // 仍待履约的预留件数
	Released    int64  `json:"released_quantity"`  // 已取消释放的件数
	Consumed    int64  `json:"consumed_quantity"`  // 已完成出库的件数
}

// Detail 同时展示订单快照、发货记录和事件。
type Detail struct {
	Summary
	Items     []Item     `json:"items"`     // 订单明细或原始下单明细
	Shipments []Shipment `json:"shipments"` // 已完成的发货单记录
	Events    []Event    `json:"events"`    // 按发生顺序排列的审计事件
}

// Shipment 为已完成发货单，首版不创建未完成发货单。
type Shipment struct {
	ID         uint64 `json:"id"`          // 内部资源标识，接口使用安全整数
	OperatorID uint64 `json:"operator_id"` // 来自登录身份的操作人标识
	CreatedAt  string `json:"created_at"`  // UTC 时间文本
}

// Event 是不可变的订单业务审计记录。
type Event struct {
	ID         uint64 `json:"id"`          // 内部资源标识，接口使用安全整数
	Type       string `json:"type"`        // 业务事件种类
	OperatorID uint64 `json:"operator_id"` // 来自登录身份的操作人标识
	Reason     string `json:"reason"`      // 取消或操作原因原文
	CreatedAt  string `json:"created_at"`  // UTC 时间文本
}
