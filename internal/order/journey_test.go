package order

import (
	"bytes"
	"encoding/json"
	"fmt"
	"github.com/gin-gonic/gin"
	"github.com/yulindev/liteoms-api/internal/auth"
	"github.com/yulindev/liteoms-api/internal/inventory"
	"github.com/yulindev/liteoms-api/internal/product"
	"github.com/yulindev/liteoms-api/internal/warehouse"
	"golang.org/x/crypto/bcrypt"
	"net/http"
	"net/http/httptest"
	"testing"
)

// TestManualOrderJourneyHTTP 从真实登录、建商品、入仓、盘点到混合履约，对所有写入走公开接口。
func TestManualOrderJourneyHTTP(t *testing.T) {
	db := orderDB(t)
	hash, err := bcrypt.GenerateFromPassword([]byte("acceptance-test-only"), bcrypt.MinCost)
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
	(inventory.Handler{DB: db}).Register(router, authentication)
	(product.Handler{DB: db}).Register(router, authentication)
	(warehouse.Handler{DB: db}).Register(router, authentication)
	request := func(step, method, path string, body any, cookie *http.Cookie, status int) *httptest.ResponseRecorder {
		t.Helper()
		data, _ := json.Marshal(body)
		req := httptest.NewRequest(method, path, bytes.NewReader(data))
		req.Header.Set("Content-Type", "application/json")
		if cookie != nil {
			req.AddCookie(cookie)
		}
		response := httptest.NewRecorder()
		router.ServeHTTP(response, req)
		if response.Code != status {
			t.Fatalf("%s: %d 预期 %d: %s", step, response.Code, status, response.Body.String())
		}
		t.Logf("通过：%s", step)
		return response
	}
	login := func(name string) *http.Cookie {
		t.Helper()
		response := request("登录 "+name, "POST", "/auth/login", map[string]string{"username": name, "password": "acceptance-test-only"}, nil, 200)
		for _, cookie := range response.Result().Cookies() {
			if cookie.Name == "liteoms_session" {
				return cookie
			}
		}
		t.Fatal("没有登录 Cookie")
		return nil
	}
	decodeID := func(response *httptest.ResponseRecorder) uint64 {
		t.Helper()
		var value struct {
			ID uint64 `json:"id"`
		}
		if err := json.Unmarshal(response.Body.Bytes(), &value); err != nil || value.ID == 0 {
			t.Fatal("未返回 ID")
		}
		return value.ID
	}
	mutation := func(response *httptest.ResponseRecorder) MutationResult {
		t.Helper()
		var result MutationResult
		if err := json.Unmarshal(response.Body.Bytes(), &result); err != nil || result.Order.ID == 0 {
			t.Fatal("缺少业务结果")
		}
		return result
	}
	admin, operator, other := login("admin"), login("operator"), login("other")
	request("未登录拒绝", "GET", "/orders", nil, nil, 401)
	warehouseID := decodeID(request("新增仓库", "POST", "/warehouses", map[string]string{"code": "JOURNEY", "name": "流程仓"}, admin, 200))
	productID := decodeID(request("创建草稿", "POST", "/products", map[string]any{"product_code": "J-P", "name": "流程商品", "description": "虚构", "sku_code": "J-SKU", "price": 250}, admin, 201))
	productPath := fmt.Sprintf("/products/%d", productID)
	request("编辑商品", "PUT", productPath, map[string]any{"product_code": "J-P", "name": "新商品名", "description": "已编辑", "sku_code": "J-SKU", "price": 300}, admin, 200)
	request("上架商品", "PUT", productPath+"/status", map[string]string{"status": "active"}, admin, 200)
	// 下单选项使用用途授权接口，不要求业务员拥有商品维护页面权限。
	skuResponse := request("查询 SKU", "GET", "/lookups/skus?keyword=J-SKU", nil, operator, 200)
	var skuPage struct {
		Items []struct {
			ID uint64 `json:"id"`
		} `json:"items"`
	}
	if err = json.Unmarshal(skuResponse.Body.Bytes(), &skuPage); err != nil || len(skuPage.Items) != 1 {
		t.Fatal("规格不完整")
	}
	skuID := skuPage.Items[0].ID
	inventoryID := decodeID(request("显式入仓", "POST", "/inventory", map[string]uint64{"warehouse_id": warehouseID, "sku_id": skuID}, admin, 200))
	if inventoryID == skuID {
		t.Fatal("测试应区分库存 ID 与 SKU ID")
	}
	receiptPath := fmt.Sprintf("/inventory/%d/receipts", inventoryID)
	receipt := map[string]any{"request_id": "journey-receipt", "quantity": 10, "reason": "测试补货"}
	request("补货", "POST", receiptPath, receipt, admin, 200)
	request("补货重放", "POST", receiptPath, receipt, admin, 200)
	adjustmentPath := fmt.Sprintf("/inventory/%d/adjustments", inventoryID)
	request("旧版本盘点拒绝", "POST", adjustmentPath, map[string]any{"request_id": "stale", "reason_code": "other", "target_on_hand": 12, "version": 0, "reason": "测试"}, admin, 409)
	request("盘点成功", "POST", adjustmentPath, map[string]any{"request_id": "adjust", "reason_code": "other", "target_on_hand": 12, "version": 1, "reason": "测试"}, admin, 200)
	input := CreateInput{RequestID: "journey-create", WarehouseID: warehouseID, Recipient: recipient(), Items: []LineInput{{SKUID: skuID, Quantity: 5}}}
	created := mutation(request("创建并预留", "POST", "/orders", input, operator, 200))
	repeated := mutation(request("创建重放", "POST", "/orders", input, operator, 200))
	if created.Order.ID != repeated.Order.ID || created.Order.TotalAmount != 1500 {
		t.Fatal("创建结果不一致")
	}
	orderPath := fmt.Sprintf("/orders/%d", created.Order.ID)
	detailResponse := request("订单详情", "GET", orderPath, nil, operator, 200)
	var detail Detail
	if err = json.Unmarshal(detailResponse.Body.Bytes(), &detail); err != nil || len(detail.Items) != 1 || detail.Items[0].Reserved != 5 {
		t.Fatal("明细错误")
	}
	lineID := detail.Items[0].ID
	request("他人订单详情拒绝", "GET", orderPath, nil, other, 403)
	request("旧整单请求拒绝", "POST", orderPath+"/cancellations", map[string]string{"request_id": "old", "reason": "旧输入"}, operator, 400)
	ship := actionInput("partial-ship", 0, lineID, 3)
	request("操作员禁止发货", "POST", orderPath+"/shipments", ship, operator, 403)
	shipped := mutation(request("管理员部分发货", "POST", orderPath+"/shipments", ship, admin, 200))
	if shipped.Document == nil || shipped.Order.RemainingQuantity != 2 {
		t.Fatal("发货错误")
	}
	request("发货重放", "POST", orderPath+"/shipments", ship, admin, 200)
	documentPath := fmt.Sprintf("/shipments/%d", shipped.Document.ID)
	request("他人单据拒绝", "GET", documentPath, nil, other, 403)
	request("本人单据可查", "GET", documentPath, nil, operator, 200)
	cancel := actionInput("partial-cancel", 0, lineID, 2)
	cancel.Reason = "取消剩余"
	cancel.ReasonCode = "other"
	request("旧订单版本拒绝", "POST", orderPath+"/cancellations", cancel, operator, 409)
	version := uint64(1)
	cancel.ExpectedVersion = &version
	closed := mutation(request("取消剩余并结束", "POST", orderPath+"/cancellations", cancel, operator, 200))
	if closed.Order.Outcome != "mixed" || closed.Order.Lifecycle != "closed" || closed.Order.RemainingQuantity != 0 {
		t.Fatal("混合结束错误")
	}
	request("取消历史", "GET", orderPath+"/cancellations", nil, operator, 200)
	request("发货历史", "GET", orderPath+"/shipments", nil, operator, 200)
	request("事件分页", "GET", orderPath+"/events?page_size=1", nil, operator, 200)
	request("预留占用", "GET", fmt.Sprintf("/inventory/%d/reservations", inventoryID), nil, operator, 200)
	request("错误时间范围拒绝", "GET", "/orders?created_from=bad", nil, admin, 400)
	request("操作员不能筛选创建人", "GET", "/orders?created_by=1", nil, operator, 403)
	var onHand, reserved int64
	if err = db.QueryRow("SELECT on_hand,reserved FROM inventory WHERE id=?", inventoryID).Scan(&onHand, &reserved); err != nil || onHand != 9 || reserved != 0 {
		t.Fatalf("库存错误 %d/%d: %v", onHand, reserved, err)
	}
	consistent(t, db)
}
