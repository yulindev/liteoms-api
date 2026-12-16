package order

import (
	"context"
	"errors"
	permission "github.com/yulindev/liteoms-api/internal/access"
	"github.com/yulindev/liteoms-api/internal/apiutil"
	"github.com/yulindev/liteoms-api/internal/auth"
	"github.com/yulindev/liteoms-api/internal/identity"
	"testing"
)

// TestIndependentOrderCapabilities 在随机隔离库验证能力与范围独立于账号名称。
func TestIndependentOrderCapabilities(t *testing.T) {
	db := orderDB(t)
	ctx := context.Background()
	service := Service{DB: db}
	creator := actor(2, "operator")
	created, err := service.CreateManual(ctx, creator, createInput("cap-create", 2))
	if err != nil {
		t.Fatal(err)
	}
	item := itemID(t, db, created.Order)
	namedAdmin := identity.User(auth.User{ID: 3, Username: "admin", Grants: permission.Grants{"order:read": "all", "order:cancel": "own"}})
	if _, err = (QueryService{DB: db}).Detail(ctx, namedAdmin, created.Order.ID); err != nil {
		t.Fatalf("全部查询范围被拒绝：%v", err)
	}
	cancel := actionInput("cap-cancel", 0, item, 1)
	cancel.ReasonCode = "other"
	cancel.Reason = "测试"
	_, err = service.Fulfill(ctx, namedAdmin, created.Order.ID, "cancel", cancel)
	var denied *apiutil.Error
	if !errors.As(err, &denied) || denied.Status != 403 {
		t.Fatalf("查询 all 不应扩大取消 own：%v", err)
	}
	ship := actionInput("cap-ship", 0, item, 1)
	_, err = service.Fulfill(ctx, namedAdmin, created.Order.ID, "ship", ship)
	if !errors.As(err, &denied) || denied.Status != 403 {
		t.Fatalf("账号名称不应授予发货能力：%v", err)
	}
	worker := identity.User(auth.User{ID: 3, Username: "worker", Grants: permission.Grants{"order:ship": ""}})
	out, err := service.Fulfill(ctx, worker, created.Order.ID, "ship", ship)
	if err != nil || out.Order.ShippedQuantity != 1 {
		t.Fatalf("普通用户获得发货能力后应可发货：%v", err)
	}
}
