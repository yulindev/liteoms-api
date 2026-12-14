package config

import (
	"errors"
	"fmt"
	"net"
	"os"
	"strconv"

	"github.com/joho/godotenv"
)

// Config 保存服务启动配置。
type Config struct {
	MenuMaxDepth int // MenuMaxDepth 是完整菜单树的最大层级，默认八层。
	// ImportWorkers 是后台导入并发，0 表示禁用自动处理以便手动测试。
	ImportWorkers int
	// Address 是 HTTP 服务监听地址。
	Address string
	// DatabaseAddress 是 MySQL 的主机和端口。
	DatabaseAddress string
	// DatabaseName 是应用使用的数据库名称。
	DatabaseName string
	// DatabaseUser 是数据库登录账号。
	DatabaseUser string
	// DatabasePassword 是数据库密码。
	DatabasePassword string
	// SecureCookie 表示会话 Cookie 是否要求 HTTPS。
	SecureCookie bool
}

// Load 从当前工作目录的 .env 和环境变量读取配置，环境变量优先。
func Load() (Config, error) {
	// fileConfig 保存本地配置文件的键值，文件不存在时使用环境变量。
	fileConfig, err := godotenv.Read(".env")
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return Config{}, fmt.Errorf("读取 .env 失败: %w", err)
	}
	// getValue 优先读取进程环境变量，其次读取本地配置文件。
	getValue := func(key string) string {
		if value, exists := os.LookupEnv(key); exists {
			return value
		}
		return fileConfig[key]
	}
	// address 是环境变量指定的服务监听地址。
	address := getValue("LITEOMS_HTTP_ADDR")
	if address == "" {
		address = ":8080"
	}

	// host 和 port 分别是监听地址中的主机和端口。
	host, port, err := net.SplitHostPort(address)
	if err != nil {
		return Config{}, fmt.Errorf("无效的监听地址 %q: %w", address, err)
	}
	// portNumber 是转换为整数后的监听端口。
	portNumber, err := strconv.Atoi(port)
	if err != nil || portNumber < 1 || portNumber > 65535 {
		return Config{}, fmt.Errorf("无效的监听端口 %q", port)
	}
	if host != "" && net.ParseIP(host) == nil && host != "localhost" {
		return Config{}, fmt.Errorf("监听主机必须是 IP 地址或 localhost: %q", host)
	}
	// databaseAddress 是 MySQL 的 TCP 地址。
	databaseAddress := getValue("LITEOMS_DB_ADDR")
	if databaseAddress == "" {
		databaseAddress = "127.0.0.1:3306"
	}
	// databaseName 是应用使用的数据库。
	databaseName := getValue("LITEOMS_DB_NAME")
	// databaseUser 是数据库登录账号。
	databaseUser := getValue("LITEOMS_DB_USER")
	// databasePassword 是数据库登录密码。
	databasePassword := getValue("LITEOMS_DB_PASSWORD")
	if databaseName == "" || databaseUser == "" || databasePassword == "" {
		return Config{}, fmt.Errorf("请设置 LITEOMS_DB_NAME、LITEOMS_DB_USER 和 LITEOMS_DB_PASSWORD")
	}
	if _, _, err := net.SplitHostPort(databaseAddress); err != nil {
		return Config{}, fmt.Errorf("无效的数据库地址: %w", err)
	}
	// secureCookie 控制 Cookie 的 HTTPS 限制。
	secureCookie := false
	if value := getValue("LITEOMS_COOKIE_SECURE"); value != "" {
		secureCookie, err = strconv.ParseBool(value)
		if err != nil {
			return Config{}, fmt.Errorf("LITEOMS_COOKIE_SECURE 必须是 true 或 false")
		}
	}
	// 后台并发受连接池规模约束，避免工作器耗尽 HTTP 可用连接。
	workers := 1
	if value := getValue("LITEOMS_IMPORT_WORKERS"); value != "" {
		workers, err = strconv.Atoi(value)
		if err != nil || workers < 0 || workers > 4 {
			return Config{}, fmt.Errorf("LITEOMS_IMPORT_WORKERS 必须为 0 至 4")
		}
	}
	menuDepth := 8
	if value := getValue("LITEOMS_MENU_MAX_DEPTH"); value != "" {
		menuDepth, err = strconv.Atoi(value)
		if err != nil || menuDepth < 2 || menuDepth > 32 {
			return Config{}, fmt.Errorf("LITEOMS_MENU_MAX_DEPTH 必须为 2 至 32")
		}
	}
	return Config{MenuMaxDepth: menuDepth, ImportWorkers: workers, Address: address, DatabaseAddress: databaseAddress, DatabaseName: databaseName, DatabaseUser: databaseUser, DatabasePassword: databasePassword, SecureCookie: secureCookie}, nil
}
