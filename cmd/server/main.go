package main

import (
	"context"
	"errors"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/signal"
	"time"

	"github.com/yulindev/liteoms-api/internal/config"
	"github.com/yulindev/liteoms-api/internal/database"
	"github.com/yulindev/liteoms-api/internal/server"
	"github.com/yulindev/liteoms-api/internal/worker"
)

// main 启动服务并在失败时返回非零退出状态。
func main() {
	// logger 输出结构化服务日志。
	logger := slog.New(slog.NewJSONHandler(os.Stdout, nil))
	if err := run(logger); err != nil {
		logger.Error("服务退出", "error", err)
		os.Exit(1)
	}
}

// run 启动 HTTP 服务，并在收到中断信号后等待请求结束。
func run(logger *slog.Logger) error {
	// cfg 包含已校验的服务配置。
	cfg, err := config.Load()
	if err != nil {
		return err
	}
	// db 在服务运行期间维护数据库连接池。
	db, err := database.Open(context.Background(), cfg)
	if err != nil {
		return err
	}
	defer func() {
		if err := db.Close(); err != nil {
			logger.Error("关闭数据库连接池失败", "error", err)
		}
	}()
	// 结构不匹配时在监听和工作器启动前退出，不自动修改数据库。
	schemaCtx, cancelSchema := context.WithTimeout(context.Background(), 5*time.Second)
	err = database.CheckSchema(schemaCtx, db)
	cancelSchema()
	if err != nil {
		return err
	}
	// httpServer 管理监听和优雅关闭。
	httpServer := &http.Server{
		Addr:              cfg.Address,
		Handler:           server.NewHandler(logger, db, cfg.SecureCookie, cfg.MenuMaxDepth),
		ReadHeaderTimeout: 5 * time.Second,
	}
	// listener 在报告启动成功前建立监听，确保端口可用。
	listener, err := net.Listen("tcp", cfg.Address)
	if err != nil {
		return err
	}
	// ctx 在进程收到中断信号时取消。
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	// 先停止领取并等待本次进程的工作器，再执行连接池关闭。
	waitWorkers := worker.Start(ctx, db, logger, cfg.ImportWorkers)
	defer func() { stop(); waitWorkers() }()
	// serveErrors 接收监听失败或服务关闭结果。
	serveErrors := make(chan error, 1)
	go func() {
		logger.Info("HTTP 服务启动", "address", cfg.Address)
		serveErrors <- httpServer.Serve(listener)
	}()
	select {
	case err := <-serveErrors:
		if errors.Is(err, http.ErrServerClosed) {
			return nil
		}
		return err
	case <-ctx.Done():
		logger.Info("正在关闭 HTTP 服务")
		// shutdownCtx 限制等待正在处理的请求结束的时间。
		shutdownCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		if err := httpServer.Shutdown(shutdownCtx); err != nil {
			_ = httpServer.Close()
			return err
		}
		return nil
	}
}
