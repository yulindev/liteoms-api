package database_test

import (
	"context"
	"path/filepath"
	"testing"

	"github.com/yulindev/liteoms-api/internal/access"
	"github.com/yulindev/liteoms-api/internal/database"
	"github.com/yulindev/liteoms-api/internal/testutil"
)

// TestMigrationRoundTrip 在随机隔离库验证完整回滚、重新建表及授权种子，不触碰演示库。
func TestMigrationRoundTrip(t *testing.T) {
	// db 已按新基线建立并带有跨模块夹具，回滚必须遵守真实外键顺序。
	db := testutil.Database(t)
	downFiles, err := filepath.Glob("../../migrations/*.down.sql")
	if err != nil {
		t.Fatal(err)
	}
	for i := len(downFiles) - 1; i >= 0; i-- {
		testutil.Apply(t, db, downFiles[i])
	}
	// remaining 验证没有遗漏角色、菜单或审计等依赖表。
	var remaining int
	if err = db.QueryRow("SELECT COUNT(*) FROM information_schema.TABLES WHERE TABLE_SCHEMA=DATABASE()").Scan(&remaining); err != nil || remaining != 0 {
		t.Fatalf("完整回滚后仍有 %d 张表：%v", remaining, err)
	}
	// upFiles 的固定长度版本前缀使 Glob 排序即为依赖顺序。
	upFiles, err := filepath.Glob("../../migrations/*.up.sql")
	if err != nil {
		t.Fatal(err)
	}
	for _, file := range upFiles {
		testutil.Apply(t, db, file)
	}
	if _, err = db.Exec("CREATE TABLE schema_migrations(version BIGINT NOT NULL,dirty BOOLEAN NOT NULL)"); err != nil {
		t.Fatal(err)
	}
	if _, err = db.Exec("INSERT INTO schema_migrations VALUES(?,FALSE)", database.ExpectedSchemaVersion); err != nil {
		t.Fatal(err)
	}
	if err = database.CheckSchema(context.Background(), db); err != nil {
		t.Fatal(err)
	}
	// 授权目录和角色随身份授权迁移初始化，用户账号仍由初始化命令或用户管理创建。
	for _, check := range []struct {
		query string
		want  int
	}{
		{"SELECT COUNT(*) FROM permissions", len(access.Catalog)},
		{"SELECT COUNT(*) FROM roles", 2},
		{"SELECT COUNT(*) FROM users", 0},
		{"SELECT COUNT(*) FROM information_schema.COLUMNS WHERE TABLE_SCHEMA=DATABASE() AND TABLE_NAME='users' AND COLUMN_NAME IN ('role','admin_slot')", 0},
	} {
		var count int // count 是重新初始化后的实际表或字段数量。
		if err = db.QueryRow(check.query).Scan(&count); err != nil || count != check.want {
			t.Fatalf("基线检查 %s：数量 %d，期望 %d，错误 %v", check.query, count, check.want, err)
		}
	}
}
