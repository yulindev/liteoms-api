package order

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"github.com/yulindev/liteoms-api/internal/apiutil"
	"github.com/yulindev/liteoms-api/internal/auth"
	"github.com/yulindev/liteoms-api/internal/identity"
	"github.com/yulindev/liteoms-api/internal/inventory"
	"github.com/yulindev/liteoms-api/internal/testutil"
	"reflect"
	"strings"
	"sync"
	"testing"
)

// orderDB 沿用隔离夹具入口，所有新契约测试应用完整重构基线。
func orderDB(t *testing.T) *sql.DB { return testutil.Database(t) }

// recipient 是虚构收货快照，不使用任何真实个人信息。
func recipient() Recipient {
	return Recipient{Name: "演示收货人", Phone: "000-00000000", AddressLine: "虚构地址 1 号"}
}

// actor 根据测试用户生成可信身份，系统身份由专用构造器创建。
func actor(id uint64, role string) identity.Actor {
	return identity.User(auth.User{ID: id, Grants: testutil.Grants(role == "admin")})
}

// createInput 构造手工订单，不允许传入成交价格。
func createInput(key string, quantity int64) CreateInput {
	return CreateInput{RequestID: key, WarehouseID: 1, Recipient: recipient(), Items: []LineInput{{SKUID: 1, Quantity: quantity}}}
}

// actionInput 固定本次明细数量与页面版本；取消和发货使用相同的数量边界。
func actionInput(key string, version, itemID uint64, quantity int64) FulfillmentInput {
	return FulfillmentInput{RequestID: key, ExpectedVersion: &version, Items: []FulfillmentLine{{OrderItemID: itemID, Quantity: quantity}}}
}

// itemID 通过公开查询服务读取实际明细 ID，避免把 SKU ID 当作明细 ID。
func itemID(t *testing.T, db *sql.DB, summary Summary) uint64 {
	t.Helper()
	detail, err := (QueryService{DB: db}).Detail(context.Background(), actor(1, "admin"), summary.ID)
	if err != nil || len(detail.Items) == 0 {
		t.Fatalf("明细 %v", err)
	}
	return detail.Items[0].ID
}

// stock 检查每次业务操作的数量与版本。
func stock(t *testing.T, db *sql.DB, quantity, reserved int64, version uint64) {
	t.Helper()
	var a, b int64
	var v uint64
	if err := db.QueryRow("SELECT on_hand,reserved,version FROM inventory WHERE id=10").Scan(&a, &b, &v); err != nil || a != quantity || b != reserved || v != version {
		t.Fatalf("库存 %d/%d/%d，预期 %d/%d/%d: %v", a, b, v, quantity, reserved, version, err)
	}
}

// consistent 核对全部业务关联与数量，而非仅检查单张库存。
func consistent(t *testing.T, db *sql.DB) {
	t.Helper()
	issues, err := inventory.CheckConsistency(context.Background(), db)
	if err != nil || len(issues) > 0 {
		t.Fatalf("一致性 %v: %v", issues, err)
	}
}

// TestCommandRules 校验边界、缺失与零值、明细排序和固定摘要。
func TestCommandRules(t *testing.T) {
	input := createInput("protocol", 1)
	input.Items = []LineInput{{2, 1}, {1, 1}}
	normalized, err := normalizeCreate(input)
	if err != nil || input.Items[0].SKUID != 2 {
		t.Fatal("规范化修改了原输入")
	}
	other := input
	other.Items = []LineInput{{1, 1}, {2, 1}}
	other, _ = normalizeCreate(other)
	if requestDigest("liteoms.order.create.v1", "user:2", 0, normalized) != requestDigest("liteoms.order.create.v1", "user:2", 0, other) {
		t.Fatal("排序影响摘要")
	}
	cases := []CreateInput{createInput("", 1), createInput("zero", 0), createInput("large", 100001)}
	duplicate := createInput("dup", 1)
	duplicate.Items = append(duplicate.Items, duplicate.Items[0])
	cases = append(cases, duplicate)
	bad := createInput("bad", 1)
	bad.Recipient.Phone = "+()"
	cases = append(cases, bad)
	for _, value := range cases {
		if _, err := normalizeCreate(value); err == nil {
			t.Fatalf("非法输入通过: %s", value.RequestID)
		}
	}
	missing := actionInput("v", 0, 1, 1)
	missing.ExpectedVersion = nil
	if _, err = normalizeFulfillment(missing, "ship"); err == nil {
		t.Fatal("未传版本通过")
	}
	valid := actionInput("v", 0, 1, 1)
	if _, err = normalizeFulfillment(valid, "ship"); err != nil {
		t.Fatal("零版本被拒绝")
	}
	valid.Items = append(valid.Items, valid.Items[0])
	if _, err = normalizeFulfillment(valid, "ship"); err == nil {
		t.Fatal("重复明细通过")
	}
	plan := CreatePlan{Source: "channel", WarehouseID: 1, Recipient: recipient(), Items: []PlanLine{{SKUID: 1, Quantity: 1}}}
	if _, err = plan.Normalize(); err == nil {
		t.Fatal("缺失渠道价格通过")
	}
	zero := int64(0)
	plan.Items[0].Price = &zero
	if _, err = plan.Normalize(); err != nil {
		t.Fatal("合法零元价格被拒绝")
	}
}

