package dictionary_test

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"github.com/gin-gonic/gin"
	"github.com/yulindev/liteoms-api/internal/auth"
	"github.com/yulindev/liteoms-api/internal/dictionary"
	"github.com/yulindev/liteoms-api/internal/identity"
	"github.com/yulindev/liteoms-api/internal/order"
	"github.com/yulindev/liteoms-api/internal/testutil"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync"
	"testing"
)

// pointer 构造明确提供的字段，空字符串和零排序也是合法完整输入。
func pointer[T any](v T) *T { return &v }

// TestManagementHTTP 验证管理写协议、未知字段拒绝、归属和历史重放。
func TestManagementHTTP(t *testing.T) {
	db := testutil.Database(t)
	hash := sha256.Sum256([]byte("dictionary-http"))
	if _, err := db.Exec("INSERT INTO sessions(token_hash,user_id,expires_at) VALUES(?,1,UTC_TIMESTAMP()+INTERVAL 1 HOUR)", hash[:]); err != nil {
		t.Fatal(err)
	}
	router := gin.New()
	(dictionary.Handler{DB: db}).Register(router, auth.Handler{DB: db})
	// do 只通过真实认证Cookie操作，不绕过路由权限。
	do := func(method, path, body string) *httptest.ResponseRecorder {
		r := httptest.NewRequest(method, path, strings.NewReader(body))
		r.Header.Set("Content-Type", "application/json")
		r.AddCookie(&http.Cookie{Name: "liteoms_session", Value: "dictionary-http"})
		w := httptest.NewRecorder()
		router.ServeHTTP(w, r)
		return w
	}
	body := `{"request_id":"http-create","code":"http_reason","name":"HTTP原因","description":"","sort_order":0}`
	first := do("POST", "/dictionary-types", body)
	if first.Code != 200 {
		t.Fatal(first.Code, first.Body.String())
	}
	var result dictionary.MutationResult
	if err := json.Unmarshal(first.Body.Bytes(), &result); err != nil {
		t.Fatal(err)
	}
	repeat := do("POST", "/dictionary-types", body)
	if repeat.Code != 200 || repeat.Body.String() != first.Body.String() {
		t.Fatal("HTTP重放不一致", repeat.Code)
	}
	path := "/dictionary-types/" + strconv.FormatUint(result.Type.ID, 10)
	for _, bad := range []string{`{"request_id":"bad-source","code":"bad","name":"x","description":"","sort_order":0,"source":"builtin"}`, `{"request_id":"bad-actor","code":"bad","name":"x","description":"","sort_order":0,"operator_id":1}`} {
		if w := do("POST", "/dictionary-types", bad); w.Code != 400 {
			t.Fatal("敏感或未知字段未拒绝", w.Code)
		}
	}
	if w := do("PUT", path, `{"request_id":"missing-version","name":"x","description":"","sort_order":0}`); w.Code != 400 {
		t.Fatal(w.Code)
	}
	status := do("PUT", path+"/status", `{"request_id":"http-disable","expected_version":0,"status":"inactive"}`)
	if status.Code != 200 {
		t.Fatal(status.Code, status.Body.String())
	}
	if w := do("PUT", path+"/status", `{"request_id":"stale-status","expected_version":0,"status":"active"}`); w.Code != 409 {
		t.Fatal("旧版本未拒绝", w.Code)
	}
	if w := do("GET", path+"/items/1", ""); w.Code != 404 {
		t.Fatal("错误父子归属未拒绝", w.Code)
	}
}

// createType 构造自定义类型，来源不能由请求指定。
func createType(key, code string) dictionary.Input {
	return dictionary.Input{RequestID: key, Code: pointer(code), Name: pointer("测试类型"), Description: pointer(""), SortOrder: pointer(0)}
}

