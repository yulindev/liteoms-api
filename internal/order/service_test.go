package order

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"github.com/gin-gonic/gin"
	"github.com/go-sql-driver/mysql"
	"github.com/yulindev/liteoms-api/internal/auth"
	"github.com/yulindev/liteoms-api/internal/inventory"
	"github.com/yulindev/liteoms-api/internal/product"
	"github.com/yulindev/liteoms-api/internal/warehouse"
	"net/http/httptest"
	"os"
	"strings"
	"sync"
	"testing"
)

// orderDB 在随机隔离库应用完整迁移，清理只删除本次创建的随机数据库。
func orderDB(t *testing.T) *sql.DB {
	t.Helper()
	dsn := os.Getenv("LITEOMS_TEST_DSN")
	if dsn == "" {
		t.Skip("未设置 LITEOMS_TEST_DSN")
	}
	cfg, err := mysql.ParseDSN(dsn)
	if err != nil {
		t.Fatal(err)
	}
	root, err := sql.Open("mysql", cfg.FormatDSN())
	if err != nil {
		t.Fatal(err)
	}
	random := make([]byte, 12)
	if _, err = rand.Read(random); err != nil {
		t.Fatal(err)
	}
	name := "liteoms_order_test_" + hex.EncodeToString(random)
	if _, err = root.Exec("CREATE DATABASE `" + name + "` CHARACTER SET utf8mb4"); err != nil {
		root.Close()
		t.Fatal(err)
	}
	t.Cleanup(func() {
		defer root.Close()
		if _, err := root.Exec("DROP DATABASE `" + name + "`"); err != nil {
			t.Error(err)
		}
	})
	cfg.DBName = name
	db, err := sql.Open("mysql", cfg.FormatDSN())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	db.SetMaxOpenConns(16)
	files, err := os.ReadDir("../../migrations")
	if err != nil {
		t.Fatal(err)
	}
	for _, file := range files {
		if !strings.HasSuffix(file.Name(), ".up.sql") {
			continue
		}
		data, e := os.ReadFile("../../migrations/" + file.Name())
		if e != nil {
			t.Fatal(e)
		}
		for _, sqlText := range strings.Split(string(data), ";") {
			if strings.TrimSpace(sqlText) != "" {
				if _, err = db.Exec(sqlText); err != nil {
					t.Fatalf("%s: %v", file.Name(), err)
				}
			}
		}
	}
	for _, sqlText := range []string{
		"INSERT INTO users(id,username,password_hash,role,status) VALUES(1,'admin','test','admin','active'),(2,'operator','test','operator','active'),(3,'other','test','operator','active')",
		"INSERT INTO warehouses(id,code,name) VALUES(1,'W1','一仓'),(2,'W2','二仓')",
		"UPDATE warehouse_settings SET default_warehouse_id=1 WHERE id=1",
		"INSERT INTO products(id,product_code,name,status) VALUES(1,'P1','商品','active')",
		"INSERT INTO product_skus(id,product_id,sku_code,name,price) VALUES(1,1,'S1','大',100),(2,1,'S2','小',200)",
		"INSERT INTO inventory(id,warehouse_id,sku_id,on_hand) VALUES(10,1,1,10),(20,1,2,0),(30,2,1,100)",
	} {
		if _, err = db.Exec(sqlText); err != nil {
			t.Fatal(err)
		}
	}
	return db
}

// createCommand 创建可信测试命令，默认使用操作员的第一仓订单。
func createCommand(key string, quantity int64) Command {
	return Command{Actor: auth.User{ID: 2, Role: "operator"}, Kind: "create", Input: Input{RequestID: key, WarehouseID: 1, Items: []LineInput{{1, quantity}}}}
}

// TestCommandRules 验证重复 SKU、数量边界和摘要规范化不修改原输入。
func TestCommandRules(t *testing.T) {
	c := createCommand("x", 1)
	c.Input.Items = []LineInput{{2, 1}, {1, 1}}
	normalized, err := c.Validate()
	if err != nil || c.Input.Items[0].SKUID != 2 {
		t.Fatal("规范化修改调用方")
	}
	other := c
	other.Input.Items = []LineInput{{1, 1}, {2, 1}}
	other, _ = other.Validate()
	if normalized.digest() != other.digest() {
		t.Fatal("明细顺序影响摘要")
	}
	c.Input.Items = []LineInput{{1, 1}, {1, 1}}
	if _, err = c.Validate(); err == nil {
		t.Fatal("重复 SKU 未拒绝")
	}
	c = createCommand("x", 100001)
	if _, err = c.Validate(); err == nil {
		t.Fatal("数量越界未拒绝")
	}
}

