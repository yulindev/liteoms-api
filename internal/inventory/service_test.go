package inventory

import (
	"bytes"
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/go-sql-driver/mysql"
)

// inventoryDB 创建随机命名的隔离数据库，结束后只删除本测试创建的库。
func inventoryDB(t *testing.T) *sql.DB {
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
		root.Close()
		t.Fatal(err)
	}
	name := "liteoms_inventory_test_" + hex.EncodeToString(random)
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
	for _, file := range []string{"000001_identity_access.up.sql", "000002_dictionaries.up.sql", "000003_products.up.sql", "000004_warehouses.up.sql", "000005_inventory.up.sql", "000006_orders.up.sql", "000007_channels_imports.up.sql"} {
		data, err := os.ReadFile("../../migrations/" + file)
		if err != nil {
			t.Fatal(err)
		}
		for _, statement := range strings.Split(string(data), ";") {
			if strings.TrimSpace(statement) != "" {
				if _, err = db.Exec(statement); err != nil {
					t.Fatal(err)
				}
			}
		}
	}
	for _, statement := range []string{
		"INSERT INTO users (id,username,password_hash,is_super_admin,status) VALUES (1,'admin','test-only',TRUE,'active')",
		"INSERT INTO products (id,product_code,name) VALUES (1,'P1','测试')",
		"INSERT INTO product_skus (id,product_id,sku_code,name,price) VALUES (1,1,'S1','默认',100)",
		"INSERT INTO warehouses (id,code,name) VALUES (1,'W1','测试仓')",
		"INSERT INTO inventory (warehouse_id,sku_id) VALUES (1,1)",
	} {
		if _, err = db.Exec(statement); err != nil {
			t.Fatal(err)
		}
	}
	return db
}

// TestInventoryTransactions 验证提交、重放、无变化盘点、失败回滚和并发写入。
func TestInventoryTransactions(t *testing.T) {
	db := inventoryDB(t)
	ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
	defer cancel()
	// read 检查库存、版本及持久化记录数量。
	read := func(wantStock int64, wantVersion uint64, wantMovements, wantRequests int) {
		t.Helper()
		var stock int64
		var version uint64
		var movements, requests int
		if err := db.QueryRow("SELECT on_hand,version FROM inventory WHERE id=1").Scan(&stock, &version); err != nil {
			t.Fatal(err)
		}
		if err := db.QueryRow("SELECT COUNT(*) FROM inventory_movements").Scan(&movements); err != nil {
			t.Fatal(err)
		}
		if err := db.QueryRow("SELECT COUNT(*) FROM inventory_requests").Scan(&requests); err != nil {
			t.Fatal(err)
		}
		if stock != wantStock || version != wantVersion || movements != wantMovements || requests != wantRequests {
			t.Fatalf("库存=%d 版本=%d 流水=%d 请求=%d", stock, version, movements, requests)
		}
	}
	base := command{RequestID: "receipt", InventoryID: 1, OperatorID: 1, Kind: "receipt", Quantity: 5}
	first, err := execute(ctx, db, base)
	if err != nil {
		t.Fatal(err)
	}
	replay, err := execute(ctx, db, base)
	if err != nil || replay != first {
		t.Fatalf("重放失败 %v %v", replay, err)
	}
	read(5, 1, 1, 1)
	conflict := base
	conflict.Quantity = 9
	if _, err = execute(ctx, db, conflict); !errors.Is(err, errConflict) {
		t.Fatalf("应报告幂等冲突: %v", err)
	}
	adjust := command{RequestID: "adjust", InventoryID: 1, OperatorID: 1, Kind: "adjustment", ReasonCode: "other", Quantity: 3, Version: 1, Reason: "盘点"}
	adjusted, err := execute(ctx, db, adjust)
	if err != nil {
		t.Fatal(err)
	}
	replay, err = execute(ctx, db, adjust)
	if err != nil || replay != adjusted {
		t.Fatalf("盘点重放不能因旧版本失败: %v", err)
	}
	noop := adjust
	noop.RequestID = "noop"
	noop.Version = 2
	if value, err := execute(ctx, db, noop); err != nil || value.Changed {
		t.Fatalf("无变化盘点失败: %v", err)
	}
	read(3, 2, 2, 3)
	stale := adjust
	stale.RequestID = "stale"
	if _, err = execute(ctx, db, stale); err == nil {
		t.Fatal("旧版本未拒绝")
	}
	read(3, 2, 2, 3)
	// 强制流水插入失败，验证已更新库存及请求占用都回滚。
	if _, err = db.Exec("CREATE TRIGGER reject_movement BEFORE INSERT ON inventory_movements FOR EACH ROW SIGNAL SQLSTATE '45000' SET MESSAGE_TEXT='test failure'"); err != nil {
		t.Fatal(err)
	}
	failed := base
	failed.RequestID = "retry-after-rollback"
	if _, err = execute(ctx, db, failed); err == nil {
		t.Fatal("注入错误未失败")
	}
	read(3, 2, 2, 3)
	if _, err = db.Exec("DROP TRIGGER reject_movement"); err != nil {
		t.Fatal(err)
	}
	if _, err = execute(ctx, db, failed); err != nil {
		t.Fatalf("回滚后应允许重试: %v", err)
	}
	read(8, 3, 3, 4)
	// 同一请求并发提交必须全部重放成功。
	run := func(same bool) {
		t.Helper()
		start := make(chan struct{})
		errs := make(chan error, 8)
		var workers sync.WaitGroup
		for i := 0; i < 8; i++ {
			workers.Add(1)
			go func(index int) {
				defer workers.Done()
				<-start
				cmd := base
				cmd.Quantity = 1
				cmd.RequestID = "parallel-same"
				if !same {
					cmd.RequestID = fmt.Sprintf("parallel-%d", index)
				}
				_, err := execute(ctx, db, cmd)
				errs <- err
			}(i)
		}
		close(start)
		workers.Wait()
		close(errs)
		for err := range errs {
			if err != nil {
				t.Errorf("并发事务失败: %v", err)
			}
		}
	}
	run(true)
	read(9, 4, 4, 5)
	run(false)
	read(17, 12, 12, 13)
}

