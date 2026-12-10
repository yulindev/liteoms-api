// Package worker 只负责调度与取消，不包含渠道映射、订单或库存业务规则。
package worker

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"github.com/yulindev/liteoms-api/internal/importjob"
	"log/slog"
	"sync"
	"time"
)

// Start 返回等待函数；调用方先取消 ctx，再等待退出，最后关闭数据库连接池。
func Start(ctx context.Context, db *sql.DB, logger *slog.Logger, count int) func() {
	var group sync.WaitGroup
	for index := 0; index < count; index++ {
		group.Add(1)
		go func(index int) {
			defer group.Done()
			run(ctx, importjob.Engine{DB: db}, logger, fmt.Sprintf("worker-%d-%d", time.Now().UnixNano(), index))
		}(index)
	}
	return group.Wait
}

// run 限制单项截止时间，空闲和失败时等待，日志只输出安全错误码与任务标识。
func run(ctx context.Context, engine importjob.Engine, logger *slog.Logger, owner string) {
	ticker := time.NewTicker(500 * time.Millisecond)
	defer ticker.Stop()
	for {
		if ctx.Err() != nil {
			return
		}
		claim, err := engine.ClaimNext(ctx, owner)
		if err == nil && claim != nil {
			execution, cancel := context.WithTimeout(ctx, 15*time.Second)
			err = engine.Process(execution, *claim)
			cancel()
			if err != nil && !errors.Is(err, importjob.ErrClaimLost) && ctx.Err() == nil {
				failure := importjob.Classify(err, "worker")
				logger.Warn("导入任务等待恢复", "item_id", claim.ItemID, "code", failure.Code)
			}
			continue
		}
		if err != nil && ctx.Err() == nil {
			failure := importjob.Classify(err, "claim")
			logger.Warn("任务领取暂不可用", "code", failure.Code)
		}
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}
