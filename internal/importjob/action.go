package importjob

import (
	"context"
	"database/sql"
	"encoding/json"
	"github.com/yulindev/liteoms-api/internal/apiutil"
	"github.com/yulindev/liteoms-api/internal/channel"
	"github.com/yulindev/liteoms-api/internal/identity"
)

// Action 只能人工执行 retry/reparse；每次开启明确的新轮次，不覆盖旧尝试历史。
func (s Service) Action(ctx context.Context, actor identity.Actor, id uint64, kind string, input ActionInput) (ActionResult, error) {
	var out ActionResult
	if err := authorize(actor, "import:"+kind); err != nil {
		return out, err
	}
	if id == 0 || id > 9007199254740991 || !apiutil.Text(input.Reason, 1000, true) || (kind != "retry" && kind != "reparse") {
		return out, apiutil.Invalid
	}
	if kind == "retry" && (input.ExpectedResolutionID != nil || input.PreviewHash != "") {
		return out, apiutil.Invalid
	}
	if kind == "reparse" && (input.ExpectedResolutionID == nil || len(input.PreviewHash) != 64) {
		return out, apiutil.Invalid
	}
	body, err := s.request(ctx, actor, input.RequestID, kind, id, input, func(tx *sql.Tx) (json.RawMessage, error) {
		var state, category string
		var externalID, resolutionID sql.NullInt64
		var retryable, needsResolution, active bool
		var round uint64
		var oldToken sql.NullString
		err := tx.QueryRowContext(ctx, "SELECT status,external_order_id,resolution_id,error_category,retryable,needs_resolution,round_number,(status='processing' AND lease_expires_at>UTC_TIMESTAMP(6)),claim_token FROM import_job_items WHERE id=? FOR UPDATE", id).Scan(&state, &externalID, &resolutionID, &category, &retryable, &needsResolution, &round, &active, &oldToken)
		if err != nil {
			return nil, err
		}
		if state == "succeeded" {
			return nil, apiutil.Conflict("item_completed", "该任务项已成功，不能重试")
		}
		if active {
			return nil, apiutil.Conflict("item_processing", "该任务项正在执行，请稍后处理")
		}
		if !externalID.Valid || category == "data" {
			return nil, apiutil.Conflict("retry_not_allowed", "请修正原始数据后重新导入，不能直接重试")
		}
		var current, orderID sql.NullInt64
		if err = tx.QueryRowContext(ctx, "SELECT current_resolution_id,order_id FROM external_orders WHERE id=? FOR UPDATE", externalID.Int64).Scan(&current, &orderID); err != nil {
			return nil, err
		}
		if orderID.Valid {
			return nil, apiutil.Conflict("external_order_completed", "该外部订单已生成内部订单")
		}
		var competing int
		if err = tx.QueryRowContext(ctx, "SELECT COUNT(*) FROM import_job_items WHERE external_order_id=? AND status='processing' AND lease_expires_at>UTC_TIMESTAMP(6)", externalID.Int64).Scan(&competing); err != nil {
			return nil, err
		}
		if competing > 0 {
			return nil, apiutil.Conflict("item_processing", "同一外部订单有其他执行者，请稍后处理")
		}
		oldResolution := resolutionID
		if kind == "reparse" {
			expected := uint64(0)
			if current.Valid {
				expected = uint64(current.Int64)
			}
			if expected != *input.ExpectedResolutionID {
				return nil, apiutil.Conflict("resolution_stale", "当前解析版本已变化，请重新预览")
			}
			resolution, e := channel.ResolveCheckedInTx(ctx, tx, uint64(externalID.Int64), actor.Key, input.Reason, input.PreviewHash)
			if e != nil {
				return nil, e
			}
			resolutionID = sql.NullInt64{Int64: int64(resolution.ID), Valid: true}
		} else {
			if state == "processing" {
				retryable = true
			}
			if !retryable {
				return nil, apiutil.Conflict("retry_not_allowed", "当前状态不允许人工重试")
			}
			if needsResolution || !resolutionID.Valid || !current.Valid || resolutionID.Int64 != current.Int64 {
				return nil, apiutil.Conflict("resolution_required", "请先预览并重新解析，不能沿用失效版本")
			}
		}
		if oldToken.Valid {
			if _, err = tx.ExecContext(ctx, "UPDATE import_attempts SET status='abandoned',error_code='lease_expired',error_category='technical',error_message='人工处理已过期租约',error_stage='claim',finished_at=UTC_TIMESTAMP(6) WHERE claim_token=? AND status='processing'", oldToken.String); err != nil {
				return nil, err
			}
		}
		if _, err = tx.ExecContext(ctx, "UPDATE import_job_items SET status='pending',resolution_id=?,round_number=round_number+1,attempt_count=0,next_run_at=UTC_TIMESTAMP(6),claim_owner=NULL,claim_token=NULL,lease_expires_at=NULL,error_code='',error_category='',error_message='',error_stage='',retryable=FALSE,needs_resolution=FALSE WHERE id=?", resolutionID, id); err != nil {
			return nil, err
		}
		if _, err = tx.ExecContext(ctx, "INSERT INTO import_actions(item_id,type,actor_key,request_id,reason,old_resolution_id,new_resolution_id) VALUES(?,?,?,?,?,?,?)", id, kind, actor.Key, input.RequestID, input.Reason, oldResolution, resolutionID); err != nil {
			return nil, err
		}
		value := ActionResult{ItemID: id, RoundNumber: round + 1, Status: "pending"}
		if resolutionID.Valid {
			rid := uint64(resolutionID.Int64)
			value.ResolutionID = &rid
		}
		encoded, _ := json.Marshal(value)
		return encoded, nil
	})
	if err != nil {
		return out, err
	}
	err = json.Unmarshal(body, &out)
	return out, err
}
