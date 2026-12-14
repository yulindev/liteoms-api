package importjob

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"github.com/yulindev/liteoms-api/internal/apiutil"
	"github.com/yulindev/liteoms-api/internal/auth"
	"github.com/yulindev/liteoms-api/internal/channel"
	"github.com/yulindev/liteoms-api/internal/identity"
	"github.com/yulindev/liteoms-api/internal/inventory"
	"github.com/yulindev/liteoms-api/internal/order"
	"github.com/yulindev/liteoms-api/internal/testutil"
	"sync"
	"testing"
)

// adminActor 仅对应隔离库的虚构管理员。
func adminActor() identity.Actor {
	return identity.User(auth.User{ID: 1, Grants: testutil.Grants(true)})
}

// payload 为可重复生成的规范化外部事实，成交价与目录价刻意不同。
func payload(no string, quantity int64) channel.Payload {
	price := int64(150)
	total := price * quantity
	return channel.Payload{ExternalOrderNo: no, Status: "new", Currency: "CNY", TotalAmount: &total, Recipient: order.Recipient{Name: "演示人", Phone: "000-00000000", AddressLine: "虚构地址"}, Items: []channel.ExternalLine{{SKUCode: "EXT-1", Quantity: quantity, Price: &price}}}
}

// setup 创建启用店铺与显式 SKU 映射，不改动库存数量。
func setup(t *testing.T) *sql.DB {
	t.Helper()
	db := testutil.Database(t)
	ctx := context.Background()
	store, err := (channel.Service{DB: db}).SaveStore(ctx, 0, channel.StoreInput{Code: "MOCK", Name: "模拟店铺", Status: "active", WarehouseID: 1})
	if err != nil {
		t.Fatal(err)
	}
	if _, err = (channel.Service{DB: db}).SaveMapping(ctx, store, 0, channel.MappingInput{ExternalSKUCode: "EXT-1", SKUID: 1}); err != nil {
		t.Fatal(err)
	}
	return db
}

// submit 通过正式接收用例写任务，原始输入为虚构 JSON。
func submit(t *testing.T, db *sql.DB, key string, values ...channel.Payload) JobRef {
	t.Helper()
	input := SubmitInput{RequestID: key, StoreID: 1, Filename: "demo.json"}
	for _, value := range values {
		raw, _ := json.Marshal(value)
		input.Orders = append(input.Orders, raw)
	}
	result, err := (Service{DB: db}).Submit(context.Background(), adminActor(), input)
	if err != nil {
		t.Fatal(err)
	}
	return result
}

// processOne 取得真实领取令牌后执行，不绕过租约路径。
func processOne(t *testing.T, db *sql.DB) *Claim {
	t.Helper()
	engine := Engine{DB: db}
	claim, err := engine.ClaimNext(context.Background(), "test-worker")
	if err != nil || claim == nil {
		t.Fatalf("无法领取：%v", err)
	}
	if err = engine.Process(context.Background(), *claim); err != nil {
		t.Fatal(err)
	}
	return claim
}

// items 获取某次导入的实时处理状态。
func items(t *testing.T, db *sql.DB, jobID uint64) []ItemView {
	t.Helper()
	page, err := (QueryService{DB: db}).Items(context.Background(), ItemQuery{Page: 1, PageSize: 100, JobID: jobID})
	if err != nil {
		t.Fatal(err)
	}
	return page.Items
}

// assertConsistent 验证外部关联、任务、订单和库存整个链条。
func assertConsistent(t *testing.T, db *sql.DB) {
	t.Helper()
	issues, err := inventory.CheckConsistency(context.Background(), db)
	if err != nil || len(issues) > 0 {
		t.Fatalf("一致性：%v %v", issues, err)
	}
}

