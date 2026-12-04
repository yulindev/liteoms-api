package config

import (
	"os"
	"path/filepath"
	"testing"
)

// TestLoadDotenv 验证配置文件读取及环境变量覆盖顺序。
func TestLoadDotenv(t *testing.T) {
	// originalDir 用于测试结束后恢复工作目录。
	originalDir, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	// tempDir 保存测试专用配置文件。
	tempDir := t.TempDir()
	if err := os.Chdir(tempDir); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chdir(originalDir) })
	// content 是测试使用的数据库配置。
	content := "LITEOMS_DB_ADDR=127.0.0.1:3306\nLITEOMS_DB_NAME=file_db\nLITEOMS_DB_USER=file_user\nLITEOMS_DB_PASSWORD=file_password\n"
	if err := os.WriteFile(filepath.Join(tempDir, ".env"), []byte(content), 0600); err != nil {
		t.Fatal(err)
	}
	// keys 列出需要隔离的外部环境变量。
	keys := []string{"LITEOMS_HTTP_ADDR", "LITEOMS_DB_ADDR", "LITEOMS_DB_NAME", "LITEOMS_DB_USER", "LITEOMS_DB_PASSWORD"}
	for _, key := range keys {
		// previous 和 exists 用于恢复调用方的环境。
		previous, exists := os.LookupEnv(key)
		if err := os.Unsetenv(key); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() {
			if exists {
				_ = os.Setenv(key, previous)
			} else {
				_ = os.Unsetenv(key)
			}
		})
	}
	t.Setenv("LITEOMS_DB_USER", "environment_user")
	// cfg 是加载并校验后的应用配置。
	cfg, err := Load()
	if err != nil {
		t.Fatal(err)
	}
	if cfg.DatabaseName != "file_db" || cfg.DatabaseUser != "environment_user" || cfg.DatabasePassword != "file_password" {
		t.Fatal("配置文件或环境变量优先级不符合预期")
	}
}
