package importjob

import (
	"context"
	"database/sql"
	"encoding/json"
	"github.com/yulindev/liteoms-api/internal/apiutil"
	"github.com/yulindev/liteoms-api/internal/channel"
	"time"
)

// JobSummary 的进度由任务项汇总，人工重试后立即反映新状态，不维护第二套可失真计数。
type JobSummary struct {
	ID          uint64 `json:"id"`
	StoreID     uint64 `json:"store_id"`
	StoreName   string `json:"store_name"`
	SubmittedBy uint64 `json:"submitted_by"`
	Filename    string `json:"filename"`
	CreatedAt   string `json:"created_at"`
	Total       int64  `json:"total"`
	Pending     int64  `json:"pending"`
	Processing  int64  `json:"processing"`
	RetryWait   int64  `json:"retry_wait"`
	Blocked     int64  `json:"blocked"`
	Failed      int64  `json:"failed"`
	Succeeded   int64  `json:"succeeded"`
}

// ItemView 不返回原始收货数据，单项详情才提供受限原文。
type ItemView struct {
	ID              uint64  `json:"id"`
	JobID           uint64  `json:"job_id"`
	StoreID         uint64  `json:"store_id"`
	StoreName       string  `json:"store_name"`
	ExternalID      *uint64 `json:"external_order_id"`
	ExternalOrderNo string  `json:"external_order_no"`
	OrderID         *uint64 `json:"order_id"`
	ResolutionID    *uint64 `json:"resolution_id"`
	Status          string  `json:"status"`
	RoundNumber     uint64  `json:"round_number"`
	AttemptCount    uint64  `json:"attempt_count"`
	Failure         Failure `json:"failure"`
	NextRunAt       string  `json:"next_run_at"`
	LeaseExpiresAt  *string `json:"lease_expires_at"`
}

// Attempt 是不可覆盖的执行历史，不向页面返回可用于内部执行的令牌。
type Attempt struct {
	ID           uint64  `json:"id"`
	RoundNumber  uint64  `json:"round_number"`
	ResolutionID *uint64 `json:"resolution_id"`
	Status       string  `json:"status"`
	Failure      Failure `json:"failure"`
	StartedAt    string  `json:"started_at"`
	FinishedAt   *string `json:"finished_at"`
}

// Action 是人工恢复审计，明确记录新旧解析版本。
type Action struct {
	ID              uint64  `json:"id"`
	Type            string  `json:"type"`
	ActorKey        string  `json:"actor_key"`
	RequestID       string  `json:"request_id"`
	Reason          string  `json:"reason"`
	OldResolutionID *uint64 `json:"old_resolution_id"`
	NewResolutionID *uint64 `json:"new_resolution_id"`
	CreatedAt       string  `json:"created_at"`
}

// ItemDetail 由具备导入查询能力的调用方读取，历史分页入口用于读取超过摘要条数的记录。
type ItemDetail struct {
	ItemView
	Observed json.RawMessage `json:"observed_payload"`
	Attempts []Attempt       `json:"attempts"`
	Actions  []Action        `json:"actions"`
}

// QueryService 用于经过管理员鉴权的查询入口。
type QueryService struct{ DB *sql.DB }

// queryReader 使分页读取可复用连接池和同一个只读事务。
type queryReader interface {
	QueryRowContext(context.Context, string, ...any) *sql.Row
	QueryContext(context.Context, string, ...any) (*sql.Rows, error)
}

// JobQuery 和 ItemQuery 仅允许明确筛选，分页限制在仓储前校验。
type JobQuery struct {
	Page, PageSize int
	StoreID        uint64
}
type ItemQuery struct {
	WarehouseID             uint64 // WarehouseID 只使用任务项绑定的解析仓库。
	Attention               bool   // Attention 只返回阻塞及失败项。
	Page, PageSize          int
	StoreID, JobID          uint64
	Status, ExternalOrderNo string
}

