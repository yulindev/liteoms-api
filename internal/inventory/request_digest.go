package inventory

import (
	"crypto/sha256"
	"encoding/json"
)

// requestPayloadV1 是固定摘要协议；字段名、顺序和编码方式发布后保持不变。
// 新业务字段影响语义时新增 V2 协议，不修改本结构。请求标识是数据库键，也纳入摘要。
type requestPayloadV1 struct {
	Schema     string `json:"schema"`      // Schema 标记摘要协议版本。
	RequestID  string `json:"request_id"`  // RequestID 是幂等键。
	SKUID      uint64 `json:"sku_id"`      // SKUID 是库存资源。
	OperatorID uint64 `json:"operator_id"` // OperatorID 绑定操作人。
	Kind       string `json:"kind"`        // Kind 是补货或盘点。
	Quantity   int64  `json:"quantity"`    // Quantity 是增量或目标数量。
	Version    uint64 `json:"version"`     // Version 是盘点所见版本。
	Reason     string `json:"reason"`      // Reason 保留原文，不做隐式规范化。
}

// requestDigest 生成 V1 摘要，避免内部 command 重构影响历史请求。
func requestDigest(cmd command) [32]byte {
	// 显式选择协议字段：以后 command 加入日志或内部控制字段，不会自动改变摘要。
	// 原因保留空格等原始内容，内容不同即视为不同请求，不在这里悄悄 trim。
	payload := requestPayloadV1{"liteoms.inventory.v1", cmd.RequestID, cmd.SKUID, cmd.OperatorID, cmd.Kind, cmd.Quantity, cmd.Version, cmd.Reason} // payload 是明确映射的外部协议。
	data, _ := json.Marshal(payload)                                                                                                               // 固定结构只包含字符串和整数，不存在 JSON 编码错误。
	return sha256.Sum256(data)
}

// legacyRequestDigest 固定旧版 command 的字段顺序与 JSON 名称，仅用于读取既有摘要。
func legacyRequestDigest(cmd command) [32]byte {
	// 旧系统直接序列化 command，因此保留当时大写 JSON 字段和顺序作为兼容快照。
	// 这里只计算匹配值，不将新请求写成旧协议，也不重写数据库中的旧摘要。
	payload := struct {
		RequestID  string `json:"RequestID"`
		SKUID      uint64 `json:"SKUID"`
		OperatorID uint64 `json:"OperatorID"`
		Kind       string `json:"Kind"`
		Quantity   int64  `json:"Quantity"`
		Version    uint64 `json:"Version"`
		Reason     string `json:"Reason"`
	}{cmd.RequestID, cmd.SKUID, cmd.OperatorID, cmd.Kind, cmd.Quantity, cmd.Version, cmd.Reason} // payload 是旧协议快照，不能随 command 修改。
	data, _ := json.Marshal(payload)
	return sha256.Sum256(data)
}
