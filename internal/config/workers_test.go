package config

import "testing"

// TestImportWorkerConfiguration 限制工作器与连接池的竞争，0 明确表示关闭后台调度。
func TestImportWorkerConfiguration(t *testing.T) {
	t.Setenv("LITEOMS_DB_NAME", "test_only")
	t.Setenv("LITEOMS_DB_USER", "test_only")
	t.Setenv("LITEOMS_DB_PASSWORD", "test_only")
	t.Setenv("LITEOMS_HTTP_ADDR", "127.0.0.1:8080")
	t.Setenv("LITEOMS_DB_ADDR", "127.0.0.1:3306")
	t.Setenv("LITEOMS_COOKIE_SECURE", "false")
	for _, entry := range []struct {
		value string
		want  int
		valid bool
	}{{"", 1, true}, {"0", 0, true}, {"4", 4, true}, {"-1", 0, false}, {"5", 0, false}, {"many", 0, false}} {
		t.Run("workers="+entry.value, func(t *testing.T) {
			t.Setenv("LITEOMS_IMPORT_WORKERS", entry.value)
			cfg, err := Load()
			if entry.valid {
				if err != nil || cfg.ImportWorkers != entry.want {
					t.Fatalf("workers=%d err=%v", cfg.ImportWorkers, err)
				}
			} else if err == nil {
				t.Fatal("非法并发未拒绝")
			}
		})
	}
}
