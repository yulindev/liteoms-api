// Package inventory 管理多仓 SKU 库存，数量单位为整数件。
//
// 完整学习说明见仓库 docs/design/inventory-design.md，包含分层图、事务流程图、
// 幂等并发时序、数据模型、具体操作示例及测试阅读路线。
// 本文件保留包级概览；详细设计集中在文档中维护，接口字段以 docs/api/inventory.yaml 为准。
//
// 阅读顺序：
//   - handler.go、write_handler.go：接收请求、检查传输格式、返回状态码。
//   - query_service.go、service.go：校验业务条件、编排查询或写事务。
//   - query_repository.go、repository.go：执行参数化 SQL、读取结果和释放游标。
//   - command.go、operation.go：分别校验静态输入和锁定库存后的动态规则。
//   - request_digest.go：定义唯一采用的固定 V2 幂等摘要协议。
//   - query_model.go：定义查询字段、分页结果和数量单位。
//
// 查询：HTTP 参数转换 → 服务校验 → SQL 查询 → 计算可用库存 → JSON。
// 实际库存 on_hand 表示在库数量；reserved 表示已预留数量；
// available = on_hand - reserved，只计算、不单独保存。预留由订单事务通过 fulfillment.go 修改，不开放任意预留写接口。
//
// 写入：认证和管理员角色检查 → 正文解析 → 命令校验 → 请求占用 →
// 库存行锁 → 数量和版本校验 → 库存、流水及首次响应一起提交。
// 幂等键重复且内容一致时直接返回首次响应，不再次修改库存。
// 请求占用、库存和流水属于同一个事务，失败时回滚，不留下部分业务写入。
//
// 事务集成测试使用独立临时 MySQL 数据库；需要设置 LITEOMS_TEST_DSN。
// 纯规则测试不需要数据库。订单预留、释放和出库接收调用方事务，参见 fulfillment.go 和 docs/design/fulfillment-design.md。
//
// 测试阅读入口：
//   - operation_test.go：补货加法、溢出、盘点版本及预留下限。
//   - command_test.go：绕过 HTTP 直接调用时的输入校验及固定摘要协议。
//   - service_test.go：真实事务提交、V2 重放、摘要冲突、失败回滚和并发。
//   - write_handler_test.go：登录权限、输入正文、状态码和异常脱敏。
//   - query_test.go：三层查询协作、字面筛选、分页、空列表和 UTC 流水时间。
package inventory
