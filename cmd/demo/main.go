// demo 在明确限定的本地演示库重建业务表并生成样例，保留用户及会话。
package main

import (
	"context"
	"database/sql"
	"flag"
	"fmt"
	"github.com/yulindev/liteoms-api/internal/access"
	"github.com/yulindev/liteoms-api/internal/auth"
	"github.com/yulindev/liteoms-api/internal/config"
	"github.com/yulindev/liteoms-api/internal/database"
	"github.com/yulindev/liteoms-api/internal/identity"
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
	if err = database.CheckSchema(ctx, db); err != nil {
		log.Fatal("请先迁移到当前授权结构，再执行演示业务重建")
	}
	var actor auth.User
	if err = db.QueryRowContext(ctx, "SELECT id,username,is_super_admin FROM users WHERE is_super_admin=TRUE AND status='active' ORDER BY id LIMIT 1").Scan(&actor.ID, &actor.Username, &actor.SuperAdmin); err != nil {
		log.Fatal("请先完成身份表迁移并初始化管理员")
	}
	actor.Grants, err = access.LoadGrants(ctx, db, actor.ID, actor.SuperAdmin)
	if err != nil {
		log.Fatal("无法读取管理员能力")
	}
	// 先核对迁移源存在，避免文件缺失时开始破坏性操作。
	migrations := []string{"000003_products.up.sql", "000004_inventory.up.sql", "000005_orders.up.sql", "000006_channels.up.sql", "000007_dictionaries.up.sql"}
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
	fmt.Printf("本地业务库已重建，迁移版本 %d；已保留账号，生成两个仓库、多 SKU、模拟店铺映射、补货流水和部分发货订单；一致性检查通过。\n", database.ExpectedSchemaVersion)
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
	// 外部事实与解析存在双向引用，在删除前解除当前版本外键。
	var resolutionFK int
	if err := db.QueryRowContext(ctx, "SELECT COUNT(*) FROM information_schema.REFERENTIAL_CONSTRAINTS WHERE CONSTRAINT_SCHEMA=DATABASE() AND CONSTRAINT_NAME='external_resolution_fk'").Scan(&resolutionFK); err != nil {
		return err
	}
	if resolutionFK > 0 {
		if _, err := db.ExecContext(ctx, "ALTER TABLE external_orders DROP FOREIGN KEY external_resolution_fk"); err != nil {
			return err
		}
	}
	tables := []string{"dictionary_audit_logs", "dictionary_requests", "dictionary_items", "dictionary_types", "dictionary_state", "import_actions", "import_requests", "import_attempts", "import_job_items", "import_jobs", "external_order_resolutions", "external_orders", "channel_sku_mappings", "channel_stores", "order_requests", "order_events", "reservation_events", "order_cancellation_items", "order_cancellations", "order_recipients", "shipment_items", "shipments", "inventory_reservations", "order_items", "orders", "inventory_requests", "inventory_movements", "inventory", "warehouse_settings", "warehouses", "product_skus", "products"}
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
	if _, err = tx.ExecContext(ctx, "INSERT INTO schema_migrations(version,dirty) VALUES(?,0)", database.ExpectedSchemaVersion); err != nil {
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
		"INSERT INTO channel_stores(id,code,name,warehouse_id) VALUES(1,'MOCK-SHOP','模拟演示店铺',1)",
		"INSERT INTO channel_sku_mappings(store_id,external_sku_code,sku_id) VALUES(1,'MOCK-WHITE',1),(1,'MOCK-BLACK',2)",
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
	// 演示通过正式应用服务创建和部分履约，不直接修改预留事实。
	service := order.Service{DB: db}
	created, err := service.CreateManual(ctx, identity.User(actor), order.CreateInput{RequestID: "demo-order-1", WarehouseID: 1, CustomerReference: "虚构演示客户", Remark: "可继续部分取消或分批发货", Recipient: order.Recipient{Name: "演示收货人", Phone: "000-00000000", AddressLine: "虚构演示地址 1 号"}, Items: []order.LineInput{{SKUID: 1, Quantity: 5}, {SKUID: 2, Quantity: 3}}})
	if err != nil {
		return err
	}
	detail, err := (order.QueryService{DB: db}).Detail(ctx, identity.User(actor), created.Order.ID)
	if err != nil {
		return err
	}
	version := uint64(0)
	_, err = service.Fulfill(ctx, identity.User(actor), created.Order.ID, "ship", order.FulfillmentInput{RequestID: "demo-partial-ship", ExpectedVersion: &version, Items: []order.FulfillmentLine{{OrderItemID: detail.Items[0].ID, Quantity: 2}}, CarrierName: "模拟承运商", TrackingNo: "DEMO-TRACK-001"})
	return err
}
