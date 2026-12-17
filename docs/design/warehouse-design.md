# 仓库管理设计

## 1. 职责与规则

`internal/warehouse` 管理仓库及唯一默认仓，不管理库存数量。仓库编码创建后不可修改；状态为 `active` 或 `inactive`。第一座仓库在尚无默认仓时自动设为默认仓。停用仓不能设为默认仓；停用当前默认仓前必须先切换默认仓。

仓库与 SKU 的库存关系及库存数量维护见 [库存设计](inventory-design.md)；订单的单仓约束见 [履约设计](fulfillment-design.md)。

## 2. 请求与事务

`warehouse.go` 注册查询、保存、状态和默认仓接口，并负责 HTTP 参数转换及能力校验。`Service.Save` 和 `Service.Configure` 负责规则及事务。配置变更首先锁定 `warehouse_settings` 单例行，再锁定目标仓库，使默认仓设置和状态变更串行化；订单和库存写操作不获取这把设置锁。

列表按关键词、状态筛选并分页。仓库选择查询可回显已停用仓库，不能把查询结果当作后续写入许可；业务写入仍需执行各自校验。完整接口见 [履约契约](../api/fulfillment.yaml)。

## 3. 代码阅读路径

1. `internal/warehouse/warehouse.go`：路由、输入和响应。
2. `service.go`、`repository.go`：保存、状态、默认仓和事务。
3. `query.go`、`query_repository.go`：筛选、分页及查询。
4. `query_test.go`、`lookup_test.go`：查询和回显测试入口。
