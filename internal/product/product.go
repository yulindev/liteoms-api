package product

import (
	"database/sql"
	"errors"
	"net/http"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/gin-gonic/gin"
	"github.com/go-sql-driver/mysql"
	"github.com/yulindev/liteoms-api/internal/auth"
)

// Handler 提供商品与默认规格管理，DB 是数据库连接池。
type Handler struct{ DB *sql.DB }

// Register 注册登录用户查询和管理员写入接口。
func (h Handler) Register(r *gin.Engine, a auth.Handler) {
	g := r.Group("/products", a.Authenticate())
	g.GET("", auth.Require("product:read"), h.list)
	r.GET("/skus", a.Authenticate(), auth.Require("sku:read"), h.listSKUs)
	r.GET("/lookups/skus", a.Authenticate(), auth.Require("sku:read", "order:create", "inventory:admit", "channel:mapping-write"), h.listSKUs)
	g.GET("/:id/skus", auth.Require("sku:read", "product:read"), h.listSKUs)
	g.POST("/:id/skus", auth.Require("sku:write"), h.saveSKU)
	g.PUT("/:id/skus/:skuId", auth.Require("sku:write"), h.saveSKU)
	g.GET("/:id", auth.Require("product:read"), h.detail)
	g.POST("", auth.Require("product:create"), h.create)
	g.PUT("/:id", auth.Require("product:update"), h.update)
	g.PUT("/:id/status", auth.Require("product:status"), h.status)
}

// input 是创建商品与默认 SKU 的输入；价格单位为分。
type input struct {
	ProductCode string `json:"product_code"`
	Name        string `json:"name"`
	Description string `json:"description"`
	SKUCode     string `json:"sku_code"`
	Price       *int64 `json:"price"`
}

// valid 校验商品输入，编号不可包含首尾空格，限制字符数量和金额范围。
func (v input) valid() bool {
	return v.ProductCode != "" && strings.TrimSpace(v.ProductCode) == v.ProductCode && utf8.RuneCountInString(v.ProductCode) <= 64 &&
		v.SKUCode != "" && strings.TrimSpace(v.SKUCode) == v.SKUCode && utf8.RuneCountInString(v.SKUCode) <= 64 &&
		strings.TrimSpace(v.Name) != "" && strings.TrimSpace(v.Name) == v.Name && utf8.RuneCountInString(v.Name) <= 200 &&
		utf8.RuneCountInString(v.Description) <= 4000 && v.Price != nil && *v.Price >= 0 && *v.Price <= 100000000000
}

// fail 将数据库唯一键冲突映射为明确的客户端错误。
func fail(c *gin.Context, err error) {
	var e *mysql.MySQLError
	if errors.As(err, &e) && e.Number == 1062 {
		c.JSON(409, gin.H{"error": "商品编号或 SKU 编号已存在"})
		return
	}
	c.JSON(500, gin.H{"error": "服务暂时不可用"})
}

// bind 读取有限长度的请求正文并验证字段。
func bind(c *gin.Context) (input, bool) {
	var v input
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, 32768)
	if c.ShouldBindJSON(&v) != nil || !v.valid() {
		c.JSON(400, gin.H{"error": "商品参数无效"})
		return v, false
	}
	return v, true
}

// create 在同一事务创建草稿商品和默认 SKU。
func (h Handler) create(c *gin.Context) {
	v, ok := bind(c)
	if !ok {
		return
	}
	tx, err := h.DB.BeginTx(c.Request.Context(), nil)
	if err != nil {
		fail(c, err)
		return
	}
	defer tx.Rollback()
	result, err := tx.ExecContext(c.Request.Context(), "INSERT INTO products (product_code,name,description,status) VALUES (?,?,?,'draft')", v.ProductCode, v.Name, v.Description)
	if err != nil {
		fail(c, err)
		return
	}
	id, err := result.LastInsertId()
	if err != nil {
		fail(c, err)
		return
	}
	result, err = tx.ExecContext(c.Request.Context(), "INSERT INTO product_skus (product_id,sku_code,name,price,status) VALUES (?,?,'默认规格',?,'active')", id, v.SKUCode, *v.Price)
	if err != nil {
		fail(c, err)
		return
	}
	if err = tx.Commit(); err != nil {
		fail(c, err)
		return
	}
	c.JSON(201, gin.H{"id": id})
}

// idParam 解析商品标识。
func idParam(c *gin.Context) (uint64, bool) {
	id, err := strconv.ParseUint(c.Param("id"), 10, 53)
	if err != nil || id == 0 {
		c.JSON(400, gin.H{"error": "商品 ID 无效"})
		return 0, false
	}
	return id, true
}

// update 原子更新商品和默认 SKU；编号创建后保持不变。
func (h Handler) update(c *gin.Context) {
	id, ok := idParam(c)
	if !ok {
		return
	}
	v, ok := bind(c)
	if !ok {
		return
	}
	tx, err := h.DB.BeginTx(c.Request.Context(), nil)
	if err != nil {
		fail(c, err)
		return
	}
	defer tx.Rollback()
	var productCode, skuCode string
	var skuID uint64
	// 先锁商品，再锁默认 SKU，与订单目录读取保持相同资源顺序。
	err = tx.QueryRowContext(c.Request.Context(), "SELECT product_code FROM products WHERE id=? FOR UPDATE", id).Scan(&productCode)
	if err == nil {
		err = tx.QueryRowContext(c.Request.Context(), "SELECT id,sku_code FROM product_skus WHERE product_id=? ORDER BY id LIMIT 1 FOR UPDATE", id).Scan(&skuID, &skuCode)
	}
	if errors.Is(err, sql.ErrNoRows) {
		c.JSON(404, gin.H{"error": "商品不存在"})
		return
	}
	if err != nil {
		fail(c, err)
		return
	}
	if productCode != v.ProductCode || skuCode != v.SKUCode {
		c.JSON(400, gin.H{"error": "商品编号和 SKU 编号不可修改"})
		return
	}
	if _, err = tx.ExecContext(c.Request.Context(), "UPDATE products SET name=?,description=? WHERE id=?", v.Name, v.Description, id); err != nil {
		fail(c, err)
		return
	}
	if _, err = tx.ExecContext(c.Request.Context(), "UPDATE product_skus SET price=? WHERE id=?", *v.Price, skuID); err != nil {
		fail(c, err)
		return
	}
	if err = tx.Commit(); err != nil {
		fail(c, err)
		return
	}
	c.JSON(200, gin.H{"message": "保存成功"})
}