// TestOrderTransactions 覆盖提交、重放、同键冲突、跨仓隔离、部分混合完成与整体回滚。
func TestOrderTransactions(t *testing.T) {
	db := orderDB(t)
	service := Service{DB: db}
	ctx := context.Background()
	operator := actor(2, "operator")
	admin := actor(1, "admin")
	first, err := service.CreateManual(ctx, operator, createInput("first", 5))
	if err != nil {
		t.Fatal(err)
	}
	stock(t, db, 10, 5, 1)
	replay, err := service.CreateManual(ctx, operator, createInput("first", 5))
	if err != nil || !reflect.DeepEqual(first, replay) {
		t.Fatalf("重放 %v", err)
	}
	if _, err = service.CreateManual(ctx, operator, createInput("first", 6)); err == nil {
		t.Fatal("同键异参未拒绝")
	}
	multi := createInput("multi", 1)
	multi.Items = append(multi.Items, LineInput{SKUID: 2, Quantity: 1})
	if _, err = service.CreateManual(ctx, operator, multi); err == nil {
		t.Fatal("多行不足未拒绝")
	}
	stock(t, db, 10, 5, 1)
	if _, err = service.CreateManual(ctx, operator, createInput("cross-warehouse", 6)); err == nil {
		t.Fatal("错误使用其他仓库库存")
	}
	lineID := itemID(t, db, first.Order)
	ship := actionInput("partial-ship", 0, lineID, 3)
	shipped, err := service.Fulfill(ctx, admin, first.Order.ID, "ship", ship)
	if err != nil {
		t.Fatal(err)
	}
	stock(t, db, 7, 2, 2)
	if shipped.Order.Lifecycle != "open" || shipped.Order.ShippedQuantity != 3 || shipped.Document == nil || shipped.Document.Items[0].Quantity != 3 {
		t.Fatal("部分发货结果错误")
	}
	replay, err = service.Fulfill(ctx, admin, first.Order.ID, "ship", ship)
	if err != nil || !reflect.DeepEqual(replay, shipped) {
		t.Fatalf("发货重放 %v", err)
	}
	stock(t, db, 7, 2, 2)
	cancel := actionInput("cancel-rest", 0, lineID, 2)
	cancel.Reason = "取消剩余"
	cancel.ReasonCode = "other"
	if _, err = service.Fulfill(ctx, operator, first.Order.ID, "cancel", cancel); err == nil {
		t.Fatal("旧页面版本未拒绝")
	}
	version := uint64(1)
	cancel.ExpectedVersion = &version
	closed, err := service.Fulfill(ctx, operator, first.Order.ID, "cancel", cancel)
	if err != nil {
		t.Fatal(err)
	}
	stock(t, db, 7, 0, 3)
	if closed.Order.Lifecycle != "closed" || closed.Order.Outcome != "mixed" || closed.Order.CancelledAmount != 200 || closed.Order.ShippedAmount != 300 || closed.Order.RemainingAmount != 0 {
		t.Fatalf("混合完成错误 %+v", closed.Order)
	}
	extra := actionInput("extra", 2, lineID, 1)
	if _, err = service.Fulfill(ctx, admin, first.Order.ID, "ship", extra); err == nil {
		t.Fatal("结束后仍允许发货")
	}
	if _, err = db.Exec("CREATE TRIGGER fail_order_event BEFORE INSERT ON order_events FOR EACH ROW SIGNAL SQLSTATE '45000' SET MESSAGE_TEXT='test'"); err != nil {
		t.Fatal(err)
	}
	if _, err = service.CreateManual(ctx, operator, createInput("rollback", 1)); err == nil {
		t.Fatal("事件失败未注入")
	}
	stock(t, db, 7, 0, 3)
	if _, err = db.Exec("DROP TRIGGER fail_order_event"); err != nil {
		t.Fatal(err)
	}
	if _, err = service.CreateManual(ctx, operator, createInput("rollback", 1)); err != nil {
		t.Fatal(err)
	}
	stock(t, db, 7, 1, 4)
	consistent(t, db)
}

