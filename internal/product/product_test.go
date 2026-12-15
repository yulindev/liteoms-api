package product

import (
	"bytes"
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/go-sql-driver/mysql"
	"github.com/yulindev/liteoms-api/internal/auth"
)

// TestProductLifecycle 使用隔离数据库验证权限、事务、筛选和状态变更。
func TestProductLifecycle(t *testing.T) {
	dsn := os.Getenv("LITEOMS_TEST_DSN")
	if dsn == "" {
		t.Skip("未设置 LITEOMS_TEST_DSN")
	}
	cfg, err := mysql.ParseDSN(dsn)
	if err != nil {
		t.Fatal(err)
	}
	db, err := sql.Open("mysql", cfg.FormatDSN())
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	random := make([]byte, 8)
	if _, err = rand.Read(random); err != nil {
		t.Fatal(err)
	}
	name := "liteoms_test_" + hex.EncodeToString(random)
	if _, err = db.Exec("CREATE DATABASE `" + name + "` CHARACTER SET utf8mb4"); err != nil {
		t.Fatal(err)
	}
	defer func() {
		if _, err := db.Exec("DROP DATABASE `" + name + "`"); err != nil {
			t.Error(err)
		}
	}()
	cfg.DBName = name
	testDB, err := sql.Open("mysql", cfg.FormatDSN())
	if err != nil {
		t.Fatal(err)
	}
	defer testDB.Close()
	migration, err := os.ReadFile("../../migrations/000003_products.up.sql")
	if err != nil {
		t.Fatal(err)
	}
	for _, statement := range strings.Split(string(migration), ";") {
		if strings.TrimSpace(statement) != "" {
			if _, err = testDB.Exec(statement); err != nil {
				t.Fatal(err)
			}
		}
	}
	for _, statement := range []string{
		"CREATE TABLE users (id BIGINT UNSIGNED PRIMARY KEY,username VARCHAR(64),status VARCHAR(20), display_name VARCHAR(100) NOT NULL DEFAULT '', is_super_admin BOOLEAN NOT NULL DEFAULT FALSE)",
		"CREATE TABLE roles(id BIGINT UNSIGNED PRIMARY KEY,code VARCHAR(64),name VARCHAR(100),status VARCHAR(20))",
		"CREATE TABLE user_roles(user_id BIGINT UNSIGNED,role_id BIGINT UNSIGNED)",
		"CREATE TABLE role_permissions(role_id BIGINT UNSIGNED,permission_code VARCHAR(64),data_scope VARCHAR(10))",
		"INSERT INTO roles VALUES(1,'viewer','查看商品','active')",
		"INSERT INTO user_roles VALUES(2,1)",
		"INSERT INTO role_permissions VALUES(1,'product:read',''),(1,'sku:read','')",
		"CREATE TABLE sessions (token_hash BINARY(32) PRIMARY KEY,user_id BIGINT UNSIGNED,expires_at DATETIME)",
		"INSERT INTO users(id,username,status,display_name,is_super_admin) VALUES(1,'admin','active','管理员',TRUE),(2,'operator','active','业务员',FALSE)",
	} {
		if _, err = testDB.Exec(statement); err != nil {
			t.Fatal(err)
		}
	}
	// 先建立仓库，再建立依赖用户、仓库和 SKU 的库存结构。
	warehouseMigration, err := os.ReadFile("../../migrations/000004_warehouses.up.sql")
	if err != nil {
		t.Fatal(err)
	}
	for _, statement := range strings.Split(string(warehouseMigration), ";") {
		if strings.TrimSpace(statement) != "" {
			if _, err = testDB.Exec(statement); err != nil {
				t.Fatal(err)
			}
		}
	}

	inventoryMigration, err := os.ReadFile("../../migrations/000005_inventory.up.sql")
	if err != nil {
		t.Fatal(err)
	}
	for _, statement := range strings.Split(string(inventoryMigration), ";") {
		if strings.TrimSpace(statement) != "" {
			if _, err = testDB.Exec(statement); err != nil {
				t.Fatal(err)
			}
		}
	}
	for i, token := range []string{"test-admin", "test-operator"} {
		digest := sha256.Sum256([]byte(token))
		if _, err = testDB.Exec("INSERT INTO sessions VALUES (?,?,UTC_TIMESTAMP()+INTERVAL 1 HOUR)", digest[:], i+1); err != nil {
			t.Fatal(err)
		}
	}
	router := gin.New()
	(Handler{DB: testDB}).Register(router, auth.Handler{DB: testDB})
	request := func(method, path, body, token string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(method, path, bytes.NewBufferString(body))
		if token != "" {
			req.AddCookie(&http.Cookie{Name: "liteoms_session", Value: token})
		}
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, req)
		return rec
	}
	body := `{"product_code":"P001","name":"测试商品","description":"描述","sku_code":"S001","price":1234}`
	check := func(w *httptest.ResponseRecorder, expected int) {
		t.Helper()
		if w.Code != expected {
			t.Fatalf("状态 %d，期望 %d，响应 %s", w.Code, expected, w.Body.String())
		}
	}
	check(request("GET", "/products", "", ""), 401)
	check(request("POST", "/products", body, "test-operator"), 403)
	check(request("POST", "/products", body, "test-admin"), 201)
	var inventoryCount int
	if err := testDB.QueryRow("SELECT COUNT(*) FROM inventory i JOIN product_skus s ON s.id=i.sku_id WHERE s.sku_code='S001' AND i.on_hand=0 AND i.reserved=0").Scan(&inventoryCount); err != nil || inventoryCount != 0 {
		t.Fatalf("商品创建不应自动建库存: %d %v", inventoryCount, err)
	}
	check(request("POST", "/products", body, "test-admin"), 409)
	check(request("POST", "/products", `{"product_code":"P002","name":"测试","sku_code":"S001","price":0}`, "test-admin"), 409)
	var count int
	if err = testDB.QueryRow("SELECT COUNT(*) FROM products WHERE product_code='P002'").Scan(&count); err != nil || count != 0 {
		t.Fatalf("SKU 冲突后商品事务未回滚: %d %v", count, err)
	}
	response := request("GET", "/products?name=测试&status=draft", "", "test-operator")
	check(response, 200)
	var list struct {
		Items []row `json:"items"`
		Total int   `json:"total"`
	}
	if err = json.Unmarshal(response.Body.Bytes(), &list); err != nil || list.Total != 1 || len(list.Items) != 1 {
		t.Fatalf("列表响应错误：%s %v", response.Body.String(), err)
	}
	id := list.Items[0].ID
	path := fmt.Sprintf("/products/%d", id)
	check(request("GET", path, "", "test-operator"), 200)
	check(request("PUT", path, `{"product_code":"P001","name":"新名称","sku_code":"S001","price":5678}`, "test-admin"), 200)
	check(request("PUT", path, `{"product_code":"P001","name":"新名称","sku_code":"S001","price":5678}`, "test-operator"), 403)
	check(request("PUT", path, `{"product_code":"P001","name":"新名称","sku_code":"S001","price":5678}`, "test-admin"), 200)
	check(request("PUT", path, `{"product_code":"P003","name":"新名称","sku_code":"S001","price":5678}`, "test-admin"), 400)
	check(request("PUT", path+"/status", `{"status":"active"}`, "test-admin"), 200)
	check(request("PUT", path+"/status", `{"status":"active"}`, "test-admin"), 200)
	response = request("GET", path, "", "test-operator")
	check(response, 200)
	var product row
	if err = json.Unmarshal(response.Body.Bytes(), &product); err != nil || product.Name != "新名称" || product.Price != 5678 || product.Status != "active" {
		t.Fatalf("更新结果错误: %s %v", response.Body.String(), err)
	}
	check(request("GET", "/products/999", "", "test-operator"), 404)
	check(request("POST", "/products", `{"product_code":"bad","name":"x","sku_code":"bad","price":-1}`, "test-admin"), 400)
	// 回滚仅作用于本测试创建的隔离数据库。
	inventoryDown, err := os.ReadFile("../../migrations/000005_inventory.down.sql")
	if err != nil {
		t.Fatal(err)
	}
	for _, statement := range strings.Split(string(inventoryDown), ";") {
		if strings.TrimSpace(statement) != "" {
			if _, err = testDB.Exec(statement); err != nil {
				t.Fatal(err)
			}
		}
	}

	warehouseDown, err := os.ReadFile("../../migrations/000004_warehouses.down.sql")
	if err != nil {
		t.Fatal(err)
	}
	for _, statement := range strings.Split(string(warehouseDown), ";") {
		if strings.TrimSpace(statement) != "" {
			if _, err = testDB.Exec(statement); err != nil {
				t.Fatal(err)
			}
		}
	}
	down, err := os.ReadFile("../../migrations/000003_products.down.sql")
	if err != nil {
		t.Fatal(err)
	}
	for _, statement := range strings.Split(string(down), ";") {
		if strings.TrimSpace(statement) != "" {
			if _, err = testDB.Exec(statement); err != nil {
				t.Fatal(err)
			}
		}
	}
}
