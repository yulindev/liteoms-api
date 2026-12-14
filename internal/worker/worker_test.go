package worker

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"testing"
	"time"

	"github.com/yulindev/liteoms-api/internal/auth"
	"github.com/yulindev/liteoms-api/internal/channel"
	"github.com/yulindev/liteoms-api/internal/identity"
	"github.com/yulindev/liteoms-api/internal/importjob"
	"github.com/yulindev/liteoms-api/internal/order"
	"github.com/yulindev/liteoms-api/internal/testutil"
)

// TestWorkerProcessesAndStops 验证真实后台领取、完成和取消退出，不依赖 HTTP 驱动处理任务。
func TestWorkerProcessesAndStops(t *testing.T) {
	db := testutil.Database(t)
	ctx := context.Background()
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	store, err := (channel.Service{DB: db}).SaveStore(ctx, 0, channel.StoreInput{Code: "WORKER", Name: "工作器演示", Status: "active", WarehouseID: 1})
	if err != nil {
		t.Fatal(err)
	}
	if _, err = (channel.Service{DB: db}).SaveMapping(ctx, store, 0, channel.MappingInput{ExternalSKUCode: "EXT", SKUID: 1}); err != nil {
		t.Fatal(err)
	}
	price, total := int64(100), int64(200)
	raw, _ := json.Marshal(channel.Payload{ExternalOrderNo: "WORKER-1", Status: "new", Currency: "CNY", TotalAmount: &total, Recipient: order.Recipient{Name: "演示人", Phone: "000-000", AddressLine: "虚构地址"}, Items: []channel.ExternalLine{{SKUCode: "EXT", Quantity: 2, Price: &price}}})
	if _, err = (importjob.Service{DB: db}).Submit(ctx, identity.User(auth.User{ID: 1, Grants: testutil.Grants(true)}), importjob.SubmitInput{RequestID: "worker-test", StoreID: store, Orders: []json.RawMessage{raw}}); err != nil {
		t.Fatal(err)
	}
	runCtx, cancel := context.WithCancel(ctx)
	wait := Start(runCtx, db, logger, 2)
	t.Cleanup(func() { cancel(); wait() })
	deadline := time.Now().Add(8 * time.Second)
	for {
		var done int
		if err = db.QueryRow("SELECT COUNT(*) FROM import_job_items WHERE status='succeeded'").Scan(&done); err != nil {
			t.Fatal(err)
		}
		if done == 1 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("后台未完成任务")
		}
		time.Sleep(20 * time.Millisecond)
	}
	cancel()
	exited := make(chan struct{})
	go func() { wait(); close(exited) }()
	select {
	case <-exited:
	case <-time.After(2 * time.Second):
		t.Fatal("工作器未及时退出")
	}
	var count int
	if err = db.QueryRow("SELECT COUNT(*) FROM orders").Scan(&count); err != nil || count != 1 {
		t.Fatalf("订单计数 %d: %v", count, err)
	}
}

// TestDisabledAndCancelled 不启用工作器或已取消时不访问数据库。
func TestDisabledAndCancelled(t *testing.T) {
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	Start(context.Background(), nil, logger, 0)()
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	Start(ctx, nil, logger, 2)()
}