// TestDictionaryTransactions 验证幂等、归属、版本、停用、历史快照以及不变更时不生成审计。
func TestDictionaryTransactions(t *testing.T) {
	db := testutil.Database(t)
	ctx := context.Background()
	s := dictionary.Service{DB: db}
	input := createType("type-create", "custom_reason")
	first, err := s.Save(ctx, 1, 0, 0, false, input)
	if err != nil {
		t.Fatal(err)
	}
	again, err := s.Save(ctx, 1, 0, 0, false, input)
	if err != nil || again.Type.ID != first.Type.ID {
		t.Fatal(again, err)
	}
	input.Name = pointer("不同内容")
	if _, err = s.Save(ctx, 1, 0, 0, false, input); err == nil {
		t.Fatal("复用请求内容未拒绝")
	}
	edit := dictionary.Input{RequestID: "edit", Name: pointer("新名称"), Description: pointer(""), SortOrder: pointer(0), ExpectedVersion: pointer(first.Type.Version)}
	updated, err := s.Save(ctx, 1, 0, first.Type.ID, false, edit)
	if err != nil {
		t.Fatal(err)
	}
	edit.RequestID = "stale"
	if _, err = s.Save(ctx, 1, 0, first.Type.ID, false, edit); err == nil {
		t.Fatal("旧版本未拒绝")
	}
	edit.RequestID = "noop"
	edit.ExpectedVersion = pointer(updated.Type.Version)
	noop, err := s.Save(ctx, 1, 0, first.Type.ID, false, edit)
	if err != nil || noop.Revision != updated.Revision {
		t.Fatal(noop, err)
	}
	var audits int
	if err = db.QueryRow("SELECT COUNT(*) FROM dictionary_audit_logs").Scan(&audits); err != nil || audits != 2 {
		t.Fatal(audits, err)
	}
	snap, tag, err := s.Snapshot(ctx, "user:1")
	if err != nil || len(snap.Types) != 3 || !dictionary.MatchesETag(tag, tag) {
		t.Fatal(snap, tag, err)
	}
	user := identity.User(auth.User{ID: 2, Grants: testutil.Grants(false)})
	created, err := (order.Service{DB: db}).CreateManual(ctx, user, order.CreateInput{RequestID: "order", WarehouseID: 1, Recipient: order.Recipient{Name: "演示", Phone: "000000", AddressLine: "虚构地址"}, Items: []order.LineInput{{SKUID: 1, Quantity: 1}}})
	if err != nil {
		t.Fatal(err)
	}
	detail, err := (order.QueryService{DB: db}).Detail(ctx, user, created.Order.ID)
	if err != nil {
		t.Fatal(err)
	}
	cancel := order.FulfillmentInput{RequestID: "cancel", ExpectedVersion: pointer(created.Order.Version), Reason: "用户取消", ReasonCode: "customer_request", Items: []order.FulfillmentLine{{OrderItemID: detail.Items[0].ID, Quantity: 1}}}
	cancelled, err := (order.Service{DB: db}).Fulfill(ctx, user, created.Order.ID, "cancel", cancel)
	if err != nil || cancelled.Document.ReasonLabelSnapshot != "客户主动取消" {
		t.Fatal(cancelled, err)
	}
	var typeID, itemID uint64
	if err = db.QueryRow("SELECT t.id,i.id FROM dictionary_types t JOIN dictionary_items i ON i.type_id=t.id WHERE t.code='order_cancel_reason' AND i.code='customer_request'").Scan(&typeID, &itemID); err != nil {
		t.Fatal(err)
	}
	disabled, err := s.Save(ctx, 1, typeID, itemID, true, dictionary.Input{RequestID: "disable", Status: pointer("inactive"), ExpectedVersion: pointer(uint64(0))})
	if err != nil {
		t.Fatal(err)
	}
	if _, err = s.Detail(ctx, first.Type.ID, itemID); err == nil {
		t.Fatal("跨类型读取未拒绝")
	}
	replay, err := (order.Service{DB: db}).Fulfill(ctx, user, created.Order.ID, "cancel", cancel)
	if err != nil || replay.Document.ReasonLabelSnapshot != "客户主动取消" {
		t.Fatal(replay, err)
	}
	if _, err = s.Save(ctx, 1, typeID, itemID, true, dictionary.Input{RequestID: "disable", Status: pointer("inactive"), ExpectedVersion: pointer(uint64(0))}); err != nil {
		t.Fatal(err)
	}
	if disabled.Revision == snap.Revision {
		t.Fatal("停用未改变快照版本")
	}
}

// TestSnapshotHTTP 鉴权先于 304，管理越权拒绝，空启用类型必须出现在快照中。
func TestSnapshotHTTP(t *testing.T) {
	db := testutil.Database(t)
	for id, token := range []string{"dict-admin", "dict-operator"} {
		hash := sha256.Sum256([]byte(token))
		if _, err := db.Exec("INSERT INTO sessions(token_hash,user_id,expires_at) VALUES(?,?,UTC_TIMESTAMP()+INTERVAL 1 HOUR)", hash[:], id+1); err != nil {
			t.Fatal(err)
		}
	}
	r := gin.New()
	(dictionary.Handler{DB: db}).Register(r, auth.Handler{DB: db})
	get := func(path, token, etag string) *httptest.ResponseRecorder {
		req := httptest.NewRequest("GET", path, nil)
		req.AddCookie(&http.Cookie{Name: "liteoms_session", Value: token})
		req.Header.Set("If-None-Match", etag)
		out := httptest.NewRecorder()
		r.ServeHTTP(out, req)
		return out
	}
	first := get("/dictionaries/snapshot", "dict-operator", "")
	if first.Code != 200 {
		t.Fatal(first.Code, first.Body.String())
	}
	tag := first.Header().Get("ETag")
	if tag == "" || get("/dictionaries/snapshot", "dict-operator", tag).Code != 304 || get("/dictionaries/snapshot", "", tag).Code != 401 || get("/dictionary-types", "dict-operator", "").Code != 403 {
		t.Fatal("快照权限或条件请求不正确")
	}
	var out dictionary.Snapshot
	if err := json.Unmarshal(first.Body.Bytes(), &out); err != nil || len(out.Types) != 2 {
		t.Fatal(out, err)
	}
}

// TestConcurrentSnapshots 并发管理与读取中，版本和类型数量必须来自同一快照。
func TestConcurrentSnapshots(t *testing.T) {
	db := testutil.Database(t)
	s := dictionary.Service{DB: db}
	ctx := context.Background()
	var wg sync.WaitGroup
	fail := make(chan error, 2)
	wg.Add(1)
	go func() {
		defer wg.Done()
		for i := 0; i < 10; i++ {
			if _, err := s.Save(ctx, 1, 0, 0, false, createType(fmt.Sprint("r", i), fmt.Sprint("test_", i))); err != nil {
				fail <- err
				return
			}
		}
	}()
	for i := 0; i < 20; i++ {
		snap, _, err := s.Snapshot(ctx, "scope")
		if err != nil {
			t.Fatal(err)
		}
		revision, _ := strconv.Atoi(snap.Revision)
		if len(snap.Types) != revision+1 {
			t.Fatal("版本与数据不一致", snap.Revision, len(snap.Types))
		}
	}
	wg.Wait()
	close(fail)
	for err := range fail {
		t.Fatal(err)
	}
}