// TestRequestDigestV2Replay 验证 V2 摘要持久化、重放及冲突不会重复写入。
func TestRequestDigestV2Replay(t *testing.T) {
	db := inventoryDB(t) // db 是本测试专用数据库。
	ctx := context.Background()
	cmd := command{RequestID: "v2-receipt", InventoryID: 1, OperatorID: 1, Kind: "receipt", Quantity: 5} // cmd 为 V2 补货。
	first, err := execute(ctx, db, cmd)
	if err != nil {
		t.Fatal(err)
	}
	var stored []byte // stored 是实际写入的新协议摘要。
	if err := db.QueryRow("SELECT request_hash FROM inventory_requests WHERE request_id=?", cmd.RequestID).Scan(&stored); err != nil {
		t.Fatal(err)
	}
	digest := requestDigestV2(cmd)
	if !bytes.Equal(stored, digest[:]) {
		t.Fatal("新记录未使用 V2")
	}
	replay, err := execute(ctx, db, cmd)
	if err != nil || replay != first {
		t.Fatalf("V2 重放=%+v 错误=%v", replay, err)
	}
	cmd.Quantity++
	if _, err := execute(ctx, db, cmd); !errors.Is(err, errConflict) {
		t.Fatalf("V2 内容冲突未拒绝: %v", err)
	}
	// 已存摘要只要不等于 V2 就必须拒绝，不尝试其他摘要协议。
	cmd.Quantity--
	unmatched := make([]byte, 32) // unmatched 模拟不支持或损坏的摘要。
	if _, err := db.Exec("UPDATE inventory_requests SET request_hash=? WHERE request_id=?", unmatched, cmd.RequestID); err != nil {
		t.Fatal(err)
	}
	if _, err := execute(ctx, db, cmd); !errors.Is(err, errConflict) {
		t.Fatalf("未拒绝不匹配摘要: %v", err)
	}
	var stock, movements int64 // stock 和 movements 确认重放未二次写入。
	if err := db.QueryRow("SELECT on_hand FROM inventory WHERE id=1").Scan(&stock); err != nil {
		t.Fatal(err)
	}
	if err := db.QueryRow("SELECT COUNT(*) FROM inventory_movements").Scan(&movements); err != nil {
		t.Fatal(err)
	}
	if stock != 5 || movements != 1 {
		t.Fatalf("重放改变库存=%d 流水=%d", stock, movements)
	}
}
