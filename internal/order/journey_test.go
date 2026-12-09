package order

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/yulindev/liteoms-api/internal/auth"
	"github.com/yulindev/liteoms-api/internal/inventory"
	"github.com/yulindev/liteoms-api/internal/product"
	"github.com/yulindev/liteoms-api/internal/warehouse"
	"golang.org/x/crypto/bcrypt"
)

// TestManualOrderJourneyHTTP 使用真实登录和隔离 MySQL，连续验证目录、入仓、补货、预留、取消和发货。
// 每个写动作均经 HTTP、认证、应用服务和 SQL，不直接改库存来模拟业务成功。
func TestManualOrderJourneyHTTP(t *testing.T) {
	db := orderDB(t)
	// 固定测试密码只用于随机隔离库，不涉及本地已有账号。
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
	(product.Handler{DB: db}).Register(router, authentication)
	(warehouse.Handler{DB: db}).Register(router, authentication)
	(inventory.Handler{DB: db}).Register(router, authentication)
	(Handler{DB: db}).Register(router, authentication)
	// request 保留服务器设置的会话 Cookie，后续调用使用相应登录身份。
	request := func(step, method, path, body string, cookie *http.Cookie, status int) *httptest.ResponseRecorder {
		t.Helper()
		req := httptest.NewRequest(method, path, strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		if cookie != nil {
			req.AddCookie(cookie)
		}
		response := httptest.NewRecorder()
		router.ServeHTTP(response, req)
		if response.Code != status {
			t.Fatalf("%s: %s %s = %d，预期 %d；%s", step, method, path, response.Code, status, response.Body.String())
		}
		t.Logf("通过：%s（HTTP %d）", step, status)
		return response
	}
	login := func(username string) *http.Cookie {
		t.Helper()
		response := request("登录 "+username, "POST", "/auth/login", fmt.Sprintf(`{"username":%q,"password":"acceptance-test-only"}`, username), nil, 200)
		for _, cookie := range response.Result().Cookies() {
			if cookie.Name == "liteoms_session" {
				return cookie
			}
		}
		t.Fatal("登录未设置会话 Cookie")
		return nil
	}
	decodeID := func(response *httptest.ResponseRecorder) uint64 {
		t.Helper()
		var value struct {
			ID uint64 `json:"id"`
		}
		if err := json.Unmarshal(response.Body.Bytes(), &value); err != nil || value.ID == 0 {
			t.Fatalf("缺少资源 ID：%s", response.Body.String())
		}
		return value.ID
	}
	admin, operator := login("admin"), login("operator")
	request("未登录禁止查询订单", "GET", "/orders", "", nil, 401)
	warehouseID := decodeID(request("新增履约仓库", "POST", "/warehouses", `{"code":"JOURNEY","name":"流程验证仓"}`, admin, 200))
	productID := decodeID(request("创建草稿商品与默认 SKU", "POST", "/products", `{"product_code":"J-P","name":"流程商品","description":"真实接口验证","sku_code":"J-SKU","price":250}`, admin, 201))
	request("编辑商品并保存默认 SKU 价格", "PUT", fmt.Sprintf("/products/%d", productID), `{"product_code":"J-P","name":"流程商品新版","description":"已编辑","sku_code":"J-SKU","price":300}`, admin, 200)
	detail := request("商品详情返回编辑后字段", "GET", fmt.Sprintf("/products/%d", productID), "", operator, 200)
	var catalog struct {
		Name  string `json:"name"`
		Price int64  `json:"price"`
	}
	if err = json.Unmarshal(detail.Body.Bytes(), &catalog); err != nil || catalog.Name != "流程商品新版" || catalog.Price != 300 {
		t.Fatalf("商品编辑结果不一致：%s", detail.Body.String())
	}
	request("上架商品", "PUT", fmt.Sprintf("/products/%d/status", productID), `{"status":"active"}`, admin, 200)
	skus := request("读取全局 SKU 标识", "GET", fmt.Sprintf("/products/%d/skus", productID), "", operator, 200)
	var skuPage struct {
		Items []struct {
			ID uint64 `json:"id"`
		} `json:"items"`
	}
	if err = json.Unmarshal(skus.Body.Bytes(), &skuPage); err != nil || len(skuPage.Items) != 1 {
		t.Fatal("默认 SKU 返回不完整")
	}
	skuID := skuPage.Items[0].ID
	stockPath := fmt.Sprintf("/inventory?warehouse_id=%d", warehouseID)
	// assertStock 通过公开查询确认现有量、预留量和派生可用量。
	assertStock := func(onHand, reserved int64, expectedCount int) {
		t.Helper()
		response := request("核对仓库库存", "GET", stockPath, "", operator, 200)
		var page struct {
			Items []struct {
				OnHand    int64 `json:"on_hand"`
				Reserved  int64 `json:"reserved"`
				Available int64 `json:"available"`
			} `json:"items"`
			Total int64 `json:"total"`
		}
		if err := json.Unmarshal(response.Body.Bytes(), &page); err != nil || len(page.Items) != expectedCount || page.Total != int64(expectedCount) {
			t.Fatalf("库存列表不符合预期：%s", response.Body.String())
		}
		if expectedCount > 0 && (page.Items[0].OnHand != onHand || page.Items[0].Reserved != reserved || page.Items[0].Available != onHand-reserved) {
			t.Fatalf("库存数量不符合预期：%s", response.Body.String())
		}
	}
	assertStock(0, 0, 0)
	admission := fmt.Sprintf(`{"warehouse_id":%d,"sku_id":%d}`, warehouseID, skuID)
	inventoryID := decodeID(request("显式加入仓库", "POST", "/inventory", admission, admin, 200))
	if inventoryID == skuID {
		t.Fatal("测试标识应刻意不同，以验证库存 ID 与 SKU ID 未混用")
	}
	if repeated := decodeID(request("重复加入仓库返回同一库存", "POST", "/inventory", admission, admin, 200)); repeated != inventoryID {
		t.Fatal("重复入仓创建了新记录")
	}
	assertStock(0, 0, 1)
	receiptPath := fmt.Sprintf("/inventory/%d/receipts", inventoryID)
	request("补货十件", "POST", receiptPath, `{"request_id":"journey-receipt","quantity":10,"reason":"测试补货"}`, admin, 200)
	request("补货原请求重放不重复增加", "POST", receiptPath, `{"request_id":"journey-receipt","quantity":10,"reason":"测试补货"}`, admin, 200)
	assertStock(10, 0, 1)
	adjustmentPath := fmt.Sprintf("/inventory/%d/adjustments", inventoryID)
	request("旧版本盘点被拒绝", "POST", adjustmentPath, `{"request_id":"journey-stale","target_on_hand":12,"version":0,"reason":"测试盘点"}`, admin, 409)
	request("当前版本盘点成功", "POST", adjustmentPath, `{"request_id":"journey-adjust","target_on_hand":12,"version":1,"reason":"测试盘点"}`, admin, 200)
	assertStock(12, 0, 1)
	firstBody := fmt.Sprintf(`{"request_id":"journey-create-1","warehouse_id":%d,"items":[{"sku_id":%d,"quantity":5}]}`, warehouseID, skuID)
	first := request("操作员下单并预留五件", "POST", "/orders", firstBody, operator, 200)
	firstID := decodeID(first)
	var summary Summary
	if err = json.Unmarshal(first.Body.Bytes(), &summary); err != nil || summary.TotalAmount != 1500 || summary.Status != "pending" {
		t.Fatal("订单金额或状态不符合预期")
	}
	assertStock(12, 5, 1)
	if repeated := decodeID(request("下单原请求重放", "POST", "/orders", firstBody, operator, 200)); repeated != firstID {
		t.Fatal("重复下单创建了新订单")
	}
	assertStock(12, 5, 1)
	request("操作员不能自行发货", "POST", fmt.Sprintf("/orders/%d/shipments", firstID), `{"request_id":"journey-forbidden"}`, operator, 403)
	request("取消订单释放五件", "POST", fmt.Sprintf("/orders/%d/cancellations", firstID), `{"request_id":"journey-cancel","reason":"测试取消"}`, operator, 200)
	assertStock(12, 0, 1)
	secondBody := fmt.Sprintf(`{"request_id":"journey-create-2","warehouse_id":%d,"items":[{"sku_id":%d,"quantity":4}]}`, warehouseID, skuID)
	secondID := decodeID(request("第二单预留四件", "POST", "/orders", secondBody, operator, 200))
	assertStock(12, 4, 1)
	shipmentPath := fmt.Sprintf("/orders/%d/shipments", secondID)
	request("管理员整单发货", "POST", shipmentPath, `{"request_id":"journey-ship"}`, admin, 200)
	request("发货重放不重复扣减", "POST", shipmentPath, `{"request_id":"journey-ship"}`, admin, 200)
	assertStock(8, 0, 1)
	response := request("订单详情核对快照及出库数量", "GET", fmt.Sprintf("/orders/%d", secondID), "", operator, 200)
	var orderDetail Detail
	if err = json.Unmarshal(response.Body.Bytes(), &orderDetail); err != nil || orderDetail.Status != "shipped" || len(orderDetail.Items) != 1 || orderDetail.Items[0].Consumed != 4 || orderDetail.Items[0].Reserved != 0 || len(orderDetail.Shipments) != 1 || len(orderDetail.Events) != 2 {
		t.Fatalf("发货详情不完整：%s", response.Body.String())
	}
	issues, err := inventory.CheckConsistency(context.Background(), db)
	if err != nil || len(issues) > 0 {
		t.Fatalf("流程结束后不一致：%v %v", issues, err)
	}
	t.Log("通过：完整流程结束，库存现有量 8、预留量 0、可用量 8，一致性检查通过")
}
