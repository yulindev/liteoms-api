package inventory

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/yulindev/liteoms-api/internal/auth"
)

// TestInventoryHTTP 使用真实会话和数据库验证写接口及查询响应。
func TestInventoryHTTP(t *testing.T) {
	db := inventoryDB(t)
	if _, err := db.Exec("INSERT INTO users (id,username,password_hash,status) VALUES (2,'operator','test-only','active')"); err != nil {
		t.Fatal(err)
	}
	// 显式授予只读能力，继续验证可查询但不可补货、盘点的边界。
	for _, statement := range []string{
		"INSERT INTO roles(id,code,name) VALUES(3,'inventory-viewer','库存只读')",
		"INSERT INTO role_permissions(role_id,permission_code) VALUES(3,'inventory:read')",
		"INSERT INTO user_roles(user_id,role_id) VALUES(2,3)",
	} {
		if _, err := db.Exec(statement); err != nil {
			t.Fatal(err)
		}
	}
	for i, token := range []string{"http-admin", "http-operator"} {
		hash := sha256.Sum256([]byte(token))
		if _, err := db.Exec("INSERT INTO sessions (token_hash,user_id,expires_at) VALUES (?,?,UTC_TIMESTAMP()+INTERVAL 1 HOUR)", hash[:], i+1); err != nil {
			t.Fatal(err)
		}
	}
	router := gin.New()
	(Handler{DB: db}).Register(router, auth.Handler{DB: db})
	request := func(method, path, body, token string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(method, path, bytes.NewBufferString(body))
		if token != "" {
			req.AddCookie(&http.Cookie{Name: "liteoms_session", Value: token})
		}
		recorder := httptest.NewRecorder()
		router.ServeHTTP(recorder, req)
		return recorder
	}
	check := func(method, path, body, token string, status int, code string) *httptest.ResponseRecorder {
		t.Helper()
		rec := request(method, path, body, token)
		if rec.Code != status {
			t.Fatalf("%s %s: %d %s", method, path, rec.Code, rec.Body.String())
		}
		if code != "" {
			var failure struct {
				Code string `json:"code"`
			}
			if json.Unmarshal(rec.Body.Bytes(), &failure) != nil || failure.Code != code {
				t.Fatalf("错误码: %s", rec.Body.String())
			}
		}
		return rec
	}
	path := "/inventory/1/receipts"
	body := `{"request_id":"http-receipt","quantity":5}`
	check("POST", path, body, "", 401, "")
	check("POST", path, body, "http-operator", 403, "")
	first := check("POST", path, body, "http-admin", 200, "")
	replay := check("POST", path, body, "http-admin", 200, "")
	if first.Body.String() != replay.Body.String() {
		t.Fatal("重放结果不同")
	}
	check("POST", path, `{"request_id":"http-receipt","quantity":6}`, "http-admin", 409, "idempotency_conflict")
	for _, bad := range []string{`{}`, `{"request_id":"bad","quantity":0}`, `{"request_id":"bad","quantity":1.5}`, `{"request_id":"bad","quantity":1,"extra":true}`, `{"request_id":"中文","quantity":1}`, body + " {}"} {
		check("POST", path, bad, "http-admin", 400, "invalid_request")
	}
	check("POST", "/inventory/999/receipts", body, "http-admin", 404, "inventory_not_found")
	adjust := `{"request_id":"http-adjust","reason_code":"other","target_on_hand":3,"version":1,"reason":"盘点"}`
	check("POST", "/inventory/1/adjustments", adjust, "http-admin", 200, "")
	check("POST", "/inventory/1/adjustments", adjust, "http-admin", 200, "")
	check("POST", "/inventory/1/adjustments", `{"request_id":"stale-http","reason_code":"other","target_on_hand":2,"version":1,"reason":"盘点"}`, "http-admin", 409, "inventory_version_conflict")
	check("POST", "/inventory/1/adjustments", `{"request_id":"missing-version","reason_code":"other","target_on_hand":2,"reason":"盘点"}`, "http-admin", 400, "invalid_request")
	check("POST", "/inventory/1/adjustments", `{"request_id":"noop-http","reason_code":"other","target_on_hand":3,"version":2,"reason":"盘点"}`, "http-admin", 200, "")
	check("GET", "/inventory?sku_code=S1", "", "http-operator", 200, "")
	movements := check("GET", "/inventory/1/movements", "", "http-operator", 200, "")
	var list struct {
		Total int `json:"total"`
	}
	if err := json.Unmarshal(movements.Body.Bytes(), &list); err != nil || list.Total != 2 {
		t.Fatalf("流水数量: %s", movements.Body.String())
	}
	// 预留库存下限由服务端再次检查，失败请求不改变库存。
	if _, err := db.Exec("UPDATE inventory SET reserved=2 WHERE id=1"); err != nil {
		t.Fatal(err)
	}
	check("POST", "/inventory/1/adjustments", `{"request_id":"reserved-http","reason_code":"other","target_on_hand":1,"version":2,"reason":"盘点"}`, "http-admin", 409, "reserved_stock_conflict")
	// 服务异常不得泄漏内部 SQL 或数据库报错。
	if _, err := db.Exec("CREATE TRIGGER http_reject BEFORE INSERT ON inventory_movements FOR EACH ROW SIGNAL SQLSTATE '45000' SET MESSAGE_TEXT='secret-internal'"); err != nil {
		t.Fatal(err)
	}
	failed := check("POST", path, `{"request_id":"failure-http","quantity":1}`, "http-admin", 500, "internal_error")
	if bytes.Contains(failed.Body.Bytes(), []byte("secret-internal")) {
		t.Fatal("数据库错误泄漏")
	}
}
