# 菜单、角色与用户授权

本设计是当前运行基线。旧文档中的“管理员/业务员”代表此前固定角色，业务权限以本文件、`internal/access/catalog.go` 和接口实际检查为准。

## 一、关系与边界

```mermaid
flowchart LR
  User[用户] --> UserRole[用户角色关系]
  UserRole --> Role[启用角色]
  Role --> RolePermission[能力及其数据范围]
  RolePermission --> Catalog[代码能力目录]
  Catalog --> Snapshot[授权快照]
  Menu[递归菜单树] --> Snapshot
  Snapshot --> Registry[前端 route_id 组件注册表]
```

- `role_permissions` 是唯一业务授权来源，没有 `role_menus`、用户直接授权或角色继承。多个启用角色按能力取并集。
- 菜单只描述导航。模块在根层、目录递归嵌套、页面是叶子；页面 `route_id` 全局唯一。禁止任意组件路径、外链和 iframe。
- 目录勾选只表示当前能力集合，不授予未来新增能力。菜单停用影响导航与页面入口，不隐式撤销已有 API 能力。
- `order:read`、`order:cancel` 独立具有 `own/all` 范围。“本人”只包含本人创建的手工订单；查询全部不代表可取消全部。发货能力固定覆盖全部订单。
- 超级管理员是初始化身份，不由角色代码推导，也不能通过普通授权产生。其身份、状态和角色关系不允许管理接口修改；可以自行修改密码。

## 二、请求执行

1. Cookie 会话经过 `auth.Authenticate` 校验。每个请求从数据库读取最新用户状态、启用角色和能力，不缓存旧授权。
2. 路由按具体能力检查。辅助选项使用独立 `/lookups/*` 接口，避免为了下单而授予商品、仓库维护权限。
3. 订单应用服务再检查当前能力和资源范围，成功请求的幂等重放也必须先通过当前授权。系统导入仍使用独立系统身份。
4. 管理写先锁 `access_state`，再重新装载执行者能力，检查幂等键、目标版本及保护规则；同事务更新业务关系、审计和修订号。
5. 已获准进入执行的普通业务请求可以完成；下一次请求采用最新权限。管理写在共同结构锁内再次检查，避免并发授权变更造成覆盖。

## 三、主要接口

完整字段见 [授权 OpenAPI](access.yaml)。集合替换用 `PUT`，创建和密码重置用 `POST`，账号删除用 `DELETE`。管理写成功统一返回 `{id, version}`，状态码 200；创建不自动赋予角色。

| 接口 | 用途 |
| --- | --- |
| `GET /auth/me` | 身份、姓名、超级管理员标记、角色摘要 |
| `GET /auth/access` | 一致快照：能力、逐能力范围、route_ids、递归导航及两个修订号 |
| `GET /permissions/tree` | 代码能力目录和导航/页面/能力授权树 |
| `GET /menus/tree` | 含停用项的平铺管理列表，前端构造树表格 |
| `GET /menus/route-options` | 已注册页面标识和图标允许列表 |
| `POST /menus`、`PUT /menus/{id}`、`PUT /menus/{id}/status` | 菜单维护与状态 |
| `GET /roles`、`GET /roles/{id}`、`POST /roles`、`PUT /roles/{id}` | 角色资料 |
| `GET/PUT /roles/{id}/permissions` | 显式能力集合；修改仅超级管理员 |
| `GET /roles/{id}/users` | 成员分页 |
| `PUT /roles/{id}/status` | 角色启停，后续请求即时生效 |
| `GET /users`、`GET /users/{id}`、`POST /users`、`PUT /users/{id}` | 普通账号和姓名维护 |
| `PUT /users/{id}/roles` | 完整角色集合；仅超级管理员 |
| `PUT /users/{id}/status`、`DELETE /users/{id}` | 启停、逻辑删除及会话撤销 |
| `POST /users/{id}/password-resets` | 普通账号重置密码并撤销其全部会话 |

所有管理写携带 `request_id`；修改已有记录还必须携带读取时的 `version`。集合替换的版本属于角色或用户本身，不接受半集合隐式合并。同用户同键不同内容返回 409；同内容重放首次结果，不重复审计。