// TestPayloadValidation 固定规范化、缺失与零金额、重复外部 SKU、金额校验及结构上限。
func TestPayloadValidation(t *testing.T) {
	value := payload("A", 1)
	normalized, err := value.Normalize()
	if err != nil {
		t.Fatal(err)
	}
	if normalized.Digest() != value.Digest() {
		t.Fatal("规范化摘要不稳定")
	}
	bad := value
	bad.TotalAmount = nil
	if _, err = bad.Normalize(); err == nil {
		t.Fatal("缺失总额未拒绝")
	}
	zero := int64(0)
	free := value
	free.TotalAmount = &zero
	free.Items = []channel.ExternalLine{{SKUCode: "FREE", Quantity: 1, Price: &zero}}
	if _, err = free.Normalize(); err != nil {
		t.Fatal("零元订单应合法")
	}
	bad = value
	bad.Items = append(append([]channel.ExternalLine(nil), value.Items...), value.Items[0])
	if _, err = bad.Normalize(); err == nil {
		t.Fatal("重复外部 SKU 未拒绝")
	}
	total := int64(151)
	bad = value
	bad.TotalAmount = &total
	if _, err = bad.Normalize(); err == nil {
		t.Fatal("金额不一致未拒绝")
	}
	unknown := SubmitInput{RequestID: "x", StoreID: 1, Orders: []json.RawMessage{json.RawMessage(`{"unexpected":true}`)}}
	if _, err = prepare(unknown); err == nil {
		t.Fatal("未知字段未拒绝整批")
	}
	failure := Classify(apiutil.Conflict("sku_mapping_missing", "缺映射"), "resolution")
	if failure.Category != "business" || !failure.NeedsResolution || !failure.Retryable {
		t.Fatal("错误分类不正确")
	}
}

// TestImportLifecycle 验证接收幂等、订单身份去重、内容冲突、外部成交价和系统身份。
func TestImportLifecycle(t *testing.T) {
	db := setup(t)
	job := submit(t, db, "submit", payload("ORDER-1", 3))
	again := submit(t, db, "submit", payload("ORDER-1", 3))
	if again.ID != job.ID {
		t.Fatal("接收幂等失败")
	}
	processOne(t, db)
	result := items(t, db, job.ID)
	if len(result) != 1 || result[0].Status != "succeeded" || result[0].OrderID == nil {
		t.Fatalf("状态 %+v", result)
	}
	detail, err := (order.QueryService{DB: db}).Detail(context.Background(), adminActor(), *result[0].OrderID)
	if err != nil {
		t.Fatal(err)
	}
	if detail.SourceType != "channel" || detail.CreatedBy != nil || detail.TotalAmount != 450 || detail.Items[0].Price != 150 || detail.Events[0].ActorType != "system" {
		t.Fatal("来源快照或身份错误")
	}
	duplicate := submit(t, db, "duplicate-file", payload("ORDER-1", 3))
	if items(t, db, duplicate.ID)[0].Status != "succeeded" {
		t.Fatal("成功订单重复导入未复用")
	}
	conflict := submit(t, db, "conflict", payload("ORDER-1", 4))
	if items(t, db, conflict.ID)[0].Failure.Code != "external_content_conflict" {
		t.Fatal("内容冲突未保留")
	}
	var count int
	if err = db.QueryRow("SELECT COUNT(*) FROM orders").Scan(&count); err != nil || count != 1 {
		t.Fatal("重复创建内部订单")
	}
	input := SubmitInput{RequestID: "submit", StoreID: 1, Orders: []json.RawMessage{}}
	raw, _ := json.Marshal(payload("ORDER-1", 4))
	input.Orders = append(input.Orders, raw)
	if _, err = (Service{DB: db}).Submit(context.Background(), adminActor(), input); err == nil {
		t.Fatal("同请求号异参未拒绝")
	}
	assertConsistent(t, db)
}

