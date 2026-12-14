package auth

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"encoding/base64"
	"errors"
	"net/http"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/yulindev/liteoms-api/internal/access"
	"golang.org/x/crypto/bcrypt"
)

const cookieName = "liteoms_session"       // cookieName 是客户端会话 Cookie 的名称。
const sessionDuration = 24 * time.Hour     // sessionDuration 是登录会话的有效期。
const currentUserKey = "liteoms.auth.user" // currentUserKey 是请求上下文中用户信息的键。

// User 保存已认证用户的基本信息。
type User struct {
	ID          uint64               // ID 是用户唯一标识。
	Username    string               // Username 是登录账号。
	DisplayName string               `json:"display_name"`   // DisplayName 是账号展示名称。
	SuperAdmin  bool                 `json:"is_super_admin"` // SuperAdmin 仅由初始化命令设置。
	Roles       []access.RoleSummary `json:"roles"`          // Roles 只用于展示。
	Grants      access.Grants        `json:"-"`              // Grants 是当前请求读取的有效能力。
}

// Handler 提供登录及会话操作。
type Handler struct {
	DB           *sql.DB // DB 是共享数据库连接池。
	SecureCookie bool    // SecureCookie 控制 Cookie 是否仅通过 HTTPS 发送。
}

// Register 注册身份接口。
func (h Handler) Register(router *gin.Engine) {
	router.POST("/auth/login", h.login)
	// protected 是需要有效会话的身份接口分组。
	protected := router.Group("/auth", h.Authenticate())
	protected.GET("/me", h.me)
	protected.GET("/access", h.access)
	protected.POST("/logout", h.logout)
	protected.POST("/change-password", h.changePassword)
}

// CurrentUser 获取认证中间件写入的用户，未认证时返回 false。
func CurrentUser(c *gin.Context) (User, bool) {
	// value 是中间件存入请求上下文的用户信息。
	value, exists := c.Get(currentUserKey)
	if !exists {
		return User{}, false
	}
	// user 和 ok 表示已认证用户及类型是否正确。
	user, ok := value.(User)
	return user, ok
}

// Authenticate 校验会话、有效期和账号状态，并设置当前用户。
func (h Handler) Authenticate() gin.HandlerFunc {
	return func(c *gin.Context) {
		// token 是客户端提供的会话凭证。
		token, err := c.Cookie(cookieName)
		if err != nil || strings.TrimSpace(token) == "" {
			c.AbortWithStatusJSON(http.StatusUnauthorized, gin.H{"error": "请先登录"})
			return
		}
		// id、username、role 是有效会话对应的用户信息。
		user, err := h.current(c.Request.Context(), token)
		if errors.Is(err, sql.ErrNoRows) {
			c.AbortWithStatusJSON(http.StatusUnauthorized, gin.H{"error": "请先登录"})
			return
		}
		if err != nil {
			c.AbortWithStatusJSON(http.StatusInternalServerError, gin.H{"error": "服务暂时不可用"})
			return
		}
		c.Set(currentUserKey, user)
		c.Next()
	}
}

// Require 要求至少一个明确能力，供辅助选择接口表达用途授权。
func Require(permissions ...string) gin.HandlerFunc {
	return func(c *gin.Context) {
		// user 是认证中间件提供的用户信息。
		user, ok := CurrentUser(c)
		if !ok {
			c.AbortWithStatusJSON(http.StatusUnauthorized, gin.H{"error": "请先登录"})
			return
		}
		allowed := false
		for _, permission := range permissions {
			allowed = allowed || user.Grants.Can(permission)
		}
		if !allowed {
			c.AbortWithStatusJSON(http.StatusForbidden, gin.H{"error": "没有操作权限"})
			return
		}
		c.Next()
	}
}

// cookie 设置或清除登录 Cookie，token 是凭证，maxAge 是有效秒数。
func (h Handler) cookie(c *gin.Context, token string, maxAge int) {
	http.SetCookie(c.Writer, &http.Cookie{Name: cookieName, Value: token, Path: "/", MaxAge: maxAge, HttpOnly: true, Secure: h.SecureCookie, SameSite: http.SameSiteStrictMode})
}

