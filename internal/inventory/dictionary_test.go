package inventory

import (
	"context"
	"testing"
)

// TestAdjustmentDictionarySnapshots 验证新盘点校验可用分类，已成功重试使用原名称快照。
func TestAdjustmentDictionarySnapshots(t *testing.T) {
	db := inventoryDB(t)
	ctx := context.Background()
	input := command{RequestID: "dictionary-adjust", InventoryID: 1, OperatorID: 1, Kind: "adjustment", Quantity: 5, ReasonCode: "other", Reason: "核对差额"}
	first, err := execute(ctx, db, input)
	if err != nil {
		t.Fatal(err)
	}
	var label string
	if err = db.QueryRow("SELECT m.reason_label_snapshot FROM inventory_movements m JOIN inventory_requests r ON r.movement_id=m.id WHERE r.request_id=?", input.RequestID).Scan(&label); err != nil || label != "其他原因" {
		t.Fatal(label, err)
	}
	// 模拟管理端停用并改名，历史写入仍应原样重放。
	if _, err = db.Exec("UPDATE dictionary_items i JOIN dictionary_types t ON i.type_id=t.id SET i.status='inactive',i.label='已改名' WHERE t.code='inventory_adjustment_reason' AND i.code='other'"); err != nil {
		t.Fatal(err)
	}
	again, err := execute(ctx, db, input)
	if err != nil || again != first {
		t.Fatal(again, err)
	}
	input.RequestID = "dictionary-adjust-new"
	input.Version = first.Version
	input.Quantity = 6
	if _, err = execute(ctx, db, input); err == nil {
		t.Fatal("停用分类未拒绝新盘点")
	}
	var requests int
	if err = db.QueryRow("SELECT COUNT(*) FROM inventory_requests WHERE request_id=?", input.RequestID).Scan(&requests); err != nil || requests != 0 {
		t.Fatal("失败请求未回滚", requests, err)
	}
	if err = db.QueryRow("SELECT m.reason_label_snapshot FROM inventory_movements m JOIN inventory_requests r ON r.movement_id=m.id WHERE r.request_id='dictionary-adjust'").Scan(&label); err != nil || label != "其他原因" {
		t.Fatal("历史名称被改写", label, err)
	}
}
