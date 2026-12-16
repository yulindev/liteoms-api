package inventory

import (
	"database/sql"
	"errors"
	"github.com/gin-gonic/gin"
	"github.com/yulindev/liteoms-api/internal/auth"
	"strconv"
)

// Handler 保存接口使用的连接池，查询通过服务层访问数据库。
type Handler struct{ DB *sql.DB }

// Register 注册按对应能力授权的库存查询及写接口。
// Authenticate 校验会话，Require 分别校验查询、入仓、补货及盘点能力。
func (h Handler) Register(router *gin.Engine, authentication auth.Handler) {
	group := router.Group("/inventory", authentication.Authenticate()) // group 统一校验登录。
	router.GET("/lookups/inventory", authentication.Authenticate(), auth.Require("inventory:read", "order:create"), h.list)
	group.GET("", auth.Require("inventory:read"), h.list)
	group.POST("", auth.Require("inventory:admit"), h.admit)
	group.GET("/:inventoryId/movements", auth.Require("inventory:read"), h.movements)
	group.POST("/:inventoryId/receipts", auth.Require("inventory:receipt"), h.write("receipt"))
	group.POST("/:inventoryId/adjustments", auth.Require("inventory:adjust"), h.write("adjustment"))
}

// parsePage 只负责字符串转换，参数范围由服务层校验。
// 未传分页参数时默认第 1 页、每页 20 条；无法解析的字符串在 HTTP 层直接拒绝。
func parsePage(c *gin.Context) (pageQuery, error) {
	page, err := strconv.Atoi(c.DefaultQuery("page", "1")) // page 为页码。
	if err != nil {
		return pageQuery{}, errQueryPage
	}
	size, err := strconv.Atoi(c.DefaultQuery("page_size", "20")) // size 为每页数量。
	if err != nil {
		return pageQuery{}, errQueryPage
	}
	return pageQuery{Page: page, PageSize: size}, nil
}

// list 解析筛选参数并调用库存服务。
func (h Handler) list(c *gin.Context) {
	page, err := parsePage(c) // page 为分页参数。
	if err != nil {
		queryError(c, err)
		return
	}
	warehouseID := uint64(0)
	if value := c.Query("warehouse_id"); value != "" {
		var e error
		warehouseID, e = strconv.ParseUint(value, 10, 53)
		if e != nil || warehouseID == 0 {
			queryError(c, errQueryFilter)
			return
		}
	}
	service := queryService{DB: h.DB} // service 编排查询。
	out, err := service.list(c.Request.Context(), stockQuery{pageQuery: page, Name: c.Query("name"), SKUCode: c.Query("sku_code"), WarehouseID: warehouseID})
	if err != nil {
		queryError(c, err)
		return
	}
	c.JSON(200, out)
}

// movements 解析 SKU 和分页并调用流水服务。
func (h Handler) movements(c *gin.Context) {
	page, err := parsePage(c) // page 为分页参数。
	if err != nil {
		queryError(c, err)
		return
	}
	id, err := strconv.ParseUint(c.Param("inventoryId"), 10, 53) // id 为库存标识。
	if err != nil {
		queryError(c, errQuerySKU)
		return
	}
	service := queryService{DB: h.DB} // service 编排查询。
	out, err := service.movements(c.Request.Context(), id, page)
	if err != nil {
		queryError(c, err)
		return
	}
	c.JSON(200, out)
}

// queryError 保留原查询接口状态码及 error 响应格式。
// 只向客户端展示已知业务错误，未知数据库错误统一隐藏，避免泄漏 SQL 和连接信息。
func queryError(c *gin.Context, err error) {
	switch {
	case errors.Is(err, errQueryPage), errors.Is(err, errQueryFilter), errors.Is(err, errQuerySKU):
		c.JSON(400, gin.H{"error": err.Error()})
	case errors.Is(err, sql.ErrNoRows):
		c.JSON(404, gin.H{"error": "库存不存在"})
	default:
		c.JSON(500, gin.H{"error": "服务暂时不可用"})
	}
}
