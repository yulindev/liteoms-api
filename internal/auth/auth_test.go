package auth

import (
	"bytes"
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"net/http"
	"net/http/httptest"
	"os"
	"testing"

	"github.com/gin-gonic/gin"
	_ "github.com/go-sql-driver/mysql"
	"golang.org/x/crypto/bcrypt"
)

// TestRequireRole 验证角色匹配和缺少认证信息时的处理。
func TestRequireRole(t *testing.T) {
	// router 使用测试用户信息验证角色中间件。
	router := gin.New()
	router.GET("/admin", func(c *gin.Context) {
		c.Set(currentUserKey, User{ID: 1, Username: "tester", Role: "admin"})
		c.Next()
	}, RequireRole("admin"), func(c *gin.Context) { c.Status(http.StatusNoContent) })
	router.GET("/missing", RequireRole("admin"), func(c *gin.Context) { c.Status(http.StatusNoContent) })
	// response 保存各条测试路由的响应。
	response := httptest.NewRecorder()
	router.ServeHTTP(response, httptest.NewRequest(http.MethodGet, "/admin", nil))
	if response.Code != http.StatusNoContent {
		t.Fatalf("管理员状态码: %d", response.Code)
	}
	response = httptest.NewRecorder()
	router.ServeHTTP(response, httptest.NewRequest(http.MethodGet, "/missing", nil))
	if response.Code != http.StatusUnauthorized {
		t.Fatalf("缺少用户状态码: %d", response.Code)
	}
}

