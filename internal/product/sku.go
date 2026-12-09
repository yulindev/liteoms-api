package product

import (
	"database/sql"
	"github.com/gin-gonic/gin"
	"github.com/yulindev/liteoms-api/internal/apiutil"
)

// skuInput 是规格完整可编辑表示；编号创建后不可修改，价格单位为分。
type skuInput struct {
	Code   string `json:"sku_code"`
	Name   string `json:"name"`
	Price  *int64 `json:"price"`
	Status string `json:"status"`
}

// skuRow 为商品规格选择和维护所需字段。
type skuRow struct {
	ID          uint64 `json:"id"`
	ProductID   uint64 `json:"product_id"`
	ProductName string `json:"product_name"`
	Code        string `json:"sku_code"`
	Name        string `json:"name"`
	Price       int64  `json:"price"`
	Status      string `json:"status"`
}

// listSKUs 按商品或关键词分页查询全局规格，空结果始终返回数组。
func (h Handler) listSKUs(c *gin.Context) {
	page, size, err := apiutil.Page(c)
	if err != nil {
		apiutil.Fail(c, err)
		return
	}
	id := uint64(0)
	if c.Param("id") != "" {
		id, err = apiutil.ID(c.Param("id"))
		if err != nil {
			apiutil.Fail(c, err)
			return
		}
	}
	keyword := c.Query("keyword")
	if !apiutil.Text(keyword, 200, false) {
		apiutil.Fail(c, apiutil.Invalid)
		return
	}
	where := " FROM product_skus s JOIN products p ON p.id=s.product_id WHERE (?=0 OR p.id=?) AND (LOCATE(?,s.sku_code)>0 OR LOCATE(?,p.name)>0 OR LOCATE(?,s.name)>0)"
	args := []any{id, id, keyword, keyword, keyword}
	var total int64
	if err = h.DB.QueryRowContext(c.Request.Context(), "SELECT COUNT(*)"+where, args...).Scan(&total); err != nil {
		apiutil.Fail(c, err)
		return
	}
	rows, err := h.DB.QueryContext(c.Request.Context(), "SELECT s.id,s.product_id,p.name,s.sku_code,s.name,s.price,s.status"+where+" ORDER BY s.id LIMIT ? OFFSET ?", append(args, size, (page-1)*size)...)
	if err != nil {
		apiutil.Fail(c, err)
		return
	}
	defer rows.Close()
	items := make([]skuRow, 0)
	for rows.Next() {
		var item skuRow
		if err = rows.Scan(&item.ID, &item.ProductID, &item.ProductName, &item.Code, &item.Name, &item.Price, &item.Status); err != nil {
			apiutil.Fail(c, err)
			return
		}
		items = append(items, item)
	}
	if err = rows.Err(); err != nil {
		apiutil.Fail(c, err)
		return
	}
	c.JSON(200, gin.H{"items": items, "total": total})
}

// saveSKU 先锁商品再修改规格，与下单目录读取遵循相同锁顺序。
func (h Handler) saveSKU(c *gin.Context) {
	productID, err := apiutil.ID(c.Param("id"))
	if err != nil {
		apiutil.Fail(c, err)
		return
	}
	var input skuInput
	if apiutil.Decode(c, &input) != nil || !apiutil.Code(input.Code, 64) || !apiutil.Text(input.Name, 200, true) || input.Price == nil || *input.Price < 0 || *input.Price > 100000000000 || (input.Status != "active" && input.Status != "inactive") {
		apiutil.Fail(c, apiutil.Invalid)
		return
	}
	ctx := c.Request.Context()
	tx, err := h.DB.BeginTx(ctx, nil)
	if err != nil {
		apiutil.Fail(c, err)
		return
	}
	defer tx.Rollback()
	var locked uint64
	err = tx.QueryRowContext(ctx, "SELECT id FROM products WHERE id=? FOR UPDATE", productID).Scan(&locked)
	var id uint64
	if err == nil && c.Param("skuId") == "" {
		var entry sql.Result
		entry, err = tx.ExecContext(ctx, "INSERT INTO product_skus(product_id,sku_code,name,price,status) VALUES(?,?,?,?,?)", productID, input.Code, input.Name, *input.Price, input.Status)
		if err == nil {
			var n int64
			n, err = entry.LastInsertId()
			id = uint64(n)
		}
	} else if err == nil {
		id, err = apiutil.ID(c.Param("skuId"))
		var code string
		if err == nil {
			err = tx.QueryRowContext(ctx, "SELECT sku_code FROM product_skus WHERE id=? AND product_id=? FOR UPDATE", id, productID).Scan(&code)
		}
		if err == nil && code != input.Code {
			err = apiutil.Invalid
		}
		if err == nil {
			_, err = tx.ExecContext(ctx, "UPDATE product_skus SET name=?,price=?,status=? WHERE id=?", input.Name, *input.Price, input.Status, id)
		}
	}
	if err == nil {
		err = tx.Commit()
	}
	if err != nil {
		apiutil.Fail(c, err)
		return
	}
	c.JSON(200, gin.H{"id": id})
}
