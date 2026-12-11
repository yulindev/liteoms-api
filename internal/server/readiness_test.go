package server

import (
	"context"
	"github.com/yulindev/liteoms-api/internal/database"
	"github.com/yulindev/liteoms-api/internal/testutil"
	"io"
	"log/slog"
	"net/http/httptest"
	"testing"
	"time"
)

// TestReadinessDatabase 验证真实结构可用、dirty 拒绝及连接池耗尽时的一秒截止。
func TestReadinessDatabase(t *testing.T) {
	db := testutil.Database(t)
	if _, err := db.Exec("CREATE TABLE schema_migrations(version BIGINT NOT NULL,dirty BOOLEAN NOT NULL)"); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec("INSERT INTO schema_migrations VALUES(?,FALSE)", database.ExpectedSchemaVersion); err != nil {
		t.Fatal(err)
	}
	router := NewHandler(slog.New(slog.NewTextHandler(io.Discard, nil)), db, false)
	check := func(status int) {
		t.Helper()
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, httptest.NewRequest("GET", "/ready", nil))
		if rec.Code != status {
			t.Fatalf("就绪状态 %d want %d: %s", rec.Code, status, rec.Body.String())
		}
	}
	check(200)
	if _, err := db.Exec("UPDATE schema_migrations SET dirty=TRUE"); err != nil {
		t.Fatal(err)
	}
	check(503)
	if _, err := db.Exec("UPDATE schema_migrations SET dirty=FALSE"); err != nil {
		t.Fatal(err)
	}
	db.SetMaxOpenConns(1)
	conn, err := db.Conn(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	started := time.Now()
	check(503)
	if time.Since(started) > 3*time.Second {
		t.Fatal("就绪检查未受短超时限制")
	}
	conn.Close()
	check(200)
}