// TestResolutionAndBusinessRetry 技术/业务重试沿用原仓库，显式预览重新解析后才切换配置。
func TestResolutionAndBusinessRetry(t *testing.T) {
	db := setup(t)
	ctx := context.Background()
	job := submit(t, db, "blocked", payload("BLOCKED", 11))
	processOne(t, db)
	item := items(t, db, job.ID)[0]
	if item.Status != "blocked" || item.Failure.Code != "insufficient_stock" || item.ResolutionID == nil {
		t.Fatalf("未保留失败解析 %+v", item)
	}
	var version uint64
	if err := db.QueryRow("SELECT version FROM channel_stores WHERE id=1").Scan(&version); err != nil {
		t.Fatal(err)
	}
	if _, err := (channel.Service{DB: db}).SaveStore(ctx, 1, channel.StoreInput{Code: "MOCK", Name: "模拟店铺", Status: "active", WarehouseID: 2, ExpectedVersion: &version}); err != nil {
		t.Fatal(err)
	}
	service := Service{DB: db}
	retry := ActionInput{RequestID: "retry-original", Reason: "确认原解析"}
	action, err := service.Action(ctx, adminActor(), item.ID, "retry", retry)
	if err != nil {
		t.Fatal(err)
	}
	replay, err := service.Action(ctx, adminActor(), item.ID, "retry", retry)
	if err != nil || action.RoundNumber != replay.RoundNumber {
		t.Fatal("人工重试幂等失败")
	}
	processOne(t, db)
	item = items(t, db, job.ID)[0]
	if item.Status != "blocked" || item.Failure.Code != "insufficient_stock" {
		t.Fatal("重试静默切换了仓库")
	}
	preview, err := (channel.QueryService{DB: db}).Preview(ctx, *item.ExternalID)
	if err != nil || preview.Resolution.WarehouseID != 2 {
		t.Fatal("新解析未采用新配置")
	}
	expected := *preview.CurrentResolutionID
	reparse := ActionInput{RequestID: "reparse", Reason: "明确切换到第二仓", ExpectedResolutionID: &expected, PreviewHash: preview.Hash}
	updated, err := service.Action(ctx, adminActor(), item.ID, "reparse", reparse)
	if err != nil || updated.ResolutionID == nil || *updated.ResolutionID == *item.ResolutionID {
		t.Fatalf("重新解析 %v", err)
	}
	processOne(t, db)
	item = items(t, db, job.ID)[0]
	if item.Status != "succeeded" {
		t.Fatalf("新版本未成功 %+v", item)
	}
	var warehouseID uint64
	if err = db.QueryRow("SELECT warehouse_id FROM orders WHERE id=?", *item.OrderID).Scan(&warehouseID); err != nil || warehouseID != 2 {
		t.Fatal("未按新版本创建")
	}
	if _, err = service.Action(ctx, adminActor(), item.ID, "retry", ActionInput{RequestID: "after-success", Reason: "不允许"}); err == nil {
		t.Fatal("成功项还能重试")
	}
	assertConsistent(t, db)
}

// TestMissingMappingAndPreviewConflict 缺映射阻塞，重新解析前校验预览配置没有被其他管理员改变。
func TestMissingMappingAndPreviewConflict(t *testing.T) {
	db := setup(t)
	ctx := context.Background()
	value := payload("MISSING", 1)
	value.Items[0].SKUCode = "NEW"
	job := submit(t, db, "missing", value)
	processOne(t, db)
	item := items(t, db, job.ID)[0]
	if item.Status != "blocked" || !item.Failure.NeedsResolution {
		t.Fatal("缺映射错误不正确")
	}
	if _, err := (Service{DB: db}).Action(ctx, adminActor(), item.ID, "retry", ActionInput{RequestID: "wrong-retry", Reason: "必须重新解析"}); err == nil {
		t.Fatal("缺映射允许直接重试")
	}
	mappingID, err := (channel.Service{DB: db}).SaveMapping(ctx, 1, 0, channel.MappingInput{ExternalSKUCode: "NEW", SKUID: 1})
	if err != nil {
		t.Fatal(err)
	}
	preview, err := (channel.QueryService{DB: db}).Preview(ctx, *item.ExternalID)
	if err != nil {
		t.Fatal(err)
	}
	mappingVersion := uint64(0)
	if _, err = (channel.Service{DB: db}).SaveMapping(ctx, 1, mappingID, channel.MappingInput{ExternalSKUCode: "NEW", SKUID: 2, ExpectedVersion: &mappingVersion}); err != nil {
		t.Fatal(err)
	}
	expected := uint64(0)
	if _, err = (Service{DB: db}).Action(ctx, adminActor(), item.ID, "reparse", ActionInput{RequestID: "stale-preview", Reason: "旧预览", ExpectedResolutionID: &expected, PreviewHash: preview.Hash}); err == nil {
		t.Fatal("过时预览被应用")
	}
	if items(t, db, job.ID)[0].RoundNumber != 1 {
		t.Fatal("失败重新解析改变轮次")
	}
	assertConsistent(t, db)
}

