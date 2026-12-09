package inventory

import (
	"context"
	"encoding/json"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
)

// TestInventoryQueries 验证三层协作、字面筛选、分页和原 HTTP 响应格式。
func TestInventoryQueries(t *testing.T) {
	db := inventoryDB(t) // db 是本测试独立的 MySQL 数据库。
	for _, statement := range []string{
		"UPDATE products SET name='测试%_!' WHERE id=1",
		"UPDATE inventory SET on_hand=10,reserved=3 WHERE sku_id=1",
		"INSERT INTO product_skus (id,product_id,sku_code,name,price) VALUES (2,1,'S%_!','第二规格',100)",
		"INSERT INTO inventory (warehouse_id,sku_id) VALUES (1,2)",
	} {
		if _, err := db.Exec(statement); err != nil {
			t.Fatal(err)
		}
	}
	service := queryService{DB: db} // service 为无 HTTP 依赖的查询入口。
	page, err := service.list(context.Background(), stockQuery{pageQuery: pageQuery{Page: 1, PageSize: 1}, Name: "%_!"})
	if err != nil || page.Total != 2 || len(page.Items) != 1 || page.Items[0].InventoryID != 2 {
		t.Fatalf("首分页=%+v 错误=%v", page, err)
	}
	page, err = service.list(context.Background(), stockQuery{pageQuery: pageQuery{Page: 2, PageSize: 1}})
	if err != nil || len(page.Items) != 1 || page.Items[0].Available != 7 || page.Items[0].OnHand != 10 || page.Page != 2 || page.PageSize != 1 {
		t.Fatalf("次分页=%+v 错误=%v", page, err)
	}
	page, err = service.list(context.Background(), stockQuery{pageQuery: pageQuery{Page: 1, PageSize: 20}, SKUCode: "%_!"})
	if err != nil || page.Total != 1 || page.Items[0].InventoryID != 2 {
		t.Fatalf("SKU 字面匹配=%+v 错误=%v", page, err)
	}
	router := gin.New() // router 只用于验证查询适配器；登录校验由已有集成测试覆盖。
	handler := Handler{DB: db}
	router.GET("/inventory", handler.list)
	router.GET("/inventory/:inventoryId/movements", handler.movements)
	get := func(path string, status int) *httptest.ResponseRecorder {
		t.Helper()
		out := httptest.NewRecorder() // out 收集 HTTP 响应。
		router.ServeHTTP(out, httptest.NewRequest("GET", path, nil))
		if out.Code != status {
			t.Fatalf("%s 状态=%d 响应=%s", path, out.Code, out.Body.String())
		}
		return out
	}
	for _, path := range []string{"/inventory?name=missing", "/inventory?page=3&page_size=1", "/inventory/1/movements"} {
		out := get(path, 200)
		var decoded struct {
			Items []json.RawMessage `json:"items"`
		}
		if err := json.Unmarshal(out.Body.Bytes(), &decoded); err != nil || decoded.Items == nil || len(decoded.Items) != 0 {
			t.Fatalf("空列表格式错误: %s", out.Body.String())
		}
	}
	get("/inventory/999/movements", 404)
	for _, path := range []string{"/inventory?page=bad", "/inventory?page=0", "/inventory?page_size=101", "/inventory/0/movements", "/inventory/not-an-id/movements", "/inventory?name=" + strings.Repeat("x", 201)} {
		get(path, 400)
	}
	// 写入两次操作后验证流水顺序、分页和 UTC 时间格式。
	for i := 0; i < 2; i++ {
		if _, err := execute(context.Background(), db, command{RequestID: []string{"query-a", "query-b"}[i], InventoryID: 1, OperatorID: 1, Kind: "receipt", Quantity: 1}); err != nil {
			t.Fatal(err)
		}
	}
	out := get("/inventory/1/movements?page=1&page_size=1", 200)
	var movements queryPage[movementItem]
	if err := json.Unmarshal(out.Body.Bytes(), &movements); err != nil || movements.Total != 2 || len(movements.Items) != 1 || movements.Items[0].AfterOnHand != 12 || movements.Items[0].CreatedAt.IsZero() {
		t.Fatalf("流水分页=%s", out.Body.String())
	}
}