// TestOrderConcurrency 验证同键并发只创建一次、多订单争抢以及同单取消发货互斥。
func TestOrderConcurrency(t *testing.T) {
	db := orderDB(t)
	service := Service{DB: db}
	ctx := context.Background()
	var group sync.WaitGroup
	results := make(chan error, 8)
	for i := 0; i < 8; i++ {
		group.Add(1)
		go func() {
			defer group.Done()
			_, err := service.CreateManual(ctx, actor(2, "operator"), createInput("same", 1))
			results <- err
		}()
	}
	group.Wait()
	close(results)
	for err := range results {
		if err != nil {
			t.Fatal(err)
		}
	}
	var count int
	if err := db.QueryRow("SELECT COUNT(*) FROM orders").Scan(&count); err != nil || count != 1 {
		t.Fatal("同键重复创建")
	}
	results = make(chan error, 2)
	for _, key := range []string{"last-a", "last-b"} {
		group.Add(1)
		go func(key string) {
			defer group.Done()
			_, err := service.CreateManual(ctx, actor(2, "operator"), createInput(key, 9))
			results <- err
		}(key)
	}
	group.Wait()
	close(results)
	success := 0
	for err := range results {
		if err == nil {
			success++
		}
	}
	if success != 1 {
		t.Fatal("最后库存竞争错误")
	}
	var id uint64
	if err := db.QueryRow("SELECT id FROM orders ORDER BY id DESC LIMIT 1").Scan(&id); err != nil {
		t.Fatal(err)
	}
	lineID := itemID(t, db, Summary{ID: id})
	results = make(chan error, 2)
	for _, kind := range []string{"cancel", "ship"} {
		group.Add(1)
		go func(kind string) {
			defer group.Done()
			input := actionInput(kind, 0, lineID, 9)
			if kind == "cancel" {
				input.Reason = "测试取消"
				input.ReasonCode = "other"
			}
			_, err := service.Fulfill(ctx, actor(1, "admin"), id, kind, input)
			results <- err
		}(kind)
	}
	group.Wait()
	close(results)
	success = 0
	for err := range results {
		if err == nil {
			success++
		}
	}
	if success != 1 {
		t.Fatalf("互斥成功数 %d", success)
	}
	consistent(t, db)
}

