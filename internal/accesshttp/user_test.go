package accesshttp

import (
	"bytes"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"github.com/yulindev/liteoms-api/internal/testutil"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
	_ "github.com/go-sql-driver/mysql"
	"github.com/yulindev/liteoms-api/internal/auth"
)

// TestUserLifecycle 使用本地数据库验证业务员管理和会话撤销。
func TestUserLifecycle(t *testing.T) {
	db := testutil.Database(t)
	var adminID uint64 // adminID 是已有管理员的标识。
	if err := db.QueryRow("SELECT id FROM users WHERE is_super_admin=TRUE AND status='active'").Scan(&adminID); err != nil {
		t.Fatal(err)
	}
	random := make([]byte, 24) // random 用于生成独立账号和会话。
	if _, err := rand.Read(random); err != nil {
		t.Fatal(err)
	}
	username := "test_" + hex.EncodeToString(random[:12]) // username 是测试业务员账号。
	token := hex.EncodeToString(random)                   // token 是测试管理员会话凭证。
	digest := sha256.Sum256([]byte(token))                // digest 是会话凭证摘要。
	if _, err := db.Exec("INSERT INTO sessions (token_hash,user_id,expires_at) VALUES (?,?,UTC_TIMESTAMP(6) + INTERVAL 1 HOUR)", digest[:], adminID); err != nil {
		t.Fatal(err)
	}
	router := gin.New()                    // router 注册真实认证和用户管理路由。
	authentication := auth.Handler{DB: db} // authentication 使用真实数据库会话。
	authentication.Register(router)
	(Handler{DB: db}).Register(router, authentication)
	request := func(method, path, body string, cookie *http.Cookie) *httptest.ResponseRecorder {
		r := httptest.NewRequest(method, path, bytes.NewBufferString(body))
		if cookie != nil {
			r.AddCookie(cookie)
		}
		w := httptest.NewRecorder()
		router.ServeHTTP(w, r)
		return w
	} // request 发送带可选会话的测试请求。
	adminCookie := &http.Cookie{Name: "liteoms_session", Value: token} // adminCookie 是测试管理员的会话。
	if response := request("GET", "/users", "", nil); response.Code != 401 {
		t.Fatalf("未登录状态码 %d", response.Code)
	}
	body := fmt.Sprintf(`{"request_id":"create-user","username":%q,"display_name":"测试用户","password":"test-password"}`, username) // body 是业务员创建请求。
	response := request("POST", "/users", body, adminCookie)                                                                     // response 是创建响应。
	if response.Code != 200 {
		t.Fatalf("创建状态码 %d: %s", response.Code, response.Body.String())
	}
	var created struct {
		ID uint64 `json:"id"`
	} // created 包含新建用户 ID。
	if err := json.Unmarshal(response.Body.Bytes(), &created); err != nil || created.ID == 0 {
		t.Fatal("创建响应无效")
	}
	if response := request("POST", "/users", body, adminCookie); response.Code != 200 {
		t.Fatalf("重复账号状态码 %d", response.Code)
	}
	loginBody := fmt.Sprintf(`{"username":%q,"password":"test-password"}`, username)
	login := request("POST", "/auth/login", loginBody, nil) // login 是业务员登录响应。
	if login.Code != 200 || len(login.Result().Cookies()) != 1 {
		t.Fatalf("登录状态码 %d", login.Code)
	}
	operatorCookie := login.Result().Cookies()[0] // operatorCookie 是业务员会话。
	if response := request("GET", "/users", "", operatorCookie); response.Code != 403 {
		t.Fatalf("越权状态码 %d", response.Code)
	}
	if response := request("GET", "/users?keyword="+username, "", adminCookie); response.Code != 200 || !bytes.Contains(response.Body.Bytes(), []byte(username)) {
		t.Fatalf("查询失败 %d", response.Code)
	}
	path := fmt.Sprintf("/users/%d", created.ID) // path 是测试用户的管理路径。
	if response := request("PUT", path+"/status", `{"request_id":"disable-user","version":1,"status":"disabled"}`, adminCookie); response.Code != 200 {
		t.Fatalf("禁用状态码 %d", response.Code)
	}
	if response := request("GET", "/auth/me", "", operatorCookie); response.Code != 401 {
		t.Fatalf("禁用会话状态码 %d", response.Code)
	}
	if response := request("PUT", path+"/status", `{"request_id":"enable-user","version":2,"status":"active"}`, adminCookie); response.Code != 200 {
		t.Fatalf("启用状态码 %d", response.Code)
	}
	login = request("POST", "/auth/login", loginBody, nil)
	if login.Code != 200 {
		t.Fatalf("重新登录状态码 %d", login.Code)
	}
	operatorCookie = login.Result().Cookies()[0]
	if response := request("DELETE", path, `{"request_id":"delete-user","version":3}`, adminCookie); response.Code != 200 {
		t.Fatalf("删除状态码 %d", response.Code)
	}
	if response := request("GET", "/auth/me", "", operatorCookie); response.Code != 401 {
		t.Fatalf("删除会话状态码 %d", response.Code)
	}
	if response := request("GET", "/users?keyword="+username, "", adminCookie); response.Code != 200 || bytes.Contains(response.Body.Bytes(), []byte(username)) {
		t.Fatal("已删除用户仍显示在列表中")
	}
	// 新创建操作使用新幂等键，同键重放不代表重复创建账号。
	recreateBody := strings.Replace(body, "create-user", "recreate-user", 1)
	if response := request("POST", "/users", recreateBody, adminCookie); response.Code != 409 {
		t.Fatalf("已删除账号重复创建状态码 %d", response.Code)
	}
}
