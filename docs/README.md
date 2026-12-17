# 后端文档导航

文档只维护当前行为和操作规则；开发演变通过 Git 查询。环境准备与启动命令见 [项目 README](../README.md)，协作约束见 [AGENTS.md](../AGENTS.md)。

## 数据库与运行

- [数据库与迁移指南](database.md)：模块顺序、依赖、回滚及演示重建范围。
- [健壮性与运行检查](operations/hardening.md)：启动检查、健康探针、安全日志、对账及任务读取一致性。
- [测试阅读与运行指南](operations/testing.md)：测试入口、MySQL 回归及跳过边界。

## 业务设计与阅读路径

先读 [后端架构与请求链路](design/backend-architecture.md) 了解启动、分层和跨模块调用，再按业务模块阅读。公共输入、错误与重试约定见 [HTTP 公共约定](design/http-conventions.md)。

| 模块 | 设计与实现说明 | 接口契约 |
| --- | --- | --- |
| 业务工作台 | [统计口径与读取设计](design/dashboard-design.md) | [工作台 API](api/dashboard.yaml) |
| 身份授权 | [认证与执行身份](design/authentication-design.md)、[用户、角色与菜单](design/access-design.md) | [授权 API](api/access.yaml)、[认证与商品 API](api/openapi.yaml) |
| 商品与 SKU | [商品与 SKU 设计](design/product-design.md) | [认证与商品 API](api/openapi.yaml) |
| 字典 | [字典规则与缓存](design/dictionary-design.md) | [字典 API](api/dictionary.yaml) |
| 仓库与库存 | [仓库管理设计](design/warehouse-design.md)、[库存设计与学习指南](design/inventory-design.md) | [库存 API](api/inventory.yaml)、[履约 API](api/fulfillment.yaml) |
| 订单履约 | [多仓与订单](design/fulfillment-design.md) | [履约 API](api/fulfillment.yaml) |
| 渠道导入 | [外部事实与任务处理](design/channels-design.md) | [渠道 API](api/channels.yaml) |

`api/openapi.yaml` 为契约主入口，其他 YAML 通过相对引用关联。迁移命令集中维护于 README 和数据库指南，业务设计不重复维护历史升级步骤。