// TestShipmentRollbackAndSnapshot 覆盖出库流水失败的原子回滚、超量拒绝及商品变化不改历史快照。
func TestShipmentRollbackAndSnapshot(t *testing.T) {
	db := orderDB(t)
	service := Service{DB: db}
	ctx := context.Background()
	created, err := service.CreateManual(ctx, actor(2, "operator"), createInput("snapshot", 2))
	if err != nil {
		t.Fatal(err)
	}
	lineID := itemID(t, db, created.Order)
	if _, err = db.Exec("UPDATE product_skus SET price=999,name='新规格' WHERE id=1"); err != nil {
		t.Fatal(err)
	}
	detail, err := (QueryService{db}).Detail(ctx, actor(2, "operator"), created.Order.ID)
	if err != nil || detail.Items[0].Price != 100 || detail.Items[0].SKUName != "大" {
		t.Fatal("历史快照被修改")
	}
	over := actionInput("over", 0, lineID, 3)
	if _, err = service.Fulfill(ctx, actor(1, "admin"), created.Order.ID, "ship", over); err == nil {
		t.Fatal("超量发货被允许")
	}
	if _, err = db.Exec("CREATE TRIGGER fail_movement BEFORE INSERT ON inventory_movements FOR EACH ROW SIGNAL SQLSTATE '45000' SET MESSAGE_TEXT='test'"); err != nil {
		t.Fatal(err)
	}
	ship := actionInput("ship", 0, lineID, 2)
	if _, err = service.Fulfill(ctx, actor(1, "admin"), created.Order.ID, "ship", ship); err == nil {
		t.Fatal("流水失败未注入")
	}
	stock(t, db, 10, 2, 1)
	var count int
	if err = db.QueryRow("SELECT COUNT(*) FROM shipments").Scan(&count); err != nil || count != 0 {
		t.Fatal("发货单未回滚")
	}
	if _, err = db.Exec("DROP TRIGGER fail_movement"); err != nil {
		t.Fatal(err)
	}
	if _, err = service.Fulfill(ctx, actor(1, "admin"), created.Order.ID, "ship", ship); err != nil {
		t.Fatal(err)
	}
	consistent(t, db)
}

// TestMigrationRoundTrip 验证全部新业务迁移反向回滚后可重新建立，不依赖演示历史补丁。
func TestMigrationRoundTrip(t *testing.T) {
	db := orderDB(t)
	for _, file := range []string{"000007_channels_imports.down.sql", "000006_orders.down.sql", "000005_inventory.down.sql", "000004_warehouses.down.sql", "000003_products.down.sql", "000003_products.up.sql", "000004_warehouses.up.sql", "000005_inventory.up.sql", "000006_orders.up.sql", "000007_channels_imports.up.sql"} {
		testutil.Apply(t, db, "../../migrations/"+file)
	}
	consistent(t, db)
}

// TestRequestProtocolSnapshot 冻结规范化创建协议，避免内部命令重构破坏重放。
func TestRequestProtocolSnapshot(t *testing.T) {
	input, _ := normalizeCreate(createInput("golden", 1))
	body, _ := json.Marshal(input)
	expected := `{"request_id":"golden","warehouse_id":1,"customer_reference":"","remark":"","recipient":{"name":"演示收货人","phone":"000-00000000","province":"","city":"","district":"","address_line":"虚构地址 1 号","postal_code":""},"items":[{"sku_id":1,"quantity":1}]}`
	if string(body) != expected {
		t.Fatal("固定创建协议变化")
	}
	if requestDigest("liteoms.order.create.v1", "user:2", 0, input) == requestDigest("liteoms.order.create.v1", "user:1", 0, input) {
		t.Fatal("摘要未绑定操作者")
	}
	var business *apiutil.Error
	_, err := normalizeCreate(createInput(strings.Repeat("x", 129), 1))
	if !errors.As(err, &business) {
		t.Fatal("非法请求标识未返回业务错误")
	}
}

// TestReplayRequiresCurrentAccess 管理员降权后不能通过曾经成功的取消请求读取其他人的订单。
func TestReplayRequiresCurrentAccess(t *testing.T) {
	db := orderDB(t)
	ctx := context.Background()
	service := Service{DB: db}
	created, err := service.CreateManual(ctx, actor(2, "operator"), createInput("replay-scope-create", 2))
	if err != nil {
		t.Fatal(err)
	}
	input := actionInput("replay-scope-cancel", 0, itemID(t, db, created.Order), 1)
	input.Reason = "演示取消"
	input.ReasonCode = "other"
	first, err := service.Fulfill(ctx, actor(1, "admin"), created.Order.ID, "cancel", input)
	if err != nil {
		t.Fatal(err)
	}
	_, err = service.Fulfill(ctx, actor(1, "operator"), created.Order.ID, "cancel", input)
	var forbidden *apiutil.Error
	if !errors.As(err, &forbidden) || forbidden.Status != 403 {
		t.Fatalf("降权重放未被拒绝：%v", err)
	}
	again, err := service.Fulfill(ctx, actor(1, "admin"), created.Order.ID, "cancel", input)
	if err != nil || !reflect.DeepEqual(first, again) {
		t.Fatalf("有权重放未返回原结果：%v", err)
	}
	stock(t, db, 10, 1, 2)
	consistent(t, db)
}