// login 校验账号并创建限时会话。
func (h Handler) login(c *gin.Context) {
	// input 是登录请求中的账号和密码。
	var input struct {
		Username string `json:"username"`
		Password string `json:"password"`
	}
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, 4096)
	if err := c.ShouldBindJSON(&input); err != nil || len(input.Username) == 0 || len(input.Username) > 64 || len(input.Password) == 0 || len(input.Password) > 72 {
		c.JSON(http.StatusBadRequest, gin.H{"error": "请求参数无效"})
		return
	}
	// id、hash 和 status 保存查询到的账号信息。
	var id uint64
	var hash, status string
	err := h.DB.QueryRowContext(c.Request.Context(), "SELECT id, password_hash, status FROM users WHERE username = ?", input.Username).Scan(&id, &hash, &status)
	if errors.Is(err, sql.ErrNoRows) {
		c.JSON(http.StatusUnauthorized, gin.H{"error": "账号或密码错误"})
		return
	}
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "服务暂时不可用"})
		return
	}
	if status != "active" || bcrypt.CompareHashAndPassword([]byte(hash), []byte(input.Password)) != nil {
		c.JSON(http.StatusUnauthorized, gin.H{"error": "账号或密码错误"})
		return
	}
	// raw 是加密随机生成的会话凭证，digest 用于数据库存储。
	raw := make([]byte, 32)
	if _, err := rand.Read(raw); err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "服务暂时不可用"})
		return
	}
	token := base64.RawURLEncoding.EncodeToString(raw) // token 是发送给客户端的会话凭证。
	digest := sha256.Sum256([]byte(token))
	// result 确保账号在创建会话时仍处于启用状态。
	result, err := h.DB.ExecContext(c.Request.Context(), "INSERT INTO sessions (token_hash, user_id, expires_at) SELECT ?, id, ? FROM users WHERE id = ? AND status = 'active' AND BINARY password_hash = BINARY ?", digest[:], time.Now().UTC().Add(sessionDuration), id, hash)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "服务暂时不可用"})
		return
	}
	// count 是成功创建的会话数量。
	count, err := result.RowsAffected()
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "服务暂时不可用"})
		return
	}
	if count == 0 {
		c.JSON(http.StatusUnauthorized, gin.H{"error": "账号或密码错误"})
		return
	}
	h.cookie(c, token, int(sessionDuration.Seconds()))
	c.JSON(http.StatusOK, gin.H{"message": "登录成功"})
}

// changePassword 校验原密码，原子更新密码并撤销所有会话。
func (h Handler) changePassword(c *gin.Context) {
	// input 是用户输入的当前密码和新密码。
	var input struct {
		CurrentPassword string `json:"current_password"`
		NewPassword     string `json:"new_password"`
	}
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, 4096)
	if err := c.ShouldBindJSON(&input); err != nil || len(input.CurrentPassword) == 0 || len(input.CurrentPassword) > 72 || len(input.NewPassword) < 8 || len(input.NewPassword) > 72 {
		c.JSON(http.StatusBadRequest, gin.H{"error": "密码格式无效，新密码须为 8 至 72 字节"})
		return
	}
	// user 和 token 标识当前用户及其会话。
	user, _ := CurrentUser(c)
	token, err := c.Cookie(cookieName)
	if err != nil {
		c.JSON(http.StatusUnauthorized, gin.H{"error": "请先登录"})
		return
	}
	// digest 是会话凭证摘要。
	digest := sha256.Sum256([]byte(token))
	// tx 确保密码修改与会话撤销同时提交。
	tx, err := h.DB.BeginTx(c.Request.Context(), nil)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "服务暂时不可用"})
		return
	}
	defer tx.Rollback()
	// hash 是锁定后的当前密码哈希。
	var hash string
	err = tx.QueryRowContext(c.Request.Context(), "SELECT password_hash FROM users WHERE id = ? AND status = 'active' FOR UPDATE", user.ID).Scan(&hash)
	if errors.Is(err, sql.ErrNoRows) {
		c.JSON(http.StatusUnauthorized, gin.H{"error": "请先登录"})
		return
	}
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "服务暂时不可用"})
		return
	}
	// validSession 再次确认会话未在并发操作中被撤销。
	var validSession int
	err = tx.QueryRowContext(c.Request.Context(), "SELECT 1 FROM sessions WHERE token_hash = ? AND user_id = ? AND expires_at > UTC_TIMESTAMP(6)", digest[:], user.ID).Scan(&validSession)
	if errors.Is(err, sql.ErrNoRows) {
		c.JSON(http.StatusUnauthorized, gin.H{"error": "请先登录"})
		return
	}
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "服务暂时不可用"})
		return
	}
	if bcrypt.CompareHashAndPassword([]byte(hash), []byte(input.CurrentPassword)) != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "当前密码错误"})
		return
	}
	// newHash 是新密码的 bcrypt 哈希。
	newHash, err := bcrypt.GenerateFromPassword([]byte(input.NewPassword), bcrypt.DefaultCost)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "服务暂时不可用"})
		return
	}
	if _, err = tx.ExecContext(c.Request.Context(), "UPDATE users SET password_hash = ? WHERE id = ?", string(newHash), user.ID); err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "服务暂时不可用"})
		return
	}
	if _, err = tx.ExecContext(c.Request.Context(), "DELETE FROM sessions WHERE user_id = ?", user.ID); err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "服务暂时不可用"})
		return
	}
	if err = tx.Commit(); err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "服务暂时不可用"})
		return
	}
	h.cookie(c, "", -1)
	c.JSON(http.StatusOK, gin.H{"message": "密码修改成功，请重新登录"})
}

