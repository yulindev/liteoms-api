package user

import (
	"database/sql"
	"errors"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/go-sql-driver/mysql"
	"github.com/yulindev/liteoms-api/internal/auth"
	"golang.org/x/crypto/bcrypt"
)

// Handler 提供业务员账号管理。
type Handler struct{ DB *sql.DB } // DB 是共享数据库连接池。

// Register 注册仅限管理员操作的用户管理接口。
func (h Handler) Register(router *gin.Engine, authentication auth.Handler) {
	group := router.Group("/users", authentication.Authenticate(), auth.RequireRole("admin")) // group 是管理员用户管理路由组。
	group.POST("", h.create)
	group.GET("", h.list)
	group.PATCH("/:id/status", h.status)
	group.DELETE("/:id", h.remove)
}

// create 校验输入并创建业务员账号。
func (h Handler) create(c *gin.Context) {
	var input struct {
		Username string `json:"username"`
		Password string `json:"password"`
	} // input 是业务员账号和初始密码。
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, 4096)
	if err := c.ShouldBindJSON(&input); err != nil || strings.TrimSpace(input.Username) != input.Username || input.Username == "" || len(input.Username) > 64 || len(input.Password) < 8 || len(input.Password) > 72 {
		c.JSON(400, gin.H{"error": "账号或密码格式无效"})
		return
	}
	hash, err := bcrypt.GenerateFromPassword([]byte(input.Password), bcrypt.DefaultCost) // hash 是安全存储的密码哈希。
	if err != nil {
		c.JSON(500, gin.H{"error": "服务暂时不可用"})
		return
	}
	result, err := h.DB.ExecContext(c.Request.Context(), "INSERT INTO users (username,password_hash,role,status) VALUES (?,?,'operator','active')", input.Username, string(hash)) // result 是创建结果。
	if err != nil {
		var mysqlErr *mysql.MySQLError
		if errors.As(err, &mysqlErr) && mysqlErr.Number == 1062 {
			c.JSON(409, gin.H{"error": "账号已存在"})
			return
		}
		c.JSON(500, gin.H{"error": "服务暂时不可用"})
		return
	}
	id, err := result.LastInsertId() // id 是新创建的用户标识。
	if err != nil {
		c.JSON(500, gin.H{"error": "服务暂时不可用"})
		return
	}
	c.JSON(201, gin.H{"id": id, "username": input.Username, "role": "operator", "status": "active"})
}

// list 按账号和状态筛选用户并返回分页结果。
func (h Handler) list(c *gin.Context) {
	page, err := strconv.Atoi(c.DefaultQuery("page", "1")) // page 是页码，从 1 开始。
	if err != nil || page < 1 || page > 100000 {
		c.JSON(400, gin.H{"error": "分页参数无效"})
		return
	}
	size, err := strconv.Atoi(c.DefaultQuery("page_size", "20")) // size 是每页记录数。
	if err != nil || size < 1 || size > 100 {
		c.JSON(400, gin.H{"error": "分页参数无效"})
		return
	}
	keyword, status := c.Query("username"), c.Query("status") // keyword 和 status 是可选筛选条件。
	if len(keyword) > 64 || (status != "" && status != "active" && status != "disabled") {
		c.JSON(400, gin.H{"error": "筛选参数无效"})
		return
	}
	// pattern 对 LIKE 通配符转义，按字面匹配账号关键词。
	pattern := "%" + strings.NewReplacer("!", "!!", "%", "!%", "_", "!_").Replace(keyword) + "%"
	// total 是符合条件的用户数量。
	var total int64
	if err := h.DB.QueryRowContext(c.Request.Context(), "SELECT COUNT(*) FROM users WHERE status <> 'deleted' AND username LIKE ? ESCAPE '!' AND (? = '' OR status = ?)", pattern, status, status).Scan(&total); err != nil {
		c.JSON(500, gin.H{"error": "服务暂时不可用"})
		return
	}
	// rows 是当前页查询结果。
	rows, err := h.DB.QueryContext(c.Request.Context(), "SELECT id,username,role,status,created_at FROM users WHERE status <> 'deleted' AND username LIKE ? ESCAPE '!' AND (? = '' OR status = ?) ORDER BY id DESC LIMIT ? OFFSET ?", pattern, status, status, size, (page-1)*size)
	if err != nil {
		c.JSON(500, gin.H{"error": "服务暂时不可用"})
		return
	}
	defer rows.Close()
	// items 保存本页用户基本信息，不包含密码哈希。
	items := make([]gin.H, 0)
	for rows.Next() {
		var id uint64
		var username, role, state string
		var createdAt time.Time
		if err := rows.Scan(&id, &username, &role, &state, &createdAt); err != nil {
			c.JSON(500, gin.H{"error": "服务暂时不可用"})
			return
		}
		items = append(items, gin.H{"id": id, "username": username, "role": role, "status": state, "created_at": createdAt.UTC().Format(time.RFC3339Nano)})
	}
	if err := rows.Err(); err != nil {
		c.JSON(500, gin.H{"error": "服务暂时不可用"})
		return
	}
	c.JSON(200, gin.H{"items": items, "total": total, "page": page, "page_size": size})
}

// status 修改业务员启用状态。
func (h Handler) status(c *gin.Context) {
	var input struct {
		Status string `json:"status"`
	} // input 是目标状态。
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, 4096)
	if err := c.ShouldBindJSON(&input); err != nil || (input.Status != "active" && input.Status != "disabled") {
		c.JSON(400, gin.H{"error": "状态无效"})
		return
	}
	h.change(c, input.Status)
}

// remove 逻辑删除业务员并保留账号记录。
func (h Handler) remove(c *gin.Context) { h.change(c, "deleted") }

// change 在事务中更新业务员状态并撤销相关会话。
func (h Handler) change(c *gin.Context, target string) {
	id, err := strconv.ParseUint(c.Param("id"), 10, 64) // id 是目标业务员标识。
	if err != nil || id == 0 {
		c.JSON(400, gin.H{"error": "用户 ID 无效"})
		return
	}
	tx, err := h.DB.BeginTx(c.Request.Context(), nil) // tx 确保状态与会话更新原子提交。
	if err != nil {
		c.JSON(500, gin.H{"error": "服务暂时不可用"})
		return
	}
	defer tx.Rollback()
	var current string // current 是锁定后的用户状态。
	err = tx.QueryRowContext(c.Request.Context(), "SELECT status FROM users WHERE id = ? AND role = 'operator' AND status <> 'deleted' FOR UPDATE", id).Scan(&current)
	if errors.Is(err, sql.ErrNoRows) {
		c.JSON(404, gin.H{"error": "业务员不存在"})
		return
	}
	if err != nil {
		c.JSON(500, gin.H{"error": "服务暂时不可用"})
		return
	}
	if _, err = tx.ExecContext(c.Request.Context(), "UPDATE users SET status = ? WHERE id = ?", target, id); err != nil {
		c.JSON(500, gin.H{"error": "服务暂时不可用"})
		return
	}
	if target != "active" {
		if _, err = tx.ExecContext(c.Request.Context(), "DELETE FROM sessions WHERE user_id = ?", id); err != nil {
			c.JSON(500, gin.H{"error": "服务暂时不可用"})
			return
		}
	}
	if err = tx.Commit(); err != nil {
		c.JSON(500, gin.H{"error": "服务暂时不可用"})
		return
	}
	c.JSON(200, gin.H{"message": "操作成功"})
}
