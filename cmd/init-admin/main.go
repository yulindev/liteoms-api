package main

import (
	"context"
	"fmt"
	"os"
	"strings"

	"github.com/go-sql-driver/mysql"
	"github.com/yulindev/liteoms-api/internal/config"
	"github.com/yulindev/liteoms-api/internal/database"
	"golang.org/x/crypto/bcrypt"
)

// main 读取环境变量并初始化唯一管理员。
func main() {
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

// run 使用数据库唯一约束防止并发初始化重复管理员。
func run() error {
	// username 和 password 由运行环境提供，不记录到日志。
	username, password := os.Getenv("LITEOMS_ADMIN_USER"), os.Getenv("LITEOMS_ADMIN_PASSWORD")
	if username == "" || len(username) > 64 || strings.TrimSpace(username) != username || len(password) < 8 || len(password) > 72 {
		return fmt.Errorf("管理员账号不能为空或超过 64 字节，密码长度须为 8 至 72 字节")
	}
	// cfg 是数据库连接配置。
	cfg, err := config.Load()
	if err != nil {
		return err
	}
	// db 是初始化命令使用的连接池。
	db, err := database.Open(context.Background(), cfg)
	if err != nil {
		return err
	}
	defer db.Close()
	// hash 是管理员密码的 bcrypt 哈希。
	hash, err := bcrypt.GenerateFromPassword([]byte(password), bcrypt.DefaultCost)
	if err != nil {
		return fmt.Errorf("生成密码哈希失败")
	}
	_, err = db.ExecContext(context.Background(), "INSERT INTO users (username,display_name,password_hash,is_super_admin,status) VALUES (?,?,?,TRUE,'active')", username, username, string(hash))
	if err != nil {
		// mysqlErr 用于识别账号或管理员唯一约束冲突。
		if mysqlErr, ok := err.(*mysql.MySQLError); ok && mysqlErr.Number == 1062 {
			return fmt.Errorf("管理员已存在或账号已被使用")
		}
		return fmt.Errorf("初始化管理员失败，请检查数据库迁移和连接")
	}
	fmt.Println("管理员创建成功")
	return nil
}