// TestOrderTransactions 覆盖预留、跨仓隔离、幂等、取消、发货、版本与回滚。
func TestOrderTransactions(t *testing.T) {
	db := orderDB(t)
	s := Service{db}
	ctx := context.Background()
	check := func(onHand, reserved, version int64) {
		t.Helper()
		var a, b, v int64
		if err := db.QueryRow("SELECT on_hand,reserved,version FROM inventory WHERE id=10").Scan(&a, &b, &v); err != nil || a != onHand || b != reserved || v != version {
			t.Fatalf("库存 %d %d %d: %v", a, b, v, err)
		}
	}
	first, err := s.Execute(ctx, createCommand("create", 3))
	if err != nil {
		t.Fatal(err)
	}
	check(10, 3, 1)
	replay, err := s.Execute(ctx, createCommand("create", 3))
	if err != nil || replay != first {
		t.Fatalf("重放: %v", err)
	}
	check(10, 3, 1)
	if _, err = s.Execute(ctx, createCommand("create", 4)); err == nil {
		t.Fatal("未拒绝同键异参")
	}
	multi := createCommand("multi", 1)
	multi.Input.Items = append(multi.Input.Items, LineInput{2, 1})
	if _, err = s.Execute(ctx, multi); err == nil {
		t.Fatal("整单不足未拒绝")
	}
	check(10, 3, 1)
	if _, err = s.Execute(ctx, createCommand("cross-warehouse", 8)); err == nil {
		t.Fatal("借用了其他仓库存")
	}
	cancel := Command{Actor: auth.User{ID: 2, Role: "operator"}, Kind: "cancel", OrderID: first.ID, Input: Input{RequestID: "cancel", Reason: "客户取消"}}
	if _, err = s.Execute(ctx, cancel); err != nil {
		t.Fatal(err)
	}
	check(10, 0, 2)
	cancel.Input.RequestID = "cancel-again"
	if _, err = s.Execute(ctx, cancel); err != nil {
		t.Fatal(err)
	}
	check(10, 0, 2)
	second, err := s.Execute(ctx, createCommand("second", 4))
	if err != nil {
		t.Fatal(err)
	}
	ship := Command{Actor: auth.User{ID: 1, Role: "admin"}, Kind: "ship", OrderID: second.ID, Input: Input{RequestID: "ship"}}
	if _, err = s.Execute(ctx, ship); err != nil {
		t.Fatal(err)
	}
	check(6, 0, 4)
	ship.Input.RequestID = "ship-again"
	if _, err = s.Execute(ctx, ship); err != nil {
		t.Fatal(err)
	}
	check(6, 0, 4)
	ship.OrderID = first.ID
	ship.Input.RequestID = "ship-cancelled"
	if _, err = s.Execute(ctx, ship); err == nil {
		t.Fatal("已取消仍可发货")
	}
	// 事件写入失败须回滚整个创建，随后同请求号可重试。
	if _, err = db.Exec("CREATE TRIGGER fail_order_event BEFORE INSERT ON order_events FOR EACH ROW SIGNAL SQLSTATE '45000' SET MESSAGE_TEXT='test'"); err != nil {
		t.Fatal(err)
	}
	if _, err = s.Execute(ctx, createCommand("rollback", 1)); err == nil {
		t.Fatal("注入失败未生效")
	}
	check(6, 0, 4)
	if _, err = db.Exec("DROP TRIGGER fail_order_event"); err != nil {
		t.Fatal(err)
	}
	if _, err = s.Execute(ctx, createCommand("rollback", 1)); err != nil {
		t.Fatal(err)
	}
	check(6, 1, 5)
	issues, err := inventory.CheckConsistency(ctx, db)
	if err != nil || len(issues) != 0 {
		t.Fatalf("一致性 %v %v", issues, err)
	}
}

