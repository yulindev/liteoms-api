package inventory

import (
	"crypto/sha256"
	"encoding/json"
)

// requestDigestSchemaV1 标识当前固定摘要协议；该值参与计算，不可随内部代码重构修改。
const requestDigestSchemaV1 = "liteoms.inventory.v1"

// requestPayloadV1 是固定摘要协议；字段名、顺序和编码方式发布后保持不变。
// 新业务字段影响语义时新增 V2 协议，不修改本结构。请求标识是数据库键，也纳入摘要。
type requestPayloadV1 struct {
	Schema      string `json:"schema"`       // Schema 标记摘要协议版本。
	RequestID   string `json:"request_id"`   // RequestID 是幂等键。
	InventoryID uint64 `json:"inventory_id"` // InventoryID 是库存资源。
	OperatorID  uint64 `json:"operator_id"`  // OperatorID 绑定操作人。
	Kind        string `json:"kind"`         // Kind 是补货或盘点。
	Quantity    int64  `json:"quantity"`     // Quantity 是增量或目标数量。
	Version     uint64 `json:"version"`      // Version 是盘点所见版本。
	Reason      string `json:"reason"`       // Reason 保留原文，不做隐式规范化。
}

// requestDigestV1 生成当前 V1 摘要，避免内部 command 重构影响历史请求。
func requestDigestV1(cmd command) [32]byte {
	// 显式选择协议字段：以后 command 加入日志或内部控制字段，不会自动改变摘要。
	// 原因保留空格等原始内容，内容不同即视为不同请求，不在这里悄悄 trim。
	payload := requestPayloadV1{requestDigestSchemaV1, cmd.RequestID, cmd.InventoryID, cmd.OperatorID, cmd.Kind, cmd.Quantity, cmd.Version, cmd.Reason} // payload 是明确映射的外部协议。
	data, _ := json.Marshal(payload)                                                                                                                    // 固定结构只包含字符串和整数，不存在 JSON 编码错误。
	return sha256.Sum256(data)
}
