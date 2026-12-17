# 测试阅读与运行指南

## 1. 从哪些测试开始

Go 测试与实现同目录。阅读规则时可从 `internal/auth/auth_test.go`、`internal/product/product_test.go`、`internal/warehouse/query_test.go`、`internal/inventory/service_test.go`、`internal/order/service_test.go` 和 `internal/importjob/service_test.go` 入手，再按要修改的功能查看相邻测试。`internal/server` 包含接口契约、健壮性和就绪检查测试。

## 2. 本地验证

在后端仓库根目录运行：

```powershell
go test ./...
go vet ./...
```

部分集成测试需要 `LITEOMS_TEST_DSN` 指向可用于测试的 MySQL；未设置时相关数据库场景会跳过。测试会创建随机命名的隔离数据库并清理，测试账号需要相应权限。运行前确认连接指向允许创建和删除测试数据库的环境，不要输出或提交连接凭据。

发布前设置测试连接并执行：

```powershell
./scripts/test-integration.ps1
```

该脚本要求数据库配置，并执行真实 MySQL 回归及项目规定的检查。普通测试中的跳过结果不能证明数据库集成行为通过。完整准备条件及运行检查见 [项目 README](../../README.md) 和 [健壮性与运行检查](hardening.md)。

## 3. 修改后选择验证范围

按改动检查正常、输入无效和越权路径；涉及订单、库存、授权、导入时，还应覆盖适用的状态变化、重复请求和并发行为。迁移变更需检查结构版本、历史数据及兼容性。实际运行结果应区分通过、失败和跳过。
