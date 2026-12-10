package importjob

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"errors"
	"github.com/yulindev/liteoms-api/internal/apiutil"
)

// ErrClaimLost 表示租约或令牌失效，旧执行者必须停止，不能覆盖新执行者。
var ErrClaimLost = errors.New("任务执行权已失效")

// Engine 处理单项执行权与订单事务；默认租约 60 秒，单项处理截止时间由工作器设置。
type Engine struct{ DB *sql.DB }

// Claim 是一次领取的令牌，不是业务幂等键。
type Claim struct {
	ItemID uint64
	Token  string
}

// token 使用随机值区分不同领取代次，不能以固定进程 ID 代替。
func token() (string, error) {
	raw := make([]byte, 24)
	if _, err := rand.Read(raw); err != nil {
		return "", err
	}
	return hex.EncodeToString(raw), nil
}

// ClaimNext 每次只领取一项，SKIP LOCKED 允许多工作器竞争；时间判断全部由数据库完成。
func (e Engine) ClaimNext(ctx context.Context, owner string) (*Claim, error) {
	if !apiutil.Text(owner, 128, true) {
		return nil, apiutil.Invalid
	}
	tx, err := e.DB.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	var id uint64
	var state string
	var attempts, round uint64
	var oldToken sql.NullString
	err = tx.QueryRowContext(ctx, "SELECT id,status,attempt_count,round_number,claim_token FROM import_job_items WHERE (status IN ('pending','retry_wait') AND next_run_at<=UTC_TIMESTAMP(6)) OR (status='processing' AND lease_expires_at<=UTC_TIMESTAMP(6)) ORDER BY id LIMIT 1 FOR UPDATE SKIP LOCKED").Scan(&id, &state, &attempts, &round, &oldToken)
	if err == sql.ErrNoRows {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if state == "processing" && oldToken.Valid {
		if _, err = tx.ExecContext(ctx, "UPDATE import_attempts SET status='abandoned',error_code='lease_expired',error_category='technical',error_message='执行租约已过期',error_stage='claim',finished_at=UTC_TIMESTAMP(6) WHERE claim_token=? AND status='processing'", oldToken.String); err != nil {
			return nil, err
		}
	}
	if attempts >= MaxAttempts {
		if _, err = tx.ExecContext(ctx, "UPDATE import_job_items SET status='failed',claim_owner=NULL,claim_token=NULL,lease_expires_at=NULL,error_code='attempts_exhausted',error_category='technical',error_message='本轮尝试次数已用尽，可人工重试',error_stage='claim',retryable=TRUE,needs_resolution=FALSE WHERE id=?", id); err != nil {
			return nil, err
		}
		return nil, tx.Commit()
	}
	value, err := token()
	if err != nil {
		return nil, err
	}
	if _, err = tx.ExecContext(ctx, "UPDATE import_job_items SET status='processing',claim_owner=?,claim_token=?,lease_expires_at=TIMESTAMPADD(SECOND,60,UTC_TIMESTAMP(6)),attempt_count=attempt_count+1 WHERE id=?", owner, value, id); err != nil {
		return nil, err
	}
	if _, err = tx.ExecContext(ctx, "INSERT INTO import_attempts(item_id,round_number,claim_token,status,resolution_id) SELECT id,round_number,?,'processing',resolution_id FROM import_job_items WHERE id=?", value, id); err != nil {
		return nil, err
	}
	if err = tx.Commit(); err != nil {
		return nil, err
	}
	return &Claim{ItemID: id, Token: value}, nil
}

// lockedItem 是当前事务锁定的任务项，Active 在数据库当前时间判断。
type lockedItem struct {
	ExternalID, ResolutionID sql.NullInt64
	Attempts                 uint64
	Active                   bool
}

// lockClaim 检查令牌、状态和租约；后续持有行锁到提交，最终写入仍检查租约未过期。
func lockClaim(ctx context.Context, tx *sql.Tx, claim Claim) (lockedItem, error) {
	var out lockedItem
	err := tx.QueryRowContext(ctx, "SELECT external_order_id,resolution_id,attempt_count,(status='processing' AND claim_token=? AND lease_expires_at>UTC_TIMESTAMP(6)) FROM import_job_items WHERE id=? FOR UPDATE", claim.Token, claim.ItemID).Scan(&out.ExternalID, &out.ResolutionID, &out.Attempts, &out.Active)
	if err != nil {
		return out, err
	}
	if !out.Active {
		return out, ErrClaimLost
	}
	return out, nil
}

// complete 保存任务和尝试成功结果，调用方与业务写入同事务；超时令牌触发整体回滚。
func complete(ctx context.Context, tx *sql.Tx, claim Claim) error {
	result, err := tx.ExecContext(ctx, "UPDATE import_job_items SET status='succeeded',claim_owner=NULL,claim_token=NULL,lease_expires_at=NULL,error_code='',error_category='',error_message='',error_stage='',retryable=FALSE,needs_resolution=FALSE WHERE id=? AND status='processing' AND claim_token=? AND lease_expires_at>UTC_TIMESTAMP(6)", claim.ItemID, claim.Token)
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
	_, err = tx.ExecContext(ctx, "UPDATE import_attempts SET status='succeeded',finished_at=UTC_TIMESTAMP(6) WHERE claim_token=? AND status='processing'", claim.Token)
	return err
}