// pageOK 对内部调用也应用分页上限。
func pageOK(page, size int) bool { return page > 0 && page <= 100000 && size > 0 && size <= 100 }

// idPointer 保持 SQL NULL 的含义。
func idPointer(value sql.NullInt64) *uint64 {
	if !value.Valid {
		return nil
	}
	id := uint64(value.Int64)
	return &id
}

// dateText 输出 UTC 时间文本。
func dateText(at time.Time) string { return at.UTC().Format(time.RFC3339Nano) }

// nullableDate 不将缺失时间转换为零时间。
func nullableDate(at sql.NullTime) *string {
	if !at.Valid {
		return nil
	}
	value := dateText(at.Time)
	return &value
}

// Jobs 分页汇总任务项进度。
func (s QueryService) Jobs(ctx context.Context, q JobQuery) (channel.Page[JobSummary], error) {
	out := channel.Page[JobSummary]{Items: make([]JobSummary, 0), Page: q.Page, PageSize: q.PageSize}
	if !pageOK(q.Page, q.PageSize) {
		return out, apiutil.Invalid
	}
	if err := s.DB.QueryRowContext(ctx, "SELECT COUNT(*) FROM import_jobs WHERE (?=0 OR store_id=?)", q.StoreID, q.StoreID).Scan(&out.Total); err != nil {
		return out, err
	}
	sqlText := "SELECT j.id,j.store_id,s.name,j.submitted_by,j.filename,j.created_at,COUNT(i.id),COALESCE(SUM(i.status='pending'),0),COALESCE(SUM(i.status='processing'),0),COALESCE(SUM(i.status='retry_wait'),0),COALESCE(SUM(i.status='blocked'),0),COALESCE(SUM(i.status='failed'),0),COALESCE(SUM(i.status='succeeded'),0) FROM import_jobs j JOIN channel_stores s ON s.id=j.store_id LEFT JOIN import_job_items i ON i.job_id=j.id WHERE (?=0 OR j.store_id=?) GROUP BY j.id,s.name ORDER BY j.id DESC LIMIT ? OFFSET ?"
	rows, err := s.DB.QueryContext(ctx, sqlText, q.StoreID, q.StoreID, q.PageSize, (q.Page-1)*q.PageSize)
	if err != nil {
		return out, err
	}
	defer rows.Close()
	for rows.Next() {
		var item JobSummary
		var at time.Time
		if err = rows.Scan(&item.ID, &item.StoreID, &item.StoreName, &item.SubmittedBy, &item.Filename, &at, &item.Total, &item.Pending, &item.Processing, &item.RetryWait, &item.Blocked, &item.Failed, &item.Succeeded); err != nil {
			return out, err
		}
		item.CreatedAt = dateText(at)
		out.Items = append(out.Items, item)
	}
	return out, rows.Err()
}

// itemColumns 与 scanItem 保持固定列顺序。
const itemColumns = "SELECT i.id,i.job_id,j.store_id,s.name,i.external_order_id,i.external_order_no,e.order_id,i.resolution_id,i.status,i.round_number,i.attempt_count,i.error_code,i.error_category,i.error_message,i.error_stage,i.retryable,i.needs_resolution,i.next_run_at,i.lease_expires_at"
const itemTables = " FROM import_job_items i JOIN import_jobs j ON j.id=i.job_id JOIN channel_stores s ON s.id=j.store_id LEFT JOIN external_orders e ON e.id=i.external_order_id"

// scanItem 不读取观察正文，列表不会带出电话地址。
func scanItem(row interface{ Scan(...any) error }) (ItemView, error) {
	var out ItemView
	var external, orderID, resolution sql.NullInt64
	var next time.Time
	var lease sql.NullTime
	err := row.Scan(&out.ID, &out.JobID, &out.StoreID, &out.StoreName, &external, &out.ExternalOrderNo, &orderID, &resolution, &out.Status, &out.RoundNumber, &out.AttemptCount, &out.Failure.Code, &out.Failure.Category, &out.Failure.Message, &out.Failure.Stage, &out.Failure.Retryable, &out.Failure.NeedsResolution, &next, &lease)
	out.ExternalID = idPointer(external)
	out.OrderID = idPointer(orderID)
	out.ResolutionID = idPointer(resolution)
	out.NextRunAt = dateText(next)
	out.LeaseExpiresAt = nullableDate(lease)
	return out, err
}