// TestConcurrentImportAndLeaseRecovery 验证多个任务处理同一外部订单、过期租约和旧执行者失效。
func TestConcurrentImportAndLeaseRecovery(t *testing.T) {
	db := setup(t)
	ctx := context.Background()
	first := submit(t, db, "file-a", payload("SAME", 2))
	second := submit(t, db, "file-b", payload("SAME", 2))
	engine := Engine{DB: db}
	a, err := engine.ClaimNext(ctx, "a")
	if err != nil || a == nil {
		t.Fatal(err)
	}
	b, err := engine.ClaimNext(ctx, "b")
	if err != nil || b == nil || a.ItemID == b.ItemID {
		t.Fatal("领取重复")
	}
	var group sync.WaitGroup
	results := make(chan error, 2)
	for _, claim := range []*Claim{a, b} {
		group.Add(1)
		go func(claim Claim) { defer group.Done(); results <- engine.Process(ctx, claim) }(*claim)
	}
	group.Wait()
	close(results)
	for err := range results {
		if err != nil {
			t.Fatal(err)
		}
	}
	if items(t, db, first.ID)[0].Status != "succeeded" || items(t, db, second.ID)[0].Status != "succeeded" {
		t.Fatal("重复外部任务未完成")
	}
	var count int
	if err = db.QueryRow("SELECT COUNT(*) FROM orders").Scan(&count); err != nil || count != 1 {
		t.Fatal("并发重复创建")
	}
	job := submit(t, db, "recover", payload("RECOVER", 1))
	old, err := engine.ClaimNext(ctx, "old")
	if err != nil || old == nil {
		t.Fatal(err)
	}
	if _, err = db.Exec("UPDATE import_job_items SET lease_expires_at=UTC_TIMESTAMP(6)-INTERVAL 1 SECOND WHERE id=?", old.ItemID); err != nil {
		t.Fatal(err)
	}
	current, err := engine.ClaimNext(ctx, "new")
	if err != nil || current == nil || old.Token == current.Token {
		t.Fatal("未回收租约")
	}
	if err = engine.Process(ctx, *old); !errors.Is(err, ErrClaimLost) {
		t.Fatalf("旧执行者仍有效 %v", err)
	}
	if err = engine.Process(ctx, *current); err != nil {
		t.Fatal(err)
	}
	if items(t, db, job.ID)[0].Status != "succeeded" {
		t.Fatal("恢复失败")
	}
	history, err := (QueryService{DB: db}).Attempts(ctx, current.ItemID, 1, 20)
	if err != nil || len(history.Items) != 2 || history.Items[1].Status != "abandoned" {
		t.Fatal("缺少过期执行历史")
	}
	assertConsistent(t, db)
}

