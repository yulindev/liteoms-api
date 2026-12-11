package inventory

import (
	"crypto/sha256"
	"encoding/json"
)

// requestDigestSchemaV2 标识当前固定摘要协议；该值参与计算，不可随内部代码重构修改。
const requestDigestSchemaV2 = "liteoms.inventory.v2"

// requestPayloadV2 是固定摘要协议；字段名、顺序和编码方式发布后保持不变。
// 新业务字段影响语义时新增下一版本协议，不修改本结构。请求标识是数据库键，也纳入摘要。
type requestPayloadV2 struct {
	Schema      string `json:"schema"`       // Schema 标记摘要协议版本。
	RequestID   string `json:"request_id"`   // RequestID 是幂等键。
	InventoryID uint64 `json:"inventory_id"` // InventoryID 是库存资源。
	OperatorID  uint64 `json:"operator_id"`  // OperatorID 绑定操作人。
	Kind        string `json:"kind"`         // Kind 是补货或盘点。
	Quantity    int64  `json:"quantity"`     // Quantity 是增量或目标数量。
	Version     uint64 `json:"version"`      // Version 是盘点所见版本。
	ReasonCode  string `json:"reason_code"`  // 原因分类属于客户端业务输入。
	Reason      string `json:"reason"`       // Reason 保留原文，不做隐式规范化。
}

// requestDigestV2 生成当前 V2 摘要，避免内部 command 重构影响历史请求。
func requestDigestV2(cmd command) [32]byte {
	// 显式选择协议字段：以后 command 加入日志或内部控制字段，不会自动改变摘要。
	// 原因保留空格等原始内容，内容不同即视为不同请求，不在这里悄悄 trim。
	payload := requestPayloadV2{requestDigestSchemaV2, cmd.RequestID, cmd.InventoryID, cmd.OperatorID, cmd.Kind, cmd.Quantity, cmd.Version, cmd.ReasonCode, cmd.Reason} // payload 是明确映射的外部协议。
	data, _ := json.Marshal(payload)                                                                                                                                    // 固定结构只包含字符串和整数，不存在 JSON 编码错误。
	return sha256.Sum256(data)
}
