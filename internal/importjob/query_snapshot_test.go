package importjob

import (
	"context"
	"database/sql"
	"strings"
	"testing"
)

// transitioningReader 在首次状态已读、历史尚未读取时让后台完成处理，验证查询不会混合两个时间点。
type transitioningReader struct {
	queryReader
	advance func()
	done    bool
}

func (r *transitioningReader) QueryRowContext(ctx context.Context, query string, args ...any) *sql.Row {
	if !r.done && strings.Contains(query, "SELECT observed_payload") {
		r.done = true
		r.advance()
	}
	return r.queryReader.QueryRowContext(ctx, query, args...)
}

// TestDetailSnapshot 在同一快照中保持旧状态和旧历史，再次公开查询则返回完整新状态。
func TestDetailSnapshot(t *testing.T) {
	db := setup(t)
	ctx := context.Background()
	job := submit(t, db, "snapshot-file", payload("SNAPSHOT", 1))
	engine := Engine{DB: db}
	claim, err := engine.ClaimNext(ctx, "snapshot-worker")
	if err != nil || claim == nil {
		t.Fatal(err)
	}
	tx, err := db.BeginTx(ctx, &sql.TxOptions{Isolation: sql.LevelRepeatableRead, ReadOnly: true})
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()
	reader := &transitioningReader{queryReader: tx, advance: func() {
		if err := engine.Process(ctx, *claim); err != nil {
			t.Fatal(err)
		}
	}}
	old, err := readItemDetail(ctx, reader, claim.ItemID)
	if err != nil || old.Status != "processing" || len(old.Attempts) != 1 || old.Attempts[0].Status != "processing" || old.OrderID != nil {
		t.Fatalf("快照混合：%+v %v", old, err)
	}
	if err = tx.Commit(); err != nil {
		t.Fatal(err)
	}
	latest, err := (QueryService{DB: db}).Detail(ctx, claim.ItemID)
	if err != nil || latest.Status != "succeeded" || latest.OrderID == nil || latest.Attempts[0].Status != "succeeded" {
		t.Fatalf("最新详情错误：%+v %v", latest, err)
	}
	if items(t, db, job.ID)[0].Status != "succeeded" {
		t.Fatal("工作器被读取阻塞")
	}
}

// TestExternalOrderNumberCase 查询比较与外部业务唯一身份保持大小写敏感。
func TestExternalOrderNumberCase(t *testing.T) {
	db := setup(t)
	job := submit(t, db, "case-file", payload("CASE-ABC", 1), payload("case-abc", 1))
	for _, number := range []string{"CASE-ABC", "case-abc"} {
		page, err := (QueryService{DB: db}).Items(context.Background(), ItemQuery{Page: 1, PageSize: 20, JobID: job.ID, ExternalOrderNo: number})
		if err != nil || page.Total != 1 || len(page.Items) != 1 || page.Items[0].ExternalOrderNo != number {
			t.Fatalf("精确筛选失真：%+v %v", page, err)
		}
	}
}
