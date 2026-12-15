package dashboard

import (
	"context"
	"database/sql"
	"errors"
	"github.com/yulindev/liteoms-api/internal/auth"
	"github.com/yulindev/liteoms-api/internal/identity"
	"github.com/yulindev/liteoms-api/internal/importjob"
	"github.com/yulindev/liteoms-api/internal/order"
	"github.com/yulindev/liteoms-api/internal/testutil"
	"testing"
	"time"
)

// TestOverview 验证真实订单数量事实、时间边界、范围隔离、异常分类与分页总量。
func TestOverview(t *testing.T) {
	db := testutil.Database(t)
	ctx := context.Background()
	s := Service{DB: db}
	admin := identity.User(auth.User{ID: 1, Grants: testutil.Grants(true)})
	own := identity.User(auth.User{ID: 2, Grants: testutil.Grants(false)})
	create := func(actor identity.Actor, key string, qty int64) order.Summary {
		t.Helper()
		out, err := (order.Service{DB: db}).CreateManual(ctx, actor, order.CreateInput{RequestID: key, WarehouseID: 1, Recipient: order.Recipient{Name: "虚构", Phone: "000", AddressLine: "测试"}, Items: []order.LineInput{{SKUID: 1, Quantity: qty}}})
		if err != nil {
			t.Fatal(err)
		}
		return out.Order
	}
	first := create(own, "dash-own", 1)
	create(identity.User(auth.User{ID: 3, Grants: testutil.Grants(false)}), "dash-other", 1)
	partial := create(admin, "dash-partial", 3)
	closed := create(admin, "dash-closed", 2)
	fulfill := func(summary order.Summary, key, kind string, qty int64) order.Summary {
		t.Helper()
		detail, err := (order.QueryService{DB: db}).Detail(ctx, admin, summary.ID)
		if err != nil {
			t.Fatal(err)
		}
		version := detail.Version
		input := order.FulfillmentInput{RequestID: key, ExpectedVersion: &version, Items: []order.FulfillmentLine{{OrderItemID: detail.Items[0].ID, Quantity: qty}}}
		if kind == "cancel" {
			input.ReasonCode = "other"
			input.Reason = "测试取消"
		}
		out, err := (order.Service{DB: db}).Fulfill(ctx, admin, summary.ID, kind, input)
		if err != nil {
			t.Fatal(err)
		}
		return out.Order
	}
	fulfill(partial, "partial-ship", "ship", 1)
	closed = fulfill(closed, "closed-ship", "ship", 1)
	fulfill(closed, "closed-cancel", "cancel", 1)
	query := Query{Page: 1, PageSize: 1}
	out, err := s.Overview(ctx, admin, query)
	if err != nil {
		t.Fatal(err)
	}
	start, err := time.Parse(time.RFC3339, out.TodayFrom)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = db.Exec("UPDATE orders SET created_at=? WHERE id=?", start.Add(-time.Second), first.ID); err != nil {
		t.Fatal(err)
	}
	out, err = s.Overview(ctx, admin, query)
	if err != nil {
		t.Fatal(err)
	}
	if out.Orders.Today != 3 || out.Orders.First != 2 || out.Orders.Continue != 1 || len(out.Orders.Items) != 3 {
		t.Fatalf("订单口径错误：%+v", out.Orders)
	}
	if out.Inventory.Total != 2 || len(out.Inventory.Items) != 1 || out.Inventory.OnHand != 108 || out.Inventory.Reserved != 4 || out.Inventory.Available != 104 {
		t.Fatalf("库存分页口径错误：%+v", out.Inventory)
	}
	private, err := s.Overview(ctx, own, query)
	if err != nil {
		t.Fatal(err)
	}
	if private.Orders.Scope != "own" || private.Orders.First != 1 || private.Orders.Today != 0 || private.Imports != nil || private.Inventory != nil {
		t.Fatalf("范围泄漏：%+v", private)
	}
	for _, view := range []string{"first", "continue", "pending"} {
		list, err := (order.QueryService{DB: db}).List(ctx, admin, order.Query{Page: 1, PageSize: 20, View: view})
		if err != nil {
			t.Fatal(err)
		}
		want := int64(3)
		if view == "first" {
			want = 2
		}
		if view == "continue" {
			want = 1
		}
		if list.Total != want {
			t.Fatalf("跳转条件不一致 %s: %d", view, list.Total)
		}
	}
	for _, statement := range []string{
		"INSERT INTO channel_stores(id,code,name,warehouse_id) VALUES(1,'DASH','测试店铺',1)",
		"INSERT INTO import_jobs(id,store_id,submitted_by) VALUES(1,1,1)",
		"INSERT INTO external_orders(id,store_id,external_order_no,raw_payload,normalized_payload,payload_hash) VALUES(1,1,'DASH','{}','{}',UNHEX(SHA2('dash',256)))",
		"INSERT INTO external_order_resolutions(id,external_order_id,version,warehouse_id,store_version,snapshot,actor_key,reason) VALUES(1,1,1,1,0,'{}','user:1','测试')",
		"INSERT INTO import_job_items(job_id,external_order_no,observed_payload,status,resolution_id) VALUES(1,'BLOCKED','{}','blocked',1),(1,'FAILED','{}','failed',NULL),(1,'RETRY','{}','retry_wait',NULL)",
		"UPDATE warehouses SET status='inactive' WHERE id=2",
	} {
		if _, err = db.Exec(statement); err != nil {
			t.Fatal(err)
		}
	}
	out, err = s.Overview(ctx, admin, query)
	if err != nil {
		t.Fatal(err)
	}
	if out.Imports.Blocked != 1 || out.Imports.Failed != 1 || len(out.Imports.Items) != 2 || out.Inventory.OnHand != 108 {
		t.Fatalf("异常或停用仓统计错误：%+v", out)
	}
	query.WarehouseID = 1
	out, err = s.Overview(ctx, admin, query)
	if err != nil {
		t.Fatal(err)
	}
	if out.Imports.Blocked != 1 || out.Imports.Failed != 0 {
		t.Fatalf("错误推断解析仓库：%+v", out.Imports)
	}
	items, err := (importjob.QueryService{DB: db}).Items(ctx, importjob.ItemQuery{Page: 1, PageSize: 20, WarehouseID: 1, Attention: true})
	if err != nil || items.Total != 1 {
		t.Fatalf("异常跳转条件错误：%+v %v", items, err)
	}
	none := identity.User(auth.User{ID: 2, Grants: map[string]string{}})
	empty, err := s.Overview(ctx, none, query)
	if err != nil || empty.Orders != nil || empty.Imports != nil || empty.Inventory != nil {
		t.Fatal("无权限返回业务数据", err)
	}
	query.WarehouseID = 9999
	if _, err = s.Overview(ctx, admin, query); !errors.Is(err, sql.ErrNoRows) {
		t.Fatal("不存在仓库未拒绝", err)
	}
}
