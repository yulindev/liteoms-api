package inventory

import (
	"context"
	"crypto/sha256"
	"errors"
	"strings"
	"testing"
)

// TestServiceRejectsInvalidCommand 直接调用服务且不提供数据库，保证校验不依赖 HTTP。
func TestServiceRejectsInvalidCommand(t *testing.T) {
	valid := command{RequestID: "valid", InventoryID: 1, OperatorID: 1, Kind: "receipt", Quantity: 1} // valid 为合法基线。
	cases := []struct {
		name   string
		change func(*command)
	}{
		{"空请求标识", func(c *command) { c.RequestID = "" }},
		{"非法标识", func(c *command) { c.RequestID = "中文" }},
		{"超长标识", func(c *command) { c.RequestID = strings.Repeat("a", 129) }},
		{"无SKU", func(c *command) { c.InventoryID = 0 }},
		{"超范围SKU", func(c *command) { c.InventoryID = 9007199254740992 }},
		{"无操作人", func(c *command) { c.OperatorID = 0 }},
		{"未知操作", func(c *command) { c.Kind = "unknown" }},
		{"零补货", func(c *command) { c.Quantity = 0 }},
		{"负补货", func(c *command) { c.Quantity = -1 }},
		{"补货带版本", func(c *command) { c.Version = 1 }},
		{"过长原因", func(c *command) { c.Reason = strings.Repeat("中", 1001) }},
		{"无效UTF8", func(c *command) { c.Reason = string([]byte{0xff}) }},
		{"盘点无原因", func(c *command) { c.Kind = "adjustment"; c.Reason = "  " }},
		{"负目标", func(c *command) { c.Kind = "adjustment"; c.Reason = "盘点"; c.Quantity = -1 }},
	} // cases 覆盖服务入口的独立校验。
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			cmd := valid
			tc.change(&cmd) // cmd 保留各测试独立的请求。
			if _, err := execute(context.Background(), nil, cmd); !errors.Is(err, errInvalid) {
				t.Fatalf("校验结果=%v", err)
			}
		})
	}
	// 零库存盘点、零版本及千字原因均是有效边界。
	valid.Kind = "adjustment"
	valid.Quantity = 0
	valid.ReasonCode = "other"
	valid.Reason = strings.Repeat("中", 1000)
	if err := valid.validate(); err != nil {
		t.Fatal(err)
	}
}

// TestRequestDigestV2Protocol 固定 V2 协议快照，避免字段改名或排序破坏重放。
func TestRequestDigestV2Protocol(t *testing.T) {
	cmd := command{RequestID: "golden", InventoryID: 1, OperatorID: 2, Kind: "receipt", Quantity: 5, Reason: "入库"} // cmd 为 V2 摘要样例。
	want := sha256.Sum256([]byte(`{"schema":"liteoms.inventory.v2","request_id":"golden","inventory_id":1,"operator_id":2,"kind":"receipt","quantity":5,"version":0,"reason_code":"","reason":"入库"}`))
	if requestDigestV2(cmd) != want {
		t.Fatal("V2 摘要协议发生变化")
	}
}
