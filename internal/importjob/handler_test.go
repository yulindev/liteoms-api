package importjob

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/yulindev/liteoms-api/internal/auth"
	"github.com/yulindev/liteoms-api/internal/channel"
	"github.com/yulindev/liteoms-api/internal/order"
	"golang.org/x/crypto/bcrypt"
)

// TestImportHTTP 通过真实会话验证渠道管理员边界、严格正文、查询和同键重放。
func TestImportHTTP(t *testing.T) {
	db := setup(t)
	hash, err := bcrypt.GenerateFromPassword([]byte("import-test-only"), bcrypt.MinCost)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = db.Exec("UPDATE users SET password_hash=?", hash); err != nil {
		t.Fatal(err)
	}
	gin.SetMode(gin.TestMode)
	router := gin.New()
	authentication := auth.Handler{DB: db}
	authentication.Register(router)
	(Handler{DB: db}).Register(router, authentication)
	(channel.Handler{DB: db}).Register(router, authentication)
	(order.Handler{DB: db}).Register(router, authentication)
	// 请求助手只在隔离库中发送虚构业务内容。
	request := func(method, path string, body []byte, cookie *http.Cookie, status int) *httptest.ResponseRecorder {
		t.Helper()
		req := httptest.NewRequest(method, path, bytes.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		if cookie != nil {
			req.AddCookie(cookie)
		}
		response := httptest.NewRecorder()
		router.ServeHTTP(response, req)
		if response.Code != status {
			t.Fatalf("%s %s: %d want %d: %s", method, path, response.Code, status, response.Body.String())
		}
		return response
	}
	login := func(name string) *http.Cookie {
		t.Helper()
		body, _ := json.Marshal(map[string]string{"username": name, "password": "import-test-only"})
		response := request("POST", "/auth/login", body, nil, 200)
		for _, cookie := range response.Result().Cookies() {
			if cookie.Name == "liteoms_session" {
				return cookie
			}
		}
		t.Fatal("未返回会话")
		return nil
	}
	admin, operator := login("admin"), login("operator")
	for _, path := range []string{"/channel-stores", "/channel-stores/1/sku-mappings", "/external-orders/1", "/external-orders/1/resolutions", "/external-orders/1/resolution-preview", "/import-jobs", "/import-jobs/sample", "/import-jobs/1", "/import-job-items", "/import-job-items/1", "/import-job-items/1/attempts", "/import-job-items/1/actions"} {
		request("GET", path, nil, nil, 401)
		request("GET", path, nil, operator, 403)
	}
	for _, entry := range []struct{ method, path string }{{"POST", "/channel-stores"}, {"PUT", "/channel-stores/1"}, {"POST", "/channel-stores/1/sku-mappings"}, {"PUT", "/channel-stores/1/sku-mappings/1"}, {"POST", "/import-jobs"}, {"POST", "/import-job-items/1/retries"}, {"POST", "/import-job-items/1/resolutions"}} {
		request(entry.method, entry.path, []byte(`{}`), operator, 403)
	}
	request("POST", "/import-jobs", []byte(`{"request_id":"bad","store_id":1,"orders":[],"unknown":true}`), admin, 400)
	request("POST", "/import-jobs", []byte(`{} {}`), admin, 400)
	request("POST", "/import-jobs", []byte(`{"filename":"`+strings.Repeat("x", MaxUploadBytes)+`"}`), admin, 400)
	request("GET", "/import-jobs/sample", nil, admin, 200)
	raw, _ := json.Marshal(payload("HTTP-1", 2))
	body, _ := json.Marshal(SubmitInput{RequestID: "http-submit", StoreID: 1, Filename: "demo.json", Orders: []json.RawMessage{raw}})
	first := request("POST", "/import-jobs", body, admin, 200)
	request("POST", "/import-jobs", body, admin, 200)
	var ref JobRef
	if err = json.Unmarshal(first.Body.Bytes(), &ref); err != nil {
		t.Fatal(err)
	}
	processOne(t, db)
	item := items(t, db, ref.ID)[0]
	if item.Status != "succeeded" {
		t.Fatal(item)
	}
	for _, path := range []string{"/channel-stores", "/channel-stores/1/sku-mappings", "/import-jobs", fmt.Sprintf("/import-jobs/%d", ref.ID), "/import-job-items?status=succeeded", fmt.Sprintf("/import-job-items/%d", item.ID), fmt.Sprintf("/import-job-items/%d/attempts", item.ID), fmt.Sprintf("/import-job-items/%d/actions", item.ID), fmt.Sprintf("/external-orders/%d", *item.ExternalID), fmt.Sprintf("/external-orders/%d/resolutions", *item.ExternalID)} {
		request("GET", path, nil, admin, 200)
	}
	request("GET", fmt.Sprintf("/orders/%d", *item.OrderID), nil, operator, 403)
	request("GET", fmt.Sprintf("/orders/%d", *item.OrderID), nil, admin, 200)
	request("GET", "/import-job-items?status=unknown", nil, admin, 400)
	request("GET", "/import-job-items?page_size=101", nil, admin, 400)
	var timezone string
	var seconds int
	if err = db.QueryRowContext(context.Background(), "SELECT @@session.time_zone,ABS(TIMESTAMPDIFF(SECOND,CURRENT_TIMESTAMP,UTC_TIMESTAMP))").Scan(&timezone, &seconds); err != nil || timezone != "+00:00" || seconds != 0 {
		t.Fatalf("数据库会话不是 UTC: %s %d %v", timezone, seconds, err)
	}
	assertConsistent(t, db)
}