// TestOrderConcurrency 验证同键并发、最后一份库存竞争以及取消和发货竞争。
func TestOrderConcurrency(t *testing.T) {
	db := orderDB(t)
	s := Service{db}
	ctx := context.Background()
	var wg sync.WaitGroup
	results := make(chan error, 8)
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func() { defer wg.Done(); _, err := s.Execute(ctx, createCommand("same", 1)); results <- err }()
	}
	wg.Wait()
	close(results)
	for err := range results {
		if err != nil {
			t.Fatal(err)
		}
	}
	var count int
	if err := db.QueryRow("SELECT COUNT(*) FROM orders").Scan(&count); err != nil || count != 1 {
		t.Fatal("同键产生多个订单")
	}
	results = make(chan error, 2)
	for i := 0; i < 2; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			_, err := s.Execute(ctx, createCommand(fmt.Sprintf("last-%d", i), 9))
			results <- err
		}(i)
	}
	wg.Wait()
	close(results)
	success := 0
	for err := range results {
		if err == nil {
			success++
		}
	}
	if success != 1 {
		t.Fatalf("竞争成功数 %d", success)
	}
	var id uint64
	if err := db.QueryRow("SELECT id FROM orders ORDER BY id DESC LIMIT 1").Scan(&id); err != nil {
		t.Fatal(err)
	}
	results = make(chan error, 2)
	for _, kind := range []string{"cancel", "ship"} {
		wg.Add(1)
		go func(kind string) {
			defer wg.Done()
			cmd := Command{Actor: auth.User{ID: 1, Role: "admin"}, Kind: kind, OrderID: id, Input: Input{RequestID: kind}}
			if kind == "cancel" {
				cmd.Input.Reason = "取消"
			}
			_, err := s.Execute(ctx, cmd)
			results <- err
		}(kind)
	}
	wg.Wait()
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
	issues, err := inventory.CheckConsistency(ctx, db)
	if err != nil || len(issues) > 0 {
		t.Fatalf("一致性 %v %v", issues, err)
	}
}

// TestBusinessHTTP 通过真实会话验证权限、严格正文、仓库停用和商品停售后重放。
func TestBusinessHTTP(t *testing.T) {
	db := orderDB(t)
	gin.SetMode(gin.TestMode)
	r := gin.New()
	a := auth.Handler{DB: db}
	(Handler{db}).Register(r, a)
	(warehouse.Handler{DB: db}).Register(r, a)
	(inventory.Handler{DB: db}).Register(r, a)
	(product.Handler{DB: db}).Register(r, a)
	for id := 1; id <= 3; id++ {
		hash := sha256.Sum256([]byte(fmt.Sprint(id)))
		if _, err := db.Exec("INSERT INTO sessions(token_hash,user_id,expires_at) VALUES(?,?,UTC_TIMESTAMP()+INTERVAL 1 HOUR)", hash[:], id); err != nil {
			t.Fatal(err)
		}
	}
	request := func(method, path, body string, user int, status int) *httptest.ResponseRecorder {
		t.Helper()
		req := httptest.NewRequest(method, path, strings.NewReader(body))
		req.Header.Set("Cookie", fmt.Sprintf("liteoms_session=%d", user))
		rec := httptest.NewRecorder()
		r.ServeHTTP(rec, req)
		if rec.Code != status {
			t.Fatalf("%s %s: %d %s", method, path, rec.Code, rec.Body.String())
		}
		return rec
	}
	created := request("POST", "/orders", `{"request_id":"http","warehouse_id":1,"items":[{"sku_id":1,"quantity":2}]}`, 2, 200)
	var order Summary
	if err := json.Unmarshal(created.Body.Bytes(), &order); err != nil {
		t.Fatal(err)
	}
	path := fmt.Sprintf("/orders/%d", order.ID)
	request("GET", path, "", 3, 403)
	request("GET", path, "", 2, 200)
	request("POST", path+"/shipments", `{"request_id":"no"}`, 2, 403)
	request("POST", "/orders", `{"request_id":"bad","unknown":true}`, 2, 400)
	request("PUT", "/warehouses/1/status", `{"status":"inactive"}`, 1, 409)
	request("PUT", "/warehouses/2/default", "", 1, 200)
	request("PUT", "/warehouses/1/status", `{"status":"inactive"}`, 1, 200)
	request("PUT", "/products/1/status", `{"status":"inactive"}`, 1, 200)
	request("POST", "/orders", `{"request_id":"http","warehouse_id":1,"items":[{"sku_id":1,"quantity":2}]}`, 2, 200)
	request("POST", "/orders", `{"request_id":"new","warehouse_id":1,"items":[{"sku_id":1,"quantity":2}]}`, 2, 409)
	request("POST", "/inventory/10/receipts", `{"request_id":"receipt","quantity":1}`, 1, 409)
	request("POST", path+"/shipments", `{"request_id":"http-ship"}`, 1, 200)
	request("GET", path, "", 1, 200)
	request("GET", "/inventory?warehouse_id=2", "", 2, 200)
	// 新仓库与全局 SKU 的维护不会隐式建库存，入仓重复提交保持零库存。
	request("POST", "/warehouses", `{"code":"W3","name":"三仓"}`, 2, 403)
	request("POST", "/warehouses", `{"code":"W3","name":"三仓"}`, 1, 200)
	request("PUT", "/warehouses/3", `{"code":"OTHER","name":"新名称"}`, 1, 400)
	request("PUT", "/warehouses/3", `{"code":"W3","name":"第三仓"}`, 1, 200)
	request("POST", "/products/1/skus", `{"sku_code":"S3","name":"第三规格","price":300,"status":"active"}`, 1, 200)
	request("PUT", "/products/1/skus/3", `{"sku_code":"S3","name":"第三规格改","price":350,"status":"inactive"}`, 1, 200)
	request("GET", "/products/1/skus", "", 2, 200)
	request("GET", "/skus?keyword=S3", "", 2, 200)
	request("POST", "/inventory", `{"warehouse_id":3,"sku_id":3}`, 1, 200)
	request("POST", "/inventory", `{"warehouse_id":3,"sku_id":3}`, 1, 200)
	var count, onHand int64
	if err := db.QueryRow("SELECT COUNT(*),COALESCE(SUM(on_hand),0) FROM inventory WHERE warehouse_id=3 AND sku_id=3").Scan(&count, &onHand); err != nil || count != 1 || onHand != 0 {
		t.Fatalf("入仓不应重复或初始化数量：%d %d %v", count, onHand, err)
	}
}

