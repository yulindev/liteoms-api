// check-consistency 只读检查本地库存、订单与预留的一致性。
package main

import (
	"context"
	"fmt"
	"github.com/yulindev/liteoms-api/internal/config"
	"github.com/yulindev/liteoms-api/internal/database"
	"github.com/yulindev/liteoms-api/internal/inventory"
	"log"
	"os"
	"time"
)

func main() {
	cfg, err := config.Load()
	if err != nil {
		log.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	db, err := database.Open(ctx, cfg)
	if err != nil {
		log.Fatal(err)
	}
	defer db.Close()
	issues, err := inventory.CheckConsistency(ctx, db)
	if err != nil {
		log.Fatal("检查失败，请核对迁移版本和数据库状态")
	}
	for _, issue := range issues {
		fmt.Println(issue)
	}
	if len(issues) > 0 {
		os.Exit(1)
	}
	fmt.Println("一致性检查通过")
}
