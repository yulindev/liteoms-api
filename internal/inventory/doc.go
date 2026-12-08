// Package inventory 管理单仓 SKU 库存，数量单位为整数件。
//
// 阅读顺序：
//   - handler.go、write_handler.go：接收请求、检查传输格式、返回状态码。
//   - query_service.go、service.go：校验业务条件、编排查询或写事务。
//   - query_repository.go、repository.go：执行参数化 SQL、读取结果和释放游标。
//   - command.go、operation.go：分别校验静态输入和锁定库存后的动态规则。
//   - request_digest.go：定义幂等请求内容的稳定摘要及旧版兼容方式。
//   - query_model.go：定义查询字段、分页结果和数量单位。
//
// 查询：HTTP 参数转换 → 服务校验 → SQL 查询 → 计算可用库存 → JSON。
// 实际库存 on_hand 表示在库数量；reserved 表示已预留数量；
// available = on_hand - reserved，只计算、不单独保存。首版不提供预留修改入口。
//
// 写入：认证和管理员角色检查 → 正文解析 → 命令校验 → 请求占用 →
// 库存行锁 → 数量和版本校验 → 库存、流水及首次响应一起提交。
// 幂等键重复且内容一致时直接返回首次响应，不再次修改库存。
// 请求占用、库存和流水属于同一个事务，失败时回滚，不留下部分业务写入。
//
// 事务集成测试使用独立临时 MySQL 数据库；需要设置 LITEOMS_TEST_DSN。
// 纯规则测试不需要数据库。当前模块不实现订单预留、出库和多仓。
//
// 测试阅读入口：
//   - operation_test.go：补货加法、溢出、盘点版本及预留下限。
//   - command_test.go：绕过 HTTP 直接调用时的输入校验及固定摘要协议。
//   - service_test.go：真实事务提交、重放、旧摘要兼容、失败回滚和并发。
//   - write_handler_test.go：登录权限、输入正文、状态码和异常脱敏。
//   - query_test.go：三层查询协作、字面筛选、分页、空列表和 UTC 流水时间。
package inventory
