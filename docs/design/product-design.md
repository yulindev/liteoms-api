# 商品与 SKU 设计

## 1. 职责与数据关系

`internal/product` 维护商品及其 SKU，供库存、订单和渠道映射引用；SKU 编码全局唯一。库存数量不由商品模块维护，见 [库存设计](inventory-design.md)。接口字段及权限以 [OpenAPI 主契约](../api/openapi.yaml) 和路由注册为准。

商品状态为 `draft`、`active`、`inactive`；SKU 状态为 `active`、`inactive`。价格以整数分表示。商品和 SKU 编码创建后不可修改。商品状态变更不会自动修改 SKU 状态。

## 2. 创建、修改与查询

创建商品在同一事务中创建草稿商品及一个启用的“默认规格”。商品列表和详情将该商品 ID 最小的 SKU 作为默认规格展示。修改商品时同时更新商品名称、描述及默认 SKU 价格；编号必须与原值相同。另有独立 SKU 创建和修改接口，支持维护规格名称、价格与状态。

商品更新和 SKU 写入先锁商品，再处理 SKU；修改锁顺序前应同时检查 [履约设计](fulfillment-design.md) 中的下单目录读取。商品列表按名称、状态筛选并分页；SKU 查询支持按商品或关键词筛选。

## 3. 阅读路径与注意事项

1. `internal/product/product.go`：路由、商品输入校验、创建、更新、状态及查询。
2. `internal/product/sku.go`：SKU 查询、写入和锁顺序。
3. `internal/product/product_test.go`：现有行为的测试入口。
4. [履约设计](fulfillment-design.md)：商品、SKU 在订单中的使用边界。

该模块的部分旧接口使用自身的错误响应，SKU 接口使用 `apiutil.Fail`；调用方不要假定所有错误都有 `code`，见 [HTTP 公共约定](http-conventions.md)。
