package importjob

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"github.com/yulindev/liteoms-api/internal/apiutil"
	"github.com/yulindev/liteoms-api/internal/channel"
	"github.com/yulindev/liteoms-api/internal/identity"
	"github.com/yulindev/liteoms-api/internal/order"
)

// Process 先持久化不可变解析，再执行业务事务；业务失败不丢失原解析依据。
func (e Engine) Process(ctx context.Context, claim Claim) error {
	done, err := e.prepareResolution(ctx, claim)
	if err != nil {
		if errors.Is(err, ErrClaimLost) {
			return err
		}
		return e.recordFailure(ctx, claim, Classify(err, "resolution"))
	}
	if done {
		return nil
	}
	err = e.createOrder(ctx, claim)
	if err != nil {
		if errors.Is(err, ErrClaimLost) {
			return err
		}
		return e.recordFailure(ctx, claim, Classify(err, "order_creation"))
	}
	return nil
}

// prepareResolution 只有完整解析才提交版本；技术重试沿用任务绑定版本，不重新读映射。
func (e Engine) prepareResolution(ctx context.Context, claim Claim) (bool, error) {
	tx, err := e.DB.BeginTx(ctx, nil)
	if err != nil {
		return false, err
	}
	defer tx.Rollback()
	item, err := lockClaim(ctx, tx, claim)
	if err != nil {
		return false, err
	}
	if !item.ExternalID.Valid {
		return false, apiutil.Invalid
	}
	var current, orderID sql.NullInt64
	if err = tx.QueryRowContext(ctx, "SELECT current_resolution_id,order_id FROM external_orders WHERE id=? FOR UPDATE", item.ExternalID.Int64).Scan(&current, &orderID); err != nil {
		return false, err
	}
	if orderID.Valid {
		if err = complete(ctx, tx, claim); err != nil {
			return false, err
		}
		return true, tx.Commit()
	}
	if item.ResolutionID.Valid {
		if !current.Valid || item.ResolutionID.Int64 != current.Int64 {
			return false, apiutil.Conflict("resolution_stale", "解析版本已变化，请确认当前版本后重新处理")
		}
	} else {
		if !current.Valid {
			resolution, e := channel.ResolveInTx(ctx, tx, uint64(item.ExternalID.Int64), identity.ImportWorker().Key, "首次处理自动解析")
			if e != nil {
				return false, e
			}
			current = sql.NullInt64{Int64: int64(resolution.ID), Valid: true}
		}
		if _, err = tx.ExecContext(ctx, "UPDATE import_job_items SET resolution_id=? WHERE id=?", current.Int64, claim.ItemID); err != nil {
			return false, err
		}
	}
	if _, err = tx.ExecContext(ctx, "UPDATE import_attempts SET resolution_id=? WHERE claim_token=?", current.Int64, claim.Token); err != nil {
		return false, err
	}
	// 最终再验证一次租约；解析准备不写业务数量，过期则留给回收者。
	var active bool
	if err = tx.QueryRowContext(ctx, "SELECT lease_expires_at>UTC_TIMESTAMP(6) FROM import_job_items WHERE id=? AND claim_token=?", claim.ItemID, claim.Token).Scan(&active); err != nil {
		return false, err
	}
	if !active {
		return false, ErrClaimLost
	}
	return false, tx.Commit()
}

// createOrder 同时锁任务项和外部业务唯一身份，成功时订单、预留、关联、任务结果一起提交。
func (e Engine) createOrder(ctx context.Context, claim Claim) error {
	tx, err := e.DB.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	item, err := lockClaim(ctx, tx, claim)
	if err != nil {
		return err
	}
	if !item.ExternalID.Valid || !item.ResolutionID.Valid {
		return apiutil.Invalid
	}
	var current, orderID sql.NullInt64
	var storeID uint64
	if err = tx.QueryRowContext(ctx, "SELECT current_resolution_id,order_id,store_id FROM external_orders WHERE id=? FOR UPDATE", item.ExternalID.Int64).Scan(&current, &orderID, &storeID); err != nil {
		return err
	}
	if orderID.Valid {
		if err = complete(ctx, tx, claim); err != nil {
			return err
		}
		return tx.Commit()
	}
	if !current.Valid || current.Int64 != item.ResolutionID.Int64 {
		return apiutil.Conflict("resolution_stale", "解析版本已变化，旧版本不能创建订单")
	}
	var state string
	if err = tx.QueryRowContext(ctx, "SELECT status FROM channel_stores WHERE id=? FOR SHARE", storeID).Scan(&state); err != nil {
		return err
	}
	if state != "active" {
		return apiutil.Conflict("store_inactive", "店铺已停用")
	}
	resolution, err := channel.ReadResolution(ctx, tx, uint64(current.Int64))
	if err != nil {
		return err
	}
	if resolution.ExternalOrderID != uint64(item.ExternalID.Int64) {
		return apiutil.Conflict("resolution_integrity", "解析记录归属不一致")
	}
	result, err := order.CreateInTx(ctx, tx, identity.ImportWorker(), resolution.Plan, fmt.Sprintf("external-%d-resolution-%d", item.ExternalID.Int64, current.Int64))
	if err != nil {
		return err
	}
	if _, err = tx.ExecContext(ctx, "UPDATE external_orders SET order_id=? WHERE id=? AND order_id IS NULL", result.ID, item.ExternalID.Int64); err != nil {
		return err
	}
	if err = complete(ctx, tx, claim); err != nil {
		return err
	}
	return tx.Commit()
}

// recordFailure 在已回滚的业务之后写安全结果；旧令牌不能改变新任务状态。
func (e Engine) recordFailure(ctx context.Context, claim Claim, failure Failure) error {
	tx, err := e.DB.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	item, err := lockClaim(ctx, tx, claim)
	if err != nil {
		return err
	}
	state := "failed"
	// 首次解析尚未形成快照时，人工恢复必须预览；不把“原解析重试”显示成可执行动作。
	if !item.ResolutionID.Valid && failure.Category == "business" {
		failure.NeedsResolution = true
	}
	delay := int64(0)
	if failure.Category == "business" {
		state = "blocked"
	} else if failure.Category == "technical" && item.Attempts < MaxAttempts {
		state = "retry_wait"
		delay = 10
		if item.Attempts > 1 {
			delay = 60
		}
	}
	result, err := tx.ExecContext(ctx, "UPDATE import_job_items SET status=?,error_code=?,error_category=?,error_message=?,error_stage=?,retryable=?,needs_resolution=?,next_run_at=TIMESTAMPADD(SECOND,?,UTC_TIMESTAMP(6)),claim_owner=NULL,claim_token=NULL,lease_expires_at=NULL WHERE id=? AND status='processing' AND claim_token=? AND lease_expires_at>UTC_TIMESTAMP(6)", state, failure.Code, failure.Category, failure.Message, failure.Stage, failure.Retryable, failure.NeedsResolution, delay, claim.ItemID, claim.Token)
	if err != nil {
		return err
	}
	n, err := result.RowsAffected()
	if err != nil {
		return err
	}
	if n != 1 {
		return ErrClaimLost
	}
	attemptState := "failed"
	if state == "blocked" {
		attemptState = "blocked"
	}
	if _, err = tx.ExecContext(ctx, "UPDATE import_attempts SET status=?,error_code=?,error_category=?,error_message=?,error_stage=?,finished_at=UTC_TIMESTAMP(6) WHERE claim_token=? AND status='processing'", attemptState, failure.Code, failure.Category, failure.Message, failure.Stage, claim.Token); err != nil {
		return err
	}
	return tx.Commit()
}