密码不进入审计或普通 SHA-256 摘要。秘密字段使用独立 bcrypt 摘要验证重放，避免幂等日志降低密码存储强度。前端持久化恢复信息会移除密码，需要时重新输入原密码。

## 四、辅助查询能力

| 接口 | 任一允许能力 | 返回范围 |
| --- | --- | --- |
| `/lookups/warehouses` | warehouse:read、order:read/create、inventory:read/admit、channel:store-write、import:read | 仓库基本标识、名称、状态及默认标记，无写能力 |
| `/lookups/skus` | sku:read、order:create、inventory:admit、channel:mapping-write | SKU 选择 DTO，无商品或规格维护能力 |
| `/lookups/inventory` | inventory:read、order:create | 库存选择 DTO，无流水及他人订单详情 |
| `/lookups/channel-stores` | channel:read、import:read/submit | 店铺基本配置 DTO，无维护能力 |

仓库管理查询新增 `keyword`（名称/编码、最多 200 字符、首尾去空格、SQL 通配符按字面匹配）和 `status=active|inactive`。分页和总数使用同一筛选；默认仓库标记不作为本轮筛选项。

## 五、数据库与迁移

原 2 号用户会话与 8 号权限迁移已合并为 `000002_identity_access`。新迁移直接建立包含姓名、超级管理员标记和版本的最终用户表，以及会话、角色、用户角色、代码权限、角色权限、菜单、授权状态、管理幂等请求及审计表。不存在旧 `users.role/admin_slot` 的创建、转换或删除步骤，也不会在初始化时创建固定密码账号或已有用户的角色关系。

默认角色模板：业务员仅有本人手工订单的查询、创建与取消；仓库作业员具有库存作业、全部订单查询及发货能力。角色模板仅是数据，不参与代码特殊判断。

菜单默认最大八层，通过 `LITEOMS_MENU_MAX_DEPTH=2..32` 配置。结构写全树验证循环、父子类型、深度、编码及路由唯一性；移动会重新检查整棵子树。保护首页和系统根节点，防止维护期间失去管理入口。

当前迁移保留 1～7 号，应用启动要求版本 7，不自动迁移。空库在 `liteoms-api` 目录使用 README 中的 `migrate -path ./migrations -database <本地连接URL> up` 流程执行全部迁移，再初始化管理员。合并前旧库需要先备份需要保留的数据并重新初始化；即使旧库版本号也是 7，也不能仅修改版本记录或使用 force 绕过结构检查。2 号 down 按外键依赖顺序删除身份权限表，须先回滚后续业务迁移。受限 `demo -reset` 只重建业务演示表并保留身份权限表，不能替代旧基线的完整初始化。

## 六、代码职责与调用流程

- `internal/auth`：登录、会话及请求级身份、能力检查。
- `internal/accesshttp`：统一注册菜单、角色、用户管理接口，解析 HTTP 参数并转换响应；不直接执行 SQL。用户管理不再保留单独的转发包。
- `internal/access/query.go`：管理查询用例、分页筛选校验及只读快照事务。角色计数与分页、用户资料与角色集合、角色版本与授权分别在同一快照读取。
- `internal/access/query_repository.go`：参数化查询及结果扫描，始终使用调用方传入的连接池或事务。
- `internal/access/mutation.go` 及菜单、角色、用户文件：管理写事务、重新鉴权、版本、幂等与审计规则。

调用方向为 `server → accesshttp → access`；业务层不依赖 Gin 或 HTTP 上下文。管理查询入口仍按接口能力鉴权，内部查询方法不隐式扩大授权。此次整理不改变接口路径、响应字段或数据库结构。

## 七、验证入口

- `go test ./...`：包括纯函数、范围合并、菜单树校验、迁移最高版本等检查。
- 设置 `LITEOMS_TEST_DSN` 后执行 `scripts/test-integration.ps1`：随机隔离库验证管理幂等、版本、撤权、密码重放及既有订单/库存事务；不触碰演示业务库。
- `internal/access/service_test.go`：管理授权集成场景；`internal/order`：资源范围及履约验证。
- `internal/database/migration_test.go`：验证完整基线回滚后无遗留表，再执行全部迁移，核对最终结构、角色与权限种子。
- 普通测试未设置连接时会跳过 MySQL 用例，不能据此宣称迁移或真实事务已通过。