// Items 用于任务详情和跨任务异常列表，状态与外部身份都受限校验。
func (s QueryService) Items(ctx context.Context, q ItemQuery) (channel.Page[ItemView], error) {
	out := channel.Page[ItemView]{Items: make([]ItemView, 0), Page: q.Page, PageSize: q.PageSize}
	states := map[string]bool{"": true, "pending": true, "processing": true, "retry_wait": true, "blocked": true, "failed": true, "succeeded": true}
	if !pageOK(q.Page, q.PageSize) || !states[q.Status] || !apiutil.Text(q.ExternalOrderNo, 128, false) {
		return out, apiutil.Invalid
	}
	if q.JobID != 0 {
		var exists uint64
		if err := s.DB.QueryRowContext(ctx, "SELECT id FROM import_jobs WHERE id=?", q.JobID).Scan(&exists); err != nil {
			return out, err
		}
	}
	where := " WHERE (?=0 OR i.job_id=?) AND (?=0 OR j.store_id=?) AND (?='' OR i.status=?) AND (?='' OR i.external_order_no=?)"
	if q.Attention {
		where += AttentionSQL
	}
	where += " AND (?=0 OR EXISTS(SELECT 1 FROM external_order_resolutions resolution WHERE resolution.id=i.resolution_id AND resolution.warehouse_id=?))"
	args := []any{q.JobID, q.JobID, q.StoreID, q.StoreID, q.Status, q.Status, q.ExternalOrderNo, q.ExternalOrderNo, q.WarehouseID, q.WarehouseID}
	if err := s.DB.QueryRowContext(ctx, "SELECT COUNT(*)"+itemTables+where, args...).Scan(&out.Total); err != nil {
		return out, err
	}
	rows, err := s.DB.QueryContext(ctx, itemColumns+itemTables+where+" ORDER BY i.id DESC LIMIT ? OFFSET ?", append(args, q.PageSize, (q.Page-1)*q.PageSize)...)
	if err != nil {
		return out, err
	}
	defer rows.Close()
	for rows.Next() {
		item, e := scanItem(rows)
		if e != nil {
			return out, e
		}
		out.Items = append(out.Items, item)
	}
	return out, rows.Err()
}

// Detail 读取当前执行状态及有限历史，不改变任务状态。
func (s QueryService) Detail(ctx context.Context, id uint64) (ItemDetail, error) {
	tx, err := s.DB.BeginTx(ctx, &sql.TxOptions{Isolation: sql.LevelRepeatableRead, ReadOnly: true})
	if err != nil {
		return ItemDetail{}, err
	}
	defer tx.Rollback()
	out, err := readItemDetail(ctx, tx, id)
	if err != nil {
		return ItemDetail{}, err
	}
	return out, tx.Commit()
}

// readItemDetail 的所有组成部分必须使用调用方传入的同一快照。
func readItemDetail(ctx context.Context, q queryReader, id uint64) (ItemDetail, error) {
	var out ItemDetail
	item, err := scanItem(q.QueryRowContext(ctx, itemColumns+itemTables+" WHERE i.id=?", id))
	if err != nil {
		return out, err
	}
	out.ItemView = item
	if err = q.QueryRowContext(ctx, "SELECT observed_payload FROM import_job_items WHERE id=?", id).Scan(&out.Observed); err != nil {
		return out, err
	}
	attempts, err := readAttempts(ctx, q, id, 1, 20)
	if err != nil {
		return out, err
	}
	out.Attempts = attempts.Items
	actions, err := readActions(ctx, q, id, 1, 20)
	if err != nil {
		return out, err
	}
	out.Actions = actions.Items
	return out, nil
}

