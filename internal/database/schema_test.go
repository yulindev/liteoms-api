package database_test

import (
	"context"
	"github.com/yulindev/liteoms-api/internal/database"
	"github.com/yulindev/liteoms-api/internal/testutil"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

// TestExpectedMigrationVersion 保证程序要求版本与当前最高迁移同步。
func TestExpectedMigrationVersion(t *testing.T) {
	files, err := os.ReadDir("../../migrations")
	if err != nil {
		t.Fatal(err)
	}
	highest := 0
	for _, file := range files {
		if strings.HasSuffix(file.Name(), ".up.sql") {
			parts := strings.SplitN(filepath.Base(file.Name()), "_", 2)
			version, err := strconv.Atoi(parts[0])
			if err != nil {
				t.Fatal(err)
			}
			if version > highest {
				highest = version
			}
		}
	}
	if highest != database.ExpectedSchemaVersion {
		t.Fatalf("迁移最高版本 %d 与启动要求 %d 不符", highest, database.ExpectedSchemaVersion)
	}
}

// TestSchemaGate 验证空库、旧版、超前版、dirty、结构缺失及正常版本。
func TestSchemaGate(t *testing.T) {
	db := testutil.Database(t)
	ctx := context.Background()
	if err := database.CheckSchema(ctx, db); err == nil {
		t.Fatal("缺少迁移记录未拒绝")
	}
	if _, err := db.Exec("CREATE TABLE schema_migrations(version BIGINT NOT NULL,dirty BOOLEAN NOT NULL)"); err != nil {
		t.Fatal(err)
	}
	if err := database.CheckSchema(ctx, db); err == nil {
		t.Fatal("空迁移状态未拒绝")
	}
	// current 是程序要求的版本，旧版、超前和 dirty 场景随基线同步验证。
	current := database.ExpectedSchemaVersion
	for _, entry := range []struct {
		version int
		dirty   bool
		valid   bool
	}{{current - 1, false, false}, {current + 1, false, false}, {current, true, false}, {current, false, true}} {
		if _, err := db.Exec("DELETE FROM schema_migrations"); err != nil {
			t.Fatal(err)
		}
		if _, err := db.Exec("INSERT INTO schema_migrations VALUES(?,?)", entry.version, entry.dirty); err != nil {
			t.Fatal(err)
		}
		err := database.CheckSchema(ctx, db)
		if (err == nil) != entry.valid {
			t.Fatalf("version=%d dirty=%t err=%v", entry.version, entry.dirty, err)
		}
	}
	// 版本正确仍须拒绝旧的大小写不敏感字段基线。
	if _, err := db.Exec("ALTER TABLE import_job_items MODIFY external_order_no VARCHAR(128) COLLATE utf8mb4_0900_ai_ci NOT NULL"); err != nil {
		t.Fatal(err)
	}
	if err := database.CheckSchema(ctx, db); err == nil {
		t.Fatal("不一致的单号规则未拒绝")
	}
	if _, err := db.Exec("ALTER TABLE import_job_items MODIFY external_order_no VARCHAR(128) COLLATE utf8mb4_bin NOT NULL"); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec("DROP TABLE order_recipients"); err != nil {
		t.Fatal(err)
	}
	if err := database.CheckSchema(ctx, db); err == nil {
		t.Fatal("缺少关键结构未拒绝")
	}
	cancelled, cancel := context.WithCancel(ctx)
	cancel()
	if err := database.CheckSchema(cancelled, db); err == nil {
		t.Fatal("取消检查未退出")
	}
}