// TestMigrationRoundTrip 验证新业务迁移按依赖反向回滚后可以重新从目录基线建立。
func TestMigrationRoundTrip(t *testing.T) {
	db := orderDB(t)
	for _, name := range []string{"000005_orders.down.sql", "000004_inventory.down.sql", "000003_products.down.sql", "000003_products.up.sql", "000004_inventory.up.sql", "000005_orders.up.sql"} {
		data, err := os.ReadFile("../../migrations/" + name)
		if err != nil {
			t.Fatal(err)
		}
		for _, statement := range strings.Split(string(data), ";") {
			if strings.TrimSpace(statement) != "" {
				if _, err = db.Exec(statement); err != nil {
					t.Fatalf("%s: %v", name, err)
				}
			}
		}
	}
	issues, err := inventory.CheckConsistency(context.Background(), db)
	if err != nil || len(issues) > 0 {
		t.Fatalf("迁移后检查: %v %v", issues, err)
	}
}

// TestShipmentRollbackAndSnapshot 验证发货流水失败时全部回滚，价格快照不随目录修改。
func TestShipmentRollbackAndSnapshot(t *testing.T) {
	db := orderDB(t)
	ctx := context.Background()
	service := Service{DB: db}
	created, err := service.Execute(ctx, createCommand("snapshot", 2))
	if err != nil {
		t.Fatal(err)
	}
	if _, err = db.Exec("UPDATE product_skus SET price=999,name='新规格' WHERE id=1"); err != nil {
		t.Fatal(err)
	}
	var price int64
	var name string
	if err = db.QueryRow("SELECT price,sku_name FROM order_items WHERE order_id=?", created.ID).Scan(&price, &name); err != nil || price != 100 || name != "大" {
		t.Fatalf("快照改变: %d %s %v", price, name, err)
	}
	if _, err = db.Exec("CREATE TRIGGER fail_shipment_movement BEFORE INSERT ON inventory_movements FOR EACH ROW SIGNAL SQLSTATE '45000' SET MESSAGE_TEXT='test'"); err != nil {
		t.Fatal(err)
	}
	ship := Command{Actor: auth.User{ID: 1, Role: "admin"}, Kind: "ship", OrderID: created.ID, Input: Input{RequestID: "rollback-ship"}}
	if _, err = service.Execute(ctx, ship); err == nil {
		t.Fatal("发货未触发注入失败")
	}
	var onHand, reserved, shipments int64
	var state string
	if err = db.QueryRow("SELECT on_hand,reserved FROM inventory WHERE id=10").Scan(&onHand, &reserved); err != nil {
		t.Fatal(err)
	}
	if err = db.QueryRow("SELECT status FROM orders WHERE id=?", created.ID).Scan(&state); err != nil {
		t.Fatal(err)
	}
	if err = db.QueryRow("SELECT COUNT(*) FROM shipments").Scan(&shipments); err != nil {
		t.Fatal(err)
	}
	if onHand != 10 || reserved != 2 || state != "pending" || shipments != 0 {
		t.Fatalf("发货未完全回滚: %d %d %s %d", onHand, reserved, state, shipments)
	}
	if _, err = db.Exec("DROP TRIGGER fail_shipment_movement"); err != nil {
		t.Fatal(err)
	}
	if _, err = service.Execute(ctx, ship); err != nil {
		t.Fatal(err)
	}
	issues, err := inventory.CheckConsistency(ctx, db)
	if err != nil || len(issues) > 0 {
		t.Fatalf("检查: %v %v", issues, err)
	}
}
