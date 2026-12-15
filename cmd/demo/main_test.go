package main

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/yulindev/liteoms-api/internal/database"
	"github.com/yulindev/liteoms-api/internal/testutil"
)

// TestRebuildPreservesConfiguration 验证业务重建及重复执行保留身份、会话和自定义字典。
func TestRebuildPreservesConfiguration(t *testing.T) {
	db := testutil.Database(t) // db 是随机隔离库，不操作命令限定的本地演示库。
	ctx := context.Background()
	for _, statement := range []string{
		"CREATE TABLE schema_migrations(version BIGINT NOT NULL,dirty BOOLEAN NOT NULL)",
		"INSERT INTO schema_migrations VALUES(7,FALSE)",
		"INSERT INTO sessions(token_hash,user_id,expires_at) VALUES(UNHEX(SHA2('demo-test',256)),1,UTC_TIMESTAMP()+INTERVAL 1 HOUR)",
		"INSERT INTO dictionary_types(code,name) VALUES('demo_custom','自定义配置')",
		"INSERT INTO dictionary_items(type_id,code,label) SELECT id,'retained','保留选项' FROM dictionary_types WHERE code='demo_custom'",
	} {
		if _, err := db.ExecContext(ctx, statement); err != nil {
			t.Fatal(err)
		}
	}
	var dataset string // dataset 标识字典配置集合，业务重建不应刷新它。
	if err := db.QueryRowContext(ctx, "SELECT dataset_id FROM dictionary_state WHERE id=1").Scan(&dataset); err != nil {
		t.Fatal(err)
	}
	files, err := filepath.Glob("../../migrations/*.up.sql")
	if err != nil {
		t.Fatal(err)
	}
	contents := []string{} // contents 只选择商品之后的业务迁移。
	for _, file := range files {
		if filepath.Base(file) < "000003_" {
			continue
		}
		data, err := os.ReadFile(file)
		if err != nil {
			t.Fatal(err)
		}
		contents = append(contents, string(data))
	}
	for attempt := 0; attempt < 2; attempt++ {
		if err := rebuild(ctx, db, contents); err != nil {
			t.Fatal(err)
		}
		if err := database.CheckSchema(ctx, db); err != nil {
			t.Fatal(err)
		}
		for query, want := range map[string]int{
			"SELECT COUNT(*) FROM users":      3,
			"SELECT COUNT(*) FROM user_roles": 2,
			"SELECT COUNT(*) FROM sessions":   1,
			"SELECT COUNT(*) FROM dictionary_items WHERE code='retained' AND label='保留选项'": 1,
			"SELECT COUNT(*) FROM products": 0,
		} {
			var count int // count 核对保留数据与已清空的业务数据。
			if err := db.QueryRowContext(ctx, query).Scan(&count); err != nil || count != want {
				t.Fatalf("重建 %d：%s = %d，期望 %d，错误 %v", attempt, query, count, want, err)
			}
		}
		var after string // after 不应因业务重建更换数据集标识。
		if err := db.QueryRowContext(ctx, "SELECT dataset_id FROM dictionary_state WHERE id=1").Scan(&after); err != nil || after != dataset {
			t.Fatalf("字典状态被重建：%v", err)
		}
	}
}
