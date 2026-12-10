// Package channel 管理模拟店铺、SKU 映射和不可变外部事实，不直接修改库存。
package channel

import (
	"crypto/sha256"
	"encoding/json"
	"github.com/yulindev/liteoms-api/internal/apiutil"
	"github.com/yulindev/liteoms-api/internal/order"
	"sort"
)

// ExternalLine 采用整数分，Price 指针区分缺失和合法零元价格。
type ExternalLine struct {
	SKUCode  string `json:"external_sku_code"`
	Quantity int64  `json:"quantity"`
	Price    *int64 `json:"price"`
}

// Payload 是 mock 渠道固定订单快照，仅接受 new，不同步外部状态变化。
type Payload struct {
	ExternalOrderNo   string          `json:"external_order_no"`
	Status            string          `json:"status"`
	Currency          string          `json:"currency"`
	TotalAmount       *int64          `json:"total_amount"`
	CustomerReference string          `json:"customer_reference"`
	Remark            string          `json:"remark"`
	Recipient         order.Recipient `json:"recipient"`
	Items             []ExternalLine  `json:"items"`
}

// Normalize 固定空文本和明细顺序，重复外部 SKU 拒绝，原备注和地址不隐式 trim。
func (p Payload) Normalize() (Payload, error) {
	if !apiutil.Code(p.ExternalOrderNo, 128) || p.Status != "new" || p.Currency != "CNY" || p.TotalAmount == nil || *p.TotalAmount < 0 || *p.TotalAmount > order.MaxAmount || !apiutil.Text(p.CustomerReference, 200, false) || !apiutil.Text(p.Remark, 1000, false) || len(p.Items) < 1 || len(p.Items) > order.MaxLines {
		return p, apiutil.Invalid
	}
	if err := p.Recipient.Validate(); err != nil {
		return p, err
	}
	p.Items = append([]ExternalLine(nil), p.Items...)
	sort.Slice(p.Items, func(i, j int) bool { return p.Items[i].SKUCode < p.Items[j].SKUCode })
	total := int64(0)
	for i, line := range p.Items {
		if !apiutil.Code(line.SKUCode, 128) || line.Quantity < 1 || line.Quantity > order.MaxQuantity || line.Price == nil || *line.Price < 0 || *line.Price > order.MaxPrice || (i > 0 && p.Items[i-1].SKUCode == line.SKUCode) {
			return p, apiutil.Invalid
		}
		if *line.Price > order.MaxAmount/line.Quantity || total > order.MaxAmount-*line.Price*line.Quantity {
			return p, apiutil.Invalid
		}
		total += *line.Price * line.Quantity
	}
	if total != *p.TotalAmount {
		return p, apiutil.Conflict("amount_mismatch", "外部总金额与明细金额不一致")
	}
	return p, nil
}

// Digest 使用固定 mock.v1 字段，文件名、缩进及数组顺序不参与外部订单事实身份。
func (p Payload) Digest() [32]byte {
	body, _ := json.Marshal(struct {
		Schema string  `json:"schema"`
		Order  Payload `json:"order"`
	}{"liteoms.mock.v1", p})
	return sha256.Sum256(body)
}

// Store 是可见店铺配置，Version 用于防止管理员互相覆盖。
type Store struct {
	ID            uint64 `json:"id"`
	Code          string `json:"code"`
	Name          string `json:"name"`
	ChannelType   string `json:"channel_type"`
	Status        string `json:"status"`
	WarehouseID   uint64 `json:"warehouse_id"`
	WarehouseName string `json:"warehouse_name"`
	Version       uint64 `json:"version"`
}

// StoreInput 为完整配置表示，创建时版本省略，更新时必须传。
type StoreInput struct {
	Code            string  `json:"code"`
	Name            string  `json:"name"`
	Status          string  `json:"status"`
	WarehouseID     uint64  `json:"warehouse_id"`
	ExpectedVersion *uint64 `json:"expected_version"`
}

// Mapping 显示外部编码和内部 SKU，编号含义明确分离。
type Mapping struct {
	ID              uint64 `json:"id"`
	StoreID         uint64 `json:"store_id"`
	ExternalSKUCode string `json:"external_sku_code"`
	SKUID           uint64 `json:"sku_id"`
	SKUCode         string `json:"sku_code"`
	SKUName         string `json:"sku_name"`
	Version         uint64 `json:"version"`
}

// MappingInput 创建或替换映射；外部编码创建后不可修改。
type MappingInput struct {
	ExternalSKUCode string  `json:"external_sku_code"`
	SKUID           uint64  `json:"sku_id"`
	ExpectedVersion *uint64 `json:"expected_version"`
}

// ResolutionLine 记录本次使用的映射行和版本，以及不可变的内部规范化明细。
type ResolutionLine struct {
	ExternalSKUCode string `json:"external_sku_code"`
	MappingID       uint64 `json:"mapping_id"`
	MappingVersion  uint64 `json:"mapping_version"`
	SKUID           uint64 `json:"sku_id"`
}

// Resolution 包含仓库配置依据和创建计划，技术重试必须沿用本快照。
type Resolution struct {
	ID              uint64           `json:"id"`
	ExternalOrderID uint64           `json:"external_order_id"`
	Version         uint64           `json:"version"`
	StoreVersion    uint64           `json:"store_version"`
	WarehouseID     uint64           `json:"warehouse_id"`
	Plan            order.CreatePlan `json:"plan"`
	Mappings        []ResolutionLine `json:"mappings"`
	ActorKey        string           `json:"actor_key"`
	Reason          string           `json:"reason"`
	CreatedAt       string           `json:"created_at"`
}
