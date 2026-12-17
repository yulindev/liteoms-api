# 字典设计与阅读指南

## 1. 业务边界

字典管理可维护的业务选项，不管理订单状态机、角色、权限、仓库或 SKU。首版内置订单取消原因 `order_cancel_reason`、库存盘点原因 `inventory_adjustment_reason`；业务请求提交稳定编码，单据同时保存当时名称。改名、排序、停用不改写历史单据。

字典类型与选项维护按具体能力授权，已登录用户可读取可用快照。暂不提供删除、级联启用、层级字典、多语言及任意扩展 JSON；后续按真实需求增加独立字段或关系。

## 2. 结构与约束

- 类型编码全局唯一，选项编码在类型内唯一；编码仅小写字母、数字、下划线，以字母开头，最长64。创建后不可改。
- 类型名称/选项名称最多100字符，说明最多1000字符，排序0～1000000，按排序、ID稳定排列。
- 类型来源由服务端设置为 builtin/custom，客户端不能修改。内置身份保留，名称、说明、排序、启停允许维护。
- 停用类型只影响有效性，不改子项自身状态。恢复类型后只有自身启用的子项可用。
- 最多100类型、每类型200项（含停用）；可用快照 JSON 不超过1MiB，写事务中检查，超出回滚。分页查询仍可查询停用资料。
- 记录 version 用于并发编辑；全局 dictionary_revision 为十进制字符串，dataset_id 区分重建后的数据集。真实变化才递增；无变化写入仍保存幂等结果。

## 3. 代码拆分

| 文件 | 职责 |
| --- | --- |
| model.go | 协议类型、容量限制和输入形状 |
| handler.go | 路由、身份、参数及HTTP响应 |
| service.go | 写事务、幂等、版本、审计及管理查询编排 |
| repository.go | 记录读取和事务内有效选项校验 |
| snapshot.go | 同一只读快照、过滤、ETag |
| dictionary_test.go | 真实MySQL与HTTP回归 |

```mermaid
sequenceDiagram
    participant UI as 管理页面
    participant API as 字典服务
    participant DB as MySQL事务
    UI->>API: 原请求ID、资源ID、期望版本、完整变更
    API->>DB: 占用操作人+请求ID
    alt 已成功且内容一致
        DB-->>API: 首次结果
    else 新请求
        API->>DB: 锁全局状态→类型→选项
        API->>DB: 校验版本、唯一性、容量
        API->>DB: 保存资源、版本、审计和首次结果
        API->>DB: 提交
    end
    API-->>UI: 最新资源与全局版本
    UI->>API: 强制获取可用字典快照
```

管理写操作用低频全局锁保证容量与版本正确，不把数据库锁搬到前端。业务操作先占用幂等请求，再对类型和选项加共享锁，最后按原业务顺序锁订单/库存；与字典停用互斥直至提交。已成功请求先重放，不因随后停用原因而失败。失败事务不留下半成品请求或审计。

## 4. 接口

完整契约见 [dictionary.yaml](../api/dictionary.yaml)，主契约已引用。管理端使用独立列表和详情，不能从只含可用项的缓存推导停用数据。

- GET/POST /dictionary-types
- GET/PUT /dictionary-types/{id}
- PUT /dictionary-types/{id}/status
- GET/POST /dictionary-types/{id}/items
- GET/PUT /dictionary-types/{id}/items/{itemId}
- PUT /dictionary-types/{id}/items/{itemId}/status
- GET /dictionaries/snapshot

管理PUT资料字段完整替换名称、说明、排序，编码不接收；状态PUT只替换status。写请求均包含request_id，修改还须expected_version。200返回首次结果；同一操作人同键不同内容409。无变化不制造审计。400无效输入，401未登录，403权限不足，404资源或归属不存在，409编码/版本/容量/幂等冲突，500服务异常。

快照只含启用类型及其启用项，包括没有选项的启用类型；响应有dataset_id、revision、types。先鉴权再比较If-None-Match，304无正文，Cache-Control: private, no-cache，ETag绑定账号、角色、数据集及版本。

## 5. 前端缓存与管理交互

页面位于现有内容区：宽屏左300px类型列表、右类型摘要与选项表；窄屏使用 `BaseDrawer` 选择类型。筛选、分页、加载、失败分别管理。左筛选不清空右侧当前类型，URL使用type_id。编辑使用 `BaseModal` 和公共 `SchemaForm`，读取最新版本；切换类型保护脏表单和未确认写入，停用使用 `PagePopconfirm` 说明影响。

认证后读取全量快照，建立内存索引并写sessionStorage。其他页面通过useDictionary访问，不重复发接口。账号+角色隔离；刷新保留、正常关闭标签页后清除；注销/过期清当前作用域。焦点恢复且超过5分钟时条件刷新，写成功强制刷新。请求去重、取消及序号阻止旧响应覆盖新上下文。缓存损坏或存储不可用降级为内存；同步失败与保存失败分开提示，避免重复写入。

未知写结果持久化原请求并显式确认，禁止自动重试或换新请求ID。业务取消/盘点必须选择当前可用原因；服务端再次校验，保留自由文本说明。历史展示优先使用单据保存的名称，不读取当前名称覆盖。

## 6. 迁移与验证

第 2 号迁移建立字典自身结构与内置选项；原因快照由库存、订单各自建表时定义。字典不依赖业务表，业务演示重建保留字典配置。初始化与回滚见 [数据库指南](../database.md)。

当前取消摘要使用 `liteoms.order.cancel.v2`，库存写入使用 `liteoms.inventory.v2`。编码用于校验选项，名称快照用于保留操作时展示内容。

运行go test ./...、go vet ./...、go build ./...；真实数据库回归按README配置LITEOMS_TEST_DSN并运行scripts/test-integration.ps1。前端运行npm test和npm run build。
