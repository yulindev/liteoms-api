# 后端架构与请求链路

## 1. 从启动入口开始

`cmd/server/main.go` 的 `run` 依次读取配置、打开数据库连接池、检查数据库结构、建立 HTTP 监听并启动导入工作器。结构检查失败时退出，启动过程不自动执行迁移。收到中断信号后，HTTP 服务等待正在处理的请求结束，工作器停止领取并等待退出，最后关闭连接池。环境准备和命令见 [项目 README](../../README.md)。

`internal/config` 读取 `.env` 和环境变量，后者优先；`internal/database` 负责连接与结构检查。数据库版本、迁移和回滚的唯一操作指南见 [数据库指南](../database.md)。

## 2. HTTP 请求如何进入业务

`internal/server/server.go` 的 `NewHandler` 创建 Gin 路由，依次装配请求上下文、安全日志和异常恢复，再注册健康检查与业务模块。数据库为空时只注册健康检查。`/health` 表示进程存活，`/ready` 检查依赖就绪。

以仓库写入为例：路由执行 `auth.Authenticate` 和能力校验；`warehouse.Handler` 解析并验证 HTTP 输入；`warehouse.Service` 执行业务规则和事务；数据库操作使用请求的 context。商品等模块有不同的拆分方式，不能假定所有 handler 都不直接操作数据库。

请求追踪、分页、错误和重试边界见 [HTTP 公共约定](http-conventions.md)。接口字段、权限与响应以 [OpenAPI 入口](../api/openapi.yaml) 和各模块契约为准。

## 3. 跨模块事务

订单创建由订单应用服务持有事务，调用库存内部能力时传入该事务。渠道导入也通过订单创建能力完成建单；工作器使用数据库协调任务领取。修改跨模块写入前先读 [履约设计](fulfillment-design.md) 的锁顺序与 [渠道导入设计](channels-design.md) 的事务边界。

## 4. 推荐阅读顺序

1. `cmd/server/main.go`、`internal/server/server.go`：启动和装配。
2. [认证与执行身份](authentication-design.md)、[授权设计](access-design.md)：请求身份和权限。
3. [商品与 SKU](product-design.md)、[仓库管理](warehouse-design.md)、[库存设计](inventory-design.md)：基础数据和库存。
4. [履约设计](fulfillment-design.md)、[渠道导入设计](channels-design.md)：事务及异步链路。
5. [测试阅读与运行指南](../operations/testing.md)：验证边界。
