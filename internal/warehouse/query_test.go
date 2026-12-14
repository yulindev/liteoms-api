package warehouse

import (
	"encoding/json"
	"github.com/gin-gonic/gin"
	"github.com/yulindev/liteoms-api/internal/testutil"
	"net/http/httptest"
	"strings"
	"testing"
)

// TestListInvalidFilters 保证无效筛选在访问数据库前被拒绝。
func TestListInvalidFilters(t *testing.T) {
	for _, query := range []string{"status=deleted", "keyword=" + strings.Repeat("a", 201)} {
		router := gin.New()
		router.GET("/warehouses", (Handler{}).list)
		response := httptest.NewRecorder()
		router.ServeHTTP(response, httptest.NewRequest("GET", "/warehouses?"+query, nil))
		if response.Code != 400 {
			t.Fatalf("无效筛选状态=%d", response.Code)
		}
	}
}

// TestListFilters 使用隔离库验证编码/名称字面匹配、状态过滤及总数一致。
func TestListFilters(t *testing.T) {
	db := testutil.Database(t)
	_, err := db.Exec("INSERT INTO warehouses(code,name,status) VALUES('FILTER_PERCENT','上海百分%仓','active'),('FILTER_DISABLED','上海停用仓','inactive')")
	if err != nil {
		t.Fatal(err)
	}
	router := gin.New()
	router.GET("/warehouses", (Handler{DB: db}).list)
	for _, query := range []string{"keyword=FILTER_PERCENT&status=active", "keyword=%25", "keyword=FILTER_DISABLED&status=inactive"} {
		response := httptest.NewRecorder()
		router.ServeHTTP(response, httptest.NewRequest("GET", "/warehouses?"+query, nil))
		var page struct {
			Items []Item `json:"items"`
			Total int    `json:"total"`
		}
		if response.Code != 200 {
			t.Fatalf("查询失败 %d: %s", response.Code, response.Body.String())
		}
		if err = json.Unmarshal(response.Body.Bytes(), &page); err != nil {
			t.Fatal(err)
		}
		if page.Total != 1 || len(page.Items) != 1 {
			t.Fatalf("筛选结果不一致: %+v", page)
		}
	}
}
