package warehouse

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/yulindev/liteoms-api/internal/auth"
	"github.com/yulindev/liteoms-api/internal/testutil"
)

// TestLookupAuthorization 仅操作 Database 创建并清理的随机隔离库，验证权限及停用回显。
func TestLookupAuthorization(t *testing.T) {
	db := testutil.Database(t) // db 的名称为随机 liteoms_test_ 前缀，不连接演示业务库。
	for _, statement := range []string{"UPDATE warehouses SET status='inactive' WHERE id=2", "DELETE FROM user_roles WHERE user_id=3"} {
		if _, err := db.Exec(statement); err != nil {
			t.Fatal(err)
		}
	}
	for _, id := range []uint64{1, 2, 3} {
		token := fmt.Sprintf("warehouse-lookup-%d", id) // token 仅在本测试隔离库有效。
		hash := sha256.Sum256([]byte(token))
		if _, err := db.Exec("INSERT INTO sessions(token_hash,user_id,expires_at) VALUES(?,?,UTC_TIMESTAMP()+INTERVAL 1 HOUR)", hash[:], id); err != nil {
			t.Fatal(err)
		}
	}
	router := gin.New() // router 使用真实会话与能力中间件，无需启动 HTTP 服务。
	(Handler{DB: db}).Register(router, auth.Handler{DB: db})
	for _, tc := range []struct {
		path string
		user uint64
		want int
	}{
		{"/lookups/warehouses/1", 0, 401}, {"/lookups/warehouses/1", 3, 403},
		{"/lookups/warehouses/0", 1, 400}, {"/lookups/warehouses/-1", 1, 400}, {"/lookups/warehouses/abc", 1, 400},
		{"/lookups/warehouses/99999", 2, 404}, {"/lookups/warehouses/1", 2, 200}, {"/lookups/warehouses/2", 2, 200},
	} {
		req := httptest.NewRequest("GET", tc.path, nil)
		if tc.user > 0 {
			req.AddCookie(&http.Cookie{Name: "liteoms_session", Value: fmt.Sprintf("warehouse-lookup-%d", tc.user)})
		}
		response := httptest.NewRecorder()
		router.ServeHTTP(response, req)
		if response.Code != tc.want {
			t.Fatalf("%s 用户%d 状态%d，期望%d：%s", tc.path, tc.user, response.Code, tc.want, response.Body.String())
		}
		if response.Code == 200 {
			var out Item // out 验证列表与按 ID 查询的字段协议一致。
			if err := json.Unmarshal(response.Body.Bytes(), &out); err != nil {
				t.Fatal(err)
			}
			if out.ID == 0 || out.Name == "" || out.Code == "" {
				t.Fatal("选项回显缺少字段")
			}
			if out.ID == 2 && out.Status != "inactive" {
				t.Fatal("停用仓状态丢失")
			}
		}
	}
}
