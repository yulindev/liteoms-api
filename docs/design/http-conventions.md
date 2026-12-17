# HTTP 公共约定

## 1. 请求与追踪

`internal/server/request_context.go` 为每次 HTTP 调用生成新的服务端追踪标识，并通过 `X-Request-ID` 返回；它不采用客户端提供的值，也不是业务幂等键。日志、异常恢复及健康检查见 [健壮性与运行检查](../operations/hardening.md)。

`internal/apiutil/http.go` 的 `Decode` 限制正文为 65,536 字节，拒绝未知字段及额外 JSON；`ID` 要求非零且处于 JavaScript 安全整数范围；`Page` 默认第 1 页、每页 20 条，上限分别为 100,000 和 100。只有调用这些工具的接口才自动遵循这些规则；其他处理函数可能有自己的限制。

## 2. 错误与重试

使用 `apiutil.Fail` 的接口返回 `code` 和 `error`：输入无效为 400 `invalid_request`，记录不存在为 404 `not_found`，唯一键冲突为 409 `duplicate`，MySQL 死锁或锁等待超时为 503 `busy`，其他内部错误为 500 `internal_error`。业务冲突可以返回专有的 409 代码。

认证、商品等现有处理路径可能只返回 `error`，不能假设全站错误结构完全一致；具体契约以模块接口文档和处理函数为准。`busy` 或结果未知时应遵循相应业务接口的重试规则。对支持幂等的库存写入，使用原请求标识和原内容重试；追踪标识不能代替业务请求标识。详见 [库存设计](inventory-design.md) 和 [履约设计](fulfillment-design.md)。
