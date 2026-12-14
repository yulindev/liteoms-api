// Package testutil 只供测试建立随机隔离 MySQL，不重置应用演示库。
package testutil

import (
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"github.com/go-sql-driver/mysql"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

// Database 应用全部迁移并种入虚构管理员、操作员、两仓与不同库存 ID 的固定测试目录。
func Database(t *testing.T) *sql.DB {
	t.Helper()
	dsn := os.Getenv("LITEOMS_TEST_DSN")
	if dsn == "" {
		t.Skip("未设置 LITEOMS_TEST_DSN")
	}
	cfg, err := mysql.ParseDSN(dsn)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Params == nil {
		cfg.Params = make(map[string]string)
	}
	cfg.Params["time_zone"] = "'+00:00'"
	root, err := sql.Open("mysql", cfg.FormatDSN())
	if err != nil {
		t.Fatal(err)
	}
	random := make([]byte, 12)
	if _, err = rand.Read(random); err != nil {
		root.Close()
		t.Fatal(err)
	}
	name := "liteoms_test_" + hex.EncodeToString(random)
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
	_, source, _, _ := runtime.Caller(0)
	directory := filepath.Join(filepath.Dir(source), "..", "..", "migrations")
	files, err := os.ReadDir(directory)
	if err != nil {
		t.Fatal(err)
	}
	for _, file := range files {
		if strings.HasSuffix(file.Name(), ".up.sql") {
			Apply(t, db, filepath.Join(directory, file.Name()))
		}
	}
	for _, statement := range []string{
		"INSERT INTO users(id,username,display_name,password_hash,is_super_admin,status) VALUES(1,'admin','管理员','test',TRUE,'active'),(2,'operator','业务员','test',FALSE,'active'),(3,'other','其他业务员','test',FALSE,'active')",
		"INSERT INTO user_roles(user_id,role_id) VALUES(2,1),(3,1)",
		"INSERT INTO warehouses(id,code,name) VALUES(1,'W1','一仓'),(2,'W2','二仓')",
		"UPDATE warehouse_settings SET default_warehouse_id=1 WHERE id=1",
		"INSERT INTO products(id,product_code,name,status) VALUES(1,'P1','商品','active')",
		"INSERT INTO product_skus(id,product_id,sku_code,name,price) VALUES(1,1,'S1','大',100),(2,1,'S2','小',200)",
		"INSERT INTO inventory(id,warehouse_id,sku_id,on_hand) VALUES(10,1,1,10),(20,1,2,0),(30,2,1,100)",
		// 测试初始库存也遵守零入仓及有来源补货规则，版本仍为夹具约定值。
		"INSERT INTO inventory_movements(inventory_id,type,quantity_change,before_on_hand,after_on_hand,operator_id,reason) VALUES(10,'receipt',10,0,10,1,'虚构初始补货'),(30,'receipt',100,0,100,1,'虚构初始补货')",
	} {
		if _, err = db.Exec(statement); err != nil {
			t.Fatal(err)
		}
	}
	return db
}

// Apply 执行仓库自维护的迁移文件并保留语句错误，不忽略迁移失败。
func Apply(t *testing.T, db *sql.DB, file string) {
	t.Helper()
	body, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	for _, statement := range strings.Split(string(body), ";") {
		if strings.TrimSpace(statement) != "" {
			if _, err = db.Exec(statement); err != nil {
				t.Fatalf("%s: %v", filepath.Base(file), err)
			}
		}
	}
}