// current 查询有效会话的用户，token 是客户端提交的随机凭证。
func (h Handler) current(ctx context.Context, token string) (User, error) {
	// user 与能力在同一个只读事务中装载，避免角色停用时产生混合快照。
	var user User
	tx, err := h.DB.BeginTx(ctx, &sql.TxOptions{Isolation: sql.LevelRepeatableRead, ReadOnly: true})
	if err != nil {
		return user, err
	}
	defer tx.Rollback()
	// digest 是会话凭证的 SHA-256 摘要。
	digest := sha256.Sum256([]byte(token))
	err = tx.QueryRowContext(ctx, "SELECT u.id,u.username,u.display_name,u.is_super_admin FROM sessions s JOIN users u ON u.id=s.user_id WHERE s.token_hash=? AND s.expires_at>UTC_TIMESTAMP(6) AND u.status='active'", digest[:]).Scan(&user.ID, &user.Username, &user.DisplayName, &user.SuperAdmin)
	if err != nil {
		return user, err
	}
	user.Grants, err = access.LoadGrants(ctx, tx, user.ID, user.SuperAdmin)
	if err != nil {
		return user, err
	}
	user.Roles, err = access.LoadRoles(ctx, tx, user.ID)
	if err != nil {
		return user, err
	}
	return user, tx.Commit()
}

// me 返回当前有效会话的用户信息。
func (h Handler) me(c *gin.Context) {
	// user 是经过认证中间件验证的当前用户。
	user, _ := CurrentUser(c)
	c.JSON(http.StatusOK, gin.H{"id": user.ID, "username": user.Username, "display_name": user.DisplayName, "is_super_admin": user.SuperAdmin, "roles": user.Roles})
}

// access 返回当前用户一致性授权快照，失败时不降级到历史授权。
func (h Handler) access(c *gin.Context) {
	user, _ := CurrentUser(c)
	out, err := access.LoadSnapshot(c.Request.Context(), h.DB, user.ID)
	if err != nil {
		c.JSON(503, gin.H{"error": "授权快照暂时不可用"})
		return
	}
	c.JSON(200, out)
}

// logout 撤销当前会话并清除浏览器 Cookie。
func (h Handler) logout(c *gin.Context) {
	// token 是客户端 Cookie 中的会话凭证。
	token, err := c.Cookie(cookieName)
	if err != nil || token == "" {
		c.JSON(http.StatusUnauthorized, gin.H{"error": "请先登录"})
		return
	}
	// digest 是用于定位会话的凭证摘要。
	digest := sha256.Sum256([]byte(token))
	// result 记录撤销的有效会话数量。
	result, err := h.DB.ExecContext(c.Request.Context(), "DELETE s FROM sessions s JOIN users u ON u.id = s.user_id WHERE s.token_hash = ? AND s.expires_at > UTC_TIMESTAMP(6) AND u.status = 'active'", digest[:])
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "服务暂时不可用"})
		return
	}
	// count 表示成功撤销的会话数。
	count, err := result.RowsAffected()
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "服务暂时不可用"})
		return
	}
	h.cookie(c, "", -1)
	if count == 0 {
		c.JSON(http.StatusUnauthorized, gin.H{"error": "请先登录"})
		return
	}
	c.JSON(http.StatusOK, gin.H{"message": "退出成功"})
}