// Attempts 分页展示执行历史与原解析版本。
func (s QueryService) Attempts(ctx context.Context, id uint64, page, size int) (channel.Page[Attempt], error) {
	return readAttempts(ctx, s.DB, id, page, size)
}

// readAttempts 从指定快照分页读取尝试历史。
func readAttempts(ctx context.Context, q queryReader, id uint64, page, size int) (channel.Page[Attempt], error) {
	out := channel.Page[Attempt]{Items: make([]Attempt, 0), Page: page, PageSize: size}
	if !pageOK(page, size) {
		return out, apiutil.Invalid
	}
	var exists uint64
	if err := q.QueryRowContext(ctx, "SELECT id FROM import_job_items WHERE id=?", id).Scan(&exists); err != nil {
		return out, err
	}
	if err := q.QueryRowContext(ctx, "SELECT COUNT(*) FROM import_attempts WHERE item_id=?", id).Scan(&out.Total); err != nil {
		return out, err
	}
	rows, err := q.QueryContext(ctx, "SELECT id,round_number,resolution_id,status,error_code,error_category,error_message,error_stage,started_at,finished_at FROM import_attempts WHERE item_id=? ORDER BY id DESC LIMIT ? OFFSET ?", id, size, (page-1)*size)
	if err != nil {
		return out, err
	}
	defer rows.Close()
	for rows.Next() {
		var item Attempt
		var resolution sql.NullInt64
		var started time.Time
		var finished sql.NullTime
		if err = rows.Scan(&item.ID, &item.RoundNumber, &resolution, &item.Status, &item.Failure.Code, &item.Failure.Category, &item.Failure.Message, &item.Failure.Stage, &started, &finished); err != nil {
			return out, err
		}
		item.ResolutionID = idPointer(resolution)
		item.StartedAt = dateText(started)
		item.FinishedAt = nullableDate(finished)
		out.Items = append(out.Items, item)
	}
	return out, rows.Err()
}

// Actions 分页展示人工恢复审计，不允许修改或删除。
func (s QueryService) Actions(ctx context.Context, id uint64, page, size int) (channel.Page[Action], error) {
	return readActions(ctx, s.DB, id, page, size)
}

// readActions 从指定快照分页读取人工操作。
func readActions(ctx context.Context, q queryReader, id uint64, page, size int) (channel.Page[Action], error) {
	out := channel.Page[Action]{Items: make([]Action, 0), Page: page, PageSize: size}
	if !pageOK(page, size) {
		return out, apiutil.Invalid
	}
	var exists uint64
	if err := q.QueryRowContext(ctx, "SELECT id FROM import_job_items WHERE id=?", id).Scan(&exists); err != nil {
		return out, err
	}
	if err := q.QueryRowContext(ctx, "SELECT COUNT(*) FROM import_actions WHERE item_id=?", id).Scan(&out.Total); err != nil {
		return out, err
	}
	rows, err := q.QueryContext(ctx, "SELECT id,type,actor_key,request_id,reason,old_resolution_id,new_resolution_id,created_at FROM import_actions WHERE item_id=? ORDER BY id DESC LIMIT ? OFFSET ?", id, size, (page-1)*size)
	if err != nil {
		return out, err
	}
	defer rows.Close()
	for rows.Next() {
		var item Action
		var oldID, newID sql.NullInt64
		var at time.Time
		if err = rows.Scan(&item.ID, &item.Type, &item.ActorKey, &item.RequestID, &item.Reason, &oldID, &newID, &at); err != nil {
			return out, err
		}
		item.OldResolutionID = idPointer(oldID)
		item.NewResolutionID = idPointer(newID)
		item.CreatedAt = dateText(at)
		out.Items = append(out.Items, item)
	}
	return out, rows.Err()
}
