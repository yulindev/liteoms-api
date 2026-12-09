// demo 在明确限定的本地演示库重建业务表并生成样例，保留用户及会话。
package main

import (
	"context"
	"database/sql"
	"flag"
	"fmt"
	"github.com/yulindev/liteoms-api/internal/auth"
	"github.com/yulindev/liteoms-api/internal/config"
	"github.com/yulindev/liteoms-api/internal/database"
	"github.com/yulindev/liteoms-api/internal/inventory"
	"github.com/yulindev/liteoms-api/internal/order"
	"log"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// main 要求显式 -reset，仅接受 127.0.0.1:3306/liteoms_dev，禁止通用数据库删除。
func main() {
	reset := flag.Bool("reset", false, "清空本地商品、仓库、库存和订单并重建演示数据；保留账号")
	flag.Parse()
	cfg, err := config.Load()
	if err != nil {
		log.Fatal(err)
	}
	if !*reset || cfg.DatabaseAddress != "127.0.0.1:3306" || cfg.DatabaseName != "liteoms_dev" {
		log.Fatal("仅允许显式 -reset 重建本地 127.0.0.1:3306/liteoms_dev")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()
	db, err := database.Open(ctx, cfg)
	if err != nil {
		log.Fatal(err)
	}
	defer db.Close()
	var actor auth.User
	if err = db.QueryRowContext(ctx, "SELECT id,username,role FROM users WHERE role='admin' AND status='active' ORDER BY id LIMIT 1").Scan(&actor.ID, &actor.Username, &actor.Role); err != nil {
		log.Fatal("请先完成身份表迁移并初始化管理员")
	}
	// 先核对迁移源存在，避免文件缺失时开始破坏性操作。
	migrations := []string{"000003_products.up.sql", "000004_inventory.up.sql", "000005_orders.up.sql"}
	contents := make([]string, 0, len(migrations))
	for _, name := range migrations {
		data, e := os.ReadFile(filepath.Join("migrations", name))
		if e != nil {
			log.Fatal(e)
		}
		contents = append(contents, string(data))
	}
	if err = rebuild(ctx, db, contents); err != nil {
		log.Fatal("业务表重建失败，schema_migrations 保持 dirty，请修复后重新执行：", err)
	}
	if err = seed(ctx, db, actor); err != nil {
		log.Fatal("样例生成失败：", err)
	}
	issues, err := inventory.CheckConsistency(ctx, db)
	if err != nil || len(issues) > 0 {
		log.Fatal("一致性检查失败：", issues, err)
	}
	fmt.Println("本地业务库已重建，迁移版本 5；已保留账号，生成两个仓库、多 SKU、补货流水和待发货订单；一致性检查通过。")
}

// rebuild 按依赖顺序删除已授权的演示业务表；MySQL DDL 不可整体回滚，执行期间服务应停止。
func rebuild(ctx context.Context, db *sql.DB, contents []string) error {
	if _, err := db.ExecContext(ctx, "UPDATE schema_migrations SET dirty=1"); err != nil {
		return err
	}
	// 旧版库存流水没有 shipment 外键，先探测而不是忽略任意 SQL 错误。
	var foreignKey int
	if err := db.QueryRowContext(ctx, "SELECT COUNT(*) FROM information_schema.REFERENTIAL_CONSTRAINTS WHERE CONSTRAINT_SCHEMA=DATABASE() AND TABLE_NAME='inventory_movements' AND CONSTRAINT_NAME='movements_shipment_fk'").Scan(&foreignKey); err != nil {
		return err
	}
	if foreignKey > 0 {
		if _, err := db.ExecContext(ctx, "ALTER TABLE inventory_movements DROP FOREIGN KEY movements_shipment_fk"); err != nil {
			return err
		}
	}
	tables := []string{"order_requests", "order_events", "reservation_events", "shipment_items", "shipments", "inventory_reservations", "order_items", "orders", "inventory_requests", "inventory_movements", "inventory", "warehouse_settings", "warehouses", "product_skus", "products"}
	for _, table := range tables {
		if _, err := db.ExecContext(ctx, "DROP TABLE IF EXISTS "+table); err != nil {
			return err
		}
	}
	for _, content := range contents {
		for _, statement := range strings.Split(content, ";") {
			if strings.TrimSpace(statement) != "" {
				if _, err := db.ExecContext(ctx, statement); err != nil {
					return err
				}
			}
		}
	}
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err = tx.ExecContext(ctx, "DELETE FROM schema_migrations"); err != nil {
		return err
	}
	if _, err = tx.ExecContext(ctx, "INSERT INTO schema_migrations(version,dirty) VALUES(5,0)"); err != nil {
		return err
	}
	return tx.Commit()
}

// seed 在事务中写演示目录与有来源的初始补货，再通过正式订单服务建立预留。
func seed(ctx context.Context, db *sql.DB, actor auth.User) error {
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	statements := []string{
		"INSERT INTO warehouses(id,code,name) VALUES(1,'WH-SH','上海演示仓'),(2,'WH-HZ','杭州演示仓')",
		"UPDATE warehouse_settings SET default_warehouse_id=1 WHERE id=1",
		"INSERT INTO products(id,product_code,name,status) VALUES(1,'DEMO-CUP','演示保温杯','active')",
		"INSERT INTO product_skus(id,product_id,sku_code,name,price) VALUES(1,1,'CUP-WHITE','白色 500ml',9900),(2,1,'CUP-BLACK','黑色 500ml',10900)",
		"INSERT INTO inventory(id,warehouse_id,sku_id) VALUES(1,1,1),(2,1,2),(3,2,1),(4,2,2)",
	}
	for _, statement := range statements {
		if _, err = tx.ExecContext(ctx, statement); err != nil {
			return err
		}
	}
	for id := 1; id <= 4; id++ {
		if _, err = tx.ExecContext(ctx, "UPDATE inventory SET on_hand=100,version=1 WHERE id=?", id); err != nil {
			return err
		}
		if _, err = tx.ExecContext(ctx, "INSERT INTO inventory_movements(inventory_id,type,quantity_change,before_on_hand,after_on_hand,operator_id,reason) VALUES(?,'receipt',100,0,100,?,'演示初始化补货')", id, actor.ID); err != nil {
			return err
		}
	}
	if err = tx.Commit(); err != nil {
		return err
	}
	_, err = (order.Service{DB: db}).Execute(ctx, order.Command{Actor: actor, Kind: "create", Input: order.Input{RequestID: "demo-order-1", WarehouseID: 1, CustomerReference: "演示客户", Remark: "用于验证取消或整单发货", Items: []order.LineInput{{SKUID: 1, Quantity: 2}, {SKUID: 2, Quantity: 1}}}})
	return err
}