// TestTaskResultRollback 故障发生在任务结果保存时，订单、预留和外部关联也必须全部撤销。
func TestTaskResultRollback(t *testing.T) {
	db := setup(t)
	job := submit(t, db, "rollback", payload("ROLLBACK", 2))
	if _, err := db.Exec("CREATE TRIGGER fail_task_result BEFORE UPDATE ON import_job_items FOR EACH ROW BEGIN IF NEW.status='succeeded' THEN SIGNAL SQLSTATE '45000' SET MESSAGE_TEXT='test'; END IF; END"); err != nil {
		t.Fatal(err)
	}
	processOne(t, db)
	item := items(t, db, job.ID)[0]
	if item.Status != "retry_wait" || item.ResolutionID == nil {
		t.Fatalf("技术重试状态错误 %+v", item)
	}
	var count, reserved int
	if err := db.QueryRow("SELECT COUNT(*) FROM orders").Scan(&count); err != nil {
		t.Fatal(err)
	}
	if err := db.QueryRow("SELECT reserved FROM inventory WHERE id=10").Scan(&reserved); err != nil {
		t.Fatal(err)
	}
	if count != 0 || reserved != 0 {
		t.Fatal("业务未完全回滚")
	}
	if _, err := db.Exec("DROP TRIGGER fail_task_result"); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec("UPDATE import_job_items SET next_run_at=UTC_TIMESTAMP(6) WHERE id=?", item.ID); err != nil {
		t.Fatal(err)
	}
	processOne(t, db)
	if items(t, db, job.ID)[0].Status != "succeeded" {
		t.Fatal("技术重试失败")
	}
	assertConsistent(t, db)
}

// TestRetryLimitAndStoreDisable 自动尝试有上限，店铺停用阻塞新执行但不破坏接收幂等。
func TestRetryLimitAndStoreDisable(t *testing.T) {
	db := setup(t)
	ctx := context.Background()
	job := submit(t, db, "limit", payload("LIMIT", 1))
	engine := Engine{DB: db}
	for attempt := 0; attempt < MaxAttempts; attempt++ {
		claim, err := engine.ClaimNext(ctx, "limit")
		if err != nil || claim == nil {
			t.Fatal(err)
		}
		if err = engine.recordFailure(ctx, *claim, Classify(errors.New("simulated"), "test")); err != nil {
			t.Fatal(err)
		}
		if _, err = db.Exec("UPDATE import_job_items SET next_run_at=UTC_TIMESTAMP(6) WHERE id=?", claim.ItemID); err != nil {
			t.Fatal(err)
		}
	}
	item := items(t, db, job.ID)[0]
	if item.Status != "failed" || item.AttemptCount != MaxAttempts || !item.Failure.Retryable {
		t.Fatal("尝试次数未限制")
	}
	if _, err := db.Exec("UPDATE channel_stores SET status='inactive',version=version+1 WHERE id=1"); err != nil {
		t.Fatal(err)
	}
	if repeated := submit(t, db, "limit", payload("LIMIT", 1)); repeated.ID != job.ID {
		t.Fatal("停用阻止合法接收重放")
	}
	raw, _ := json.Marshal(payload("NEW", 1))
	_, err := (Service{DB: db}).Submit(ctx, adminActor(), SubmitInput{RequestID: "disabled", StoreID: 1, Orders: []json.RawMessage{raw}})
	if err == nil {
		t.Fatal("停用店铺接受新文件")
	}
}

// TestBatchPartialSuccess 数据错误只影响本项，其他订单仍可以生成内部单。
func TestBatchPartialSuccess(t *testing.T) {
	db := setup(t)
	valid := payload("VALID", 1)
	bad := payload("BAD", 1)
	amount := int64(999)
	bad.TotalAmount = &amount
	missing := payload("MAPPING", 1)
	missing.Items[0].SKUCode = "NO-MAPPING"
	job := submit(t, db, "batch", valid, bad, missing)
	processOne(t, db)
	processOne(t, db)
	result := items(t, db, job.ID)
	states := map[string]string{}
	for _, item := range result {
		states[item.ExternalOrderNo] = item.Status
	}
	if states["VALID"] != "succeeded" || states["BAD"] != "failed" || states["MAPPING"] != "blocked" {
		t.Fatalf("部分成功错误 %+v", states)
	}
	summary, err := (QueryService{DB: db}).Jobs(context.Background(), JobQuery{Page: 1, PageSize: 20})
	if err != nil || summary.Items[0].Succeeded != 1 || summary.Items[0].Blocked != 1 || summary.Items[0].Failed != 1 {
		t.Fatal("汇总错误")
	}
	assertConsistent(t, db)
}
