package database

import (
	"context"
	"database/sql"
	"errors"
	"time"

	"github.com/go-sql-driver/mysql"
	"github.com/yulindev/liteoms-api/internal/config"
)

// Open 创建连接池并验证数据库连接，失败时不暴露连接凭据。
func Open(ctx context.Context, cfg config.Config) (*sql.DB, error) {
	// connection 保存 MySQL 驱动连接参数。
	connection := mysql.NewConfig()
	connection.User = cfg.DatabaseUser
	connection.Passwd = cfg.DatabasePassword
	connection.Net = "tcp"
	connection.Addr = cfg.DatabaseAddress
	connection.DBName = cfg.DatabaseName
	connection.ParseTime = true
	connection.Loc = time.UTC
	// DATETIME 默认值和任务到期比较必须来自同一 UTC 会话；Loc 只控制 Go 扫描，不会设置 MySQL 时区。
	connection.Params = map[string]string{"time_zone": "'+00:00'"}
	connection.Timeout = 5 * time.Second
	connection.ReadTimeout = 5 * time.Second
	connection.WriteTimeout = 5 * time.Second
	// db 是应用共享的数据库连接池。
	db, err := sql.Open("mysql", connection.FormatDSN())
	if err != nil {
		return nil, errors.New("创建数据库连接池失败，请检查数据库配置")
	}
	db.SetMaxOpenConns(10)
	db.SetMaxIdleConns(5)
	db.SetConnMaxLifetime(30 * time.Minute)
	// pingCtx 限制首次连接验证的等待时间。
	pingCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	if err := db.PingContext(pingCtx); err != nil {
		_ = db.Close()
		return nil, errors.New("连接数据库失败，请检查数据库服务、账号和配置")
	}
	return db, nil
}