// TestLoginLifecycle 使用独立测试账号验证真实数据库中的登录和退出。
func TestLoginLifecycle(t *testing.T) {
	// dsn 指向已迁移的测试数据库，未设置时跳过集成测试。
	dsn := os.Getenv("LITEOMS_TEST_DSN")
	if dsn == "" {
		t.Skip("未设置 LITEOMS_TEST_DSN")
	}
	// db 是测试使用的连接池。
	db, err := sql.Open("mysql", dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	// randomName 用随机后缀避免与真实账号冲突。
	randomName := make([]byte, 12)
	if _, err := rand.Read(randomName); err != nil {
		t.Fatal(err)
	}
	// username 和 password 是只用于本次测试的账号。
	username, password := "test_"+hex.EncodeToString(randomName), "testing-password"
	// hash 是测试密码的安全哈希。
	hash, err := bcrypt.GenerateFromPassword([]byte(password), bcrypt.MinCost)
	if err != nil {
		t.Fatal(err)
	}
	// result 用于获取新建用户 ID，以便只清理测试数据。
	result, err := db.Exec("INSERT INTO users (username, password_hash, role, status) VALUES (?, ?, 'operator', 'active')", username, string(hash))
	if err != nil {
		t.Fatal(err)
	}
	// id 是本次测试创建的用户 ID。
	id, err := result.LastInsertId()
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if _, err := db.Exec("DELETE FROM users WHERE id = ? AND username = ?", id, username); err != nil {
			t.Errorf("清理测试用户失败: %v", err)
		}
	}()
	// router 注册待验证的身份接口。
	router := gin.New()
	(Handler{DB: db}).Register(router)
	// protected 是仅供管理员访问的测试路由。
	protected := router.Group("/test", (Handler{DB: db}).Authenticate())
	protected.GET("/admin", RequireRole("admin"), func(c *gin.Context) { c.Status(http.StatusNoContent) })
	// anonymous 验证未登录请求被认证中间件拒绝。
	anonymous := httptest.NewRecorder()
	router.ServeHTTP(anonymous, httptest.NewRequest(http.MethodGet, "/test/admin", nil))
	if anonymous.Code != http.StatusUnauthorized {
		t.Fatalf("未登录状态码: %d", anonymous.Code)
	}
	// invalidLogin 验证错误密码不会建立会话。
	invalidLogin := httptest.NewRecorder()
	router.ServeHTTP(invalidLogin, httptest.NewRequest(http.MethodPost, "/auth/login", bytes.NewBufferString(`{"username":"`+username+`","password":"wrong-password"}`)))
	if invalidLogin.Code != http.StatusUnauthorized {
		t.Fatalf("错误密码状态码: %d", invalidLogin.Code)
	}
	// login 是使用测试账号发送的登录请求。
	login := httptest.NewRecorder()
	router.ServeHTTP(login, httptest.NewRequest(http.MethodPost, "/auth/login", bytes.NewBufferString(`{"username":"`+username+`","password":"`+password+`"}`)))
	if login.Code != http.StatusOK || len(login.Result().Cookies()) != 1 {
		t.Fatalf("登录失败，状态码 %d", login.Code)
	}
	// cookie 是登录接口设置的会话凭证。
	cookie := login.Result().Cookies()[0]
	if !cookie.HttpOnly || cookie.SameSite != http.SameSiteStrictMode {
		t.Fatal("会话 Cookie 属性错误")
	}
	// meRequest 和 meResponse 验证登录会话可用。
	meRequest := httptest.NewRequest(http.MethodGet, "/auth/me", nil)
	meRequest.AddCookie(cookie)
	meResponse := httptest.NewRecorder()
	router.ServeHTTP(meResponse, meRequest)
	if meResponse.Code != http.StatusOK {
		t.Fatalf("查询当前用户失败: %d", meResponse.Code)
	}
	// badPassword 验证错误的当前密码不会撤销会话。
	badPassword := httptest.NewRecorder()
	badRequest := httptest.NewRequest(http.MethodPost, "/auth/change-password", bytes.NewBufferString(`{"current_password":"wrong","new_password":"new-password"}`))
	badRequest.AddCookie(cookie)
	router.ServeHTTP(badPassword, badRequest)
	if badPassword.Code != http.StatusBadRequest {
		t.Fatalf("错误原密码状态码: %d", badPassword.Code)
	}
	// forbidden 验证业务员不能访问管理员路由。
	forbiddenRequest := httptest.NewRequest(http.MethodGet, "/test/admin", nil)
	forbiddenRequest.AddCookie(cookie)
	forbidden := httptest.NewRecorder()
	router.ServeHTTP(forbidden, forbiddenRequest)
	if forbidden.Code != http.StatusForbidden {
		t.Fatalf("业务员越权状态码: %d", forbidden.Code)
	}
	// tokenHash 用于设置本次测试会话的过期时间。
	tokenHash := sha256.Sum256([]byte(cookie.Value))
	if _, err := db.Exec("UPDATE sessions SET expires_at = UTC_TIMESTAMP(6) - INTERVAL 1 SECOND WHERE token_hash = ?", tokenHash[:]); err != nil {
		t.Fatal(err)
	}
	// expired 验证已过期会话被拒绝。
	expired := httptest.NewRecorder()
	router.ServeHTTP(expired, meRequest)
	if expired.Code != http.StatusUnauthorized {
		t.Fatalf("过期会话状态码: %d", expired.Code)
	}
	if _, err := db.Exec("UPDATE sessions SET expires_at = UTC_TIMESTAMP(6) + INTERVAL 1 HOUR WHERE token_hash = ?", tokenHash[:]); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec("UPDATE users SET status = 'disabled' WHERE id = ?", id); err != nil {
		t.Fatal(err)
	}
	// disabledSession 验证账号禁用后已有会话被拒绝。
	disabledSession := httptest.NewRecorder()
	router.ServeHTTP(disabledSession, meRequest)
	if disabledSession.Code != http.StatusUnauthorized {
		t.Fatalf("禁用会话状态码: %d", disabledSession.Code)
	}
	if _, err := db.Exec("UPDATE users SET status = 'active' WHERE id = ?", id); err != nil {
		t.Fatal(err)
	}
	// logoutRequest 和 logoutResponse 验证服务端会话被撤销。
	logoutRequest := httptest.NewRequest(http.MethodPost, "/auth/logout", nil)
	logoutRequest.AddCookie(cookie)
	logoutResponse := httptest.NewRecorder()
	router.ServeHTTP(logoutResponse, logoutRequest)
	if logoutResponse.Code != http.StatusOK {
		t.Fatalf("退出失败: %d", logoutResponse.Code)
	}
	// afterLogout 验证原 Cookie 不能继续访问。
	afterLogout := httptest.NewRecorder()
	router.ServeHTTP(afterLogout, meRequest)
	if afterLogout.Code != http.StatusUnauthorized {
		t.Fatalf("退出后仍可访问: %d", afterLogout.Code)
	}
	// disabledLogin 验证已禁用用户不能登录。
	if _, err := db.Exec("UPDATE users SET status = 'disabled' WHERE id = ?", id); err != nil {
		t.Fatal(err)
	}
	disabledLogin := httptest.NewRecorder()
	router.ServeHTTP(disabledLogin, httptest.NewRequest(http.MethodPost, "/auth/login", bytes.NewBufferString(`{"username":"`+username+`","password":"`+password+`"}`)))
	if disabledLogin.Code != http.StatusUnauthorized {
		t.Fatalf("禁用账号状态码: %d", disabledLogin.Code)
	}
	if _, err := db.Exec("UPDATE users SET status = 'active' WHERE id = ?", id); err != nil {
		t.Fatal(err)
	}
	// secondLogin 获取修改密码使用的会话。
	secondLogin := httptest.NewRecorder()
	router.ServeHTTP(secondLogin, httptest.NewRequest(http.MethodPost, "/auth/login", bytes.NewBufferString(`{"username":"`+username+`","password":"`+password+`"}`)))
	if secondLogin.Code != http.StatusOK {
		t.Fatalf("重新登录失败: %d", secondLogin.Code)
	}
	// changeRequest 使用有效会话提交新密码。
	changeRequest := httptest.NewRequest(http.MethodPost, "/auth/change-password", bytes.NewBufferString(`{"current_password":"`+password+`","new_password":"new-password"}`))
	changeRequest.AddCookie(secondLogin.Result().Cookies()[0])
	changeResponse := httptest.NewRecorder()
	router.ServeHTTP(changeResponse, changeRequest)
	if changeResponse.Code != http.StatusOK {
		t.Fatalf("修改密码失败: %d", changeResponse.Code)
	}
	// revoked 验证修改后原会话不可使用。
	revoked := httptest.NewRecorder()
	checkRequest := httptest.NewRequest(http.MethodGet, "/auth/me", nil)
	checkRequest.AddCookie(secondLogin.Result().Cookies()[0])
	router.ServeHTTP(revoked, checkRequest)
	if revoked.Code != http.StatusUnauthorized {
		t.Fatalf("原会话未撤销: %d", revoked.Code)
	}
	// newLogin 验证新密码生效。
	newLogin := httptest.NewRecorder()
	router.ServeHTTP(newLogin, httptest.NewRequest(http.MethodPost, "/auth/login", bytes.NewBufferString(`{"username":"`+username+`","password":"new-password"}`)))
	if newLogin.Code != http.StatusOK {
		t.Fatalf("新密码登录失败: %d", newLogin.Code)
	}
}