// status 修改商品状态，不修改各 SKU 状态。
func (h Handler) status(c *gin.Context) {
	id, ok := idParam(c)
	if !ok {
		return
	}
	var v struct {
		Status string `json:"status"`
	}
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, 4096)
	if c.ShouldBindJSON(&v) != nil || (v.Status != "active" && v.Status != "inactive" && v.Status != "draft") {
		c.JSON(400, gin.H{"error": "状态无效"})
		return
	}
	result, err := h.DB.ExecContext(c.Request.Context(), "UPDATE products SET status=? WHERE id=?", v.Status, id)
	if err != nil {
		fail(c, err)
		return
	}
	n, err := result.RowsAffected()
	if err != nil {
		fail(c, err)
		return
	}
	if n == 0 {
		var exists int
		err = h.DB.QueryRowContext(c.Request.Context(), "SELECT 1 FROM products WHERE id=?", id).Scan(&exists)
		if errors.Is(err, sql.ErrNoRows) {
			c.JSON(404, gin.H{"error": "商品不存在"})
			return
		}
		if err != nil {
			fail(c, err)
			return
		}
	}
	c.JSON(200, gin.H{"message": "状态已更新"})
}

// row 是列表及详情中的商品及默认 SKU 字段，价格单位为分。
type row struct {
	ID          uint64 `json:"id"`
	ProductCode string `json:"product_code"`
	Name        string `json:"name"`
	Description string `json:"description"`
	Status      string `json:"status"`
	SKUCode     string `json:"sku_code"`
	Price       int64  `json:"price"`
}

// scan 读取商品与默认 SKU。
func scan(s interface{ Scan(...any) error }) (row, error) {
	var v row
	err := s.Scan(&v.ID, &v.ProductCode, &v.Name, &v.Description, &v.Status, &v.SKUCode, &v.Price)
	return v, err
}

// baseQuery 将默认 SKU 选为最早创建的规格，后续多规格接口可独立扩展。
const baseQuery = "SELECT p.id,p.product_code,p.name,COALESCE(p.description,''),p.status,s.sku_code,s.price FROM products p JOIN product_skus s ON s.id=(SELECT MIN(id) FROM product_skus WHERE product_id=p.id)"

// detail 返回商品及默认规格，登录用户可查询。
func (h Handler) detail(c *gin.Context) {
	id, ok := idParam(c)
	if !ok {
		return
	}
	v, err := scan(h.DB.QueryRowContext(c.Request.Context(), baseQuery+" WHERE p.id=?", id))
	if errors.Is(err, sql.ErrNoRows) {
		c.JSON(404, gin.H{"error": "商品不存在"})
		return
	}
	if err != nil {
		fail(c, err)
		return
	}
	c.JSON(200, v)
}

// list 按名称和状态筛选，返回稳定的倒序分页。
func (h Handler) list(c *gin.Context) {
	page, err := strconv.Atoi(c.DefaultQuery("page", "1"))
	if err != nil || page < 1 || page > 100000 {
		c.JSON(400, gin.H{"error": "分页参数无效"})
		return
	}
	size, err := strconv.Atoi(c.DefaultQuery("page_size", "20"))
	if err != nil || size < 1 || size > 100 {
		c.JSON(400, gin.H{"error": "分页参数无效"})
		return
	}
	keyword, state := c.Query("name"), c.Query("status")
	if utf8.RuneCountInString(keyword) > 200 || (state != "" && state != "draft" && state != "active" && state != "inactive") {
		c.JSON(400, gin.H{"error": "筛选参数无效"})
		return
	}
	pattern := "%" + strings.NewReplacer("!", "!!", "%", "!%", "_", "!_").Replace(keyword) + "%"
	where := " WHERE p.name LIKE ? ESCAPE '!' AND (?='' OR p.status=?)"
	var total int64
	if err = h.DB.QueryRowContext(c.Request.Context(), "SELECT COUNT(*) FROM products p"+where, pattern, state, state).Scan(&total); err != nil {
		fail(c, err)
		return
	}
	rows, err := h.DB.QueryContext(c.Request.Context(), baseQuery+where+" ORDER BY p.id DESC LIMIT ? OFFSET ?", pattern, state, state, size, (page-1)*size)
	if err != nil {
		fail(c, err)
		return
	}
	defer rows.Close()
	items := make([]row, 0)
	for rows.Next() {
		v, err := scan(rows)
		if err != nil {
			fail(c, err)
			return
		}
		items = append(items, v)
	}
	if err = rows.Err(); err != nil {
		fail(c, err)
		return
	}
	c.JSON(200, gin.H{"items": items, "total": total, "page": page, "page_size": size})
}
