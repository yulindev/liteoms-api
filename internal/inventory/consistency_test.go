package inventory_test

import (
	"context"
	"github.com/yulindev/liteoms-api/internal/auth"
	"github.com/yulindev/liteoms-api/internal/identity"
	"github.com/yulindev/liteoms-api/internal/inventory"
	"github.com/yulindev/liteoms-api/internal/order"
	"github.com/yulindev/liteoms-api/internal/testutil"
	"strings"
	"testing"
)

// TestConsistencyDetectsLedgerFaults 每个隔离用例破坏一个事实，检查必须指出对应稳定代码。
func TestConsistencyDetectsLedgerFaults(t *testing.T) {
	for _, entry := range []struct{ name, sql, code string }{{"余额", "UPDATE inventory SET on_hand=9 WHERE id=10", "stock_balance"}, {"流水差额", "UPDATE inventory_movements SET quantity_change=9 WHERE inventory_id=10", "movement_delta"}, {"断链", "UPDATE inventory_movements SET before_on_hand=1,quantity_change=9 WHERE inventory_id=10", "movement_chain"}, {"无来源", "DELETE FROM inventory_movements WHERE inventory_id=10", "movement_latest"}} {
		t.Run(entry.name, func(t *testing.T) {
			db := testutil.Database(t)
			ctx := context.Background()
			issues, err := inventory.CheckConsistency(ctx, db)
			if err != nil || len(issues) != 0 {
				t.Fatalf("正常夹具失败：%v %v", issues, err)
			}
			if _, err = db.Exec(entry.sql); err != nil {
				t.Fatal(err)
			}
			issues, err = inventory.CheckConsistency(ctx, db)
			if err != nil {
				t.Fatal(err)
			}
			if !strings.Contains(strings.Join(issues, "\n"), entry.code) {
				t.Fatalf("未发现 %s：%v", entry.code, issues)
			}
		})
	}
}

// TestConsistencyDetectsFulfillmentFaults 核对发货来源和三种预留事件，并验证部分履约正常数据。
func TestConsistencyDetectsFulfillmentFaults(t *testing.T) {
	for _, entry := range []struct{ kind, sql, code string }{{"", "DELETE FROM reservation_events WHERE type='reserve'", "reserve_event"}, {"cancel", "DELETE FROM reservation_events WHERE type='release'", "release_event"}, {"ship", "DELETE FROM reservation_events WHERE type='consume'", "consume_event"}, {"ship", "DELETE FROM inventory_movements WHERE type='shipment'", "shipment_movement"}} {
		t.Run(entry.code, func(t *testing.T) {
			db := testutil.Database(t)
			ctx := context.Background()
			actor := identity.User(auth.User{ID: 1, Grants: testutil.Grants(true)})
			service := order.Service{DB: db}
			created, err := service.CreateManual(ctx, actor, order.CreateInput{RequestID: "check-create", WarehouseID: 1, Recipient: order.Recipient{Name: "虚构人", Phone: "000-000", AddressLine: "虚构地址"}, Items: []order.LineInput{{SKUID: 1, Quantity: 2}}})
			if err != nil {
				t.Fatal(err)
			}
			detail, err := (order.QueryService{DB: db}).Detail(ctx, actor, created.Order.ID)
			if err != nil {
				t.Fatal(err)
			}
			if entry.kind != "" {
				version := uint64(0)
				reason := ""
				if entry.kind == "cancel" {
					reason = "演示取消"
				}
				_, err = service.Fulfill(ctx, actor, created.Order.ID, entry.kind, order.FulfillmentInput{RequestID: "check-action", ExpectedVersion: &version, Reason: reason, ReasonCode: func() string {
					if entry.kind == "cancel" {
						return "other"
					}
					return ""
				}(), Items: []order.FulfillmentLine{{OrderItemID: detail.Items[0].ID, Quantity: 1}}})
				if err != nil {
					t.Fatal(err)
				}
			}
			issues, err := inventory.CheckConsistency(ctx, db)
			if err != nil || len(issues) != 0 {
				t.Fatalf("正常部分履约失败 %v %v", issues, err)
			}
			if _, err = db.Exec(entry.sql); err != nil {
				t.Fatal(err)
			}
			issues, err = inventory.CheckConsistency(ctx, db)
			if err != nil || !strings.Contains(strings.Join(issues, "\n"), entry.code) {
				t.Fatalf("未检出 %s：%v %v", entry.code, issues, err)
			}
		})
	}
}
