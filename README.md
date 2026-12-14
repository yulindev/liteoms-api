# LiteOMS API

当前迁移基线为 **1～7 号**，最高版本 **7**。原 2 号用户会话与 8 号权限迁移已合并为 `000002_identity_access`，直接创建最终的用户、会话、角色、能力和菜单结构；不再创建或转换旧固定角色字段。

这次合并重写了本地演示项目的初始迁移，**旧库需要重新初始化**。先停止应用并备份需要保留的数据，新建空库并调整连接配置，在本目录按下方 PowerShell 连接变量和 `migrate -path migrations -database $migrationURL up` 步骤执行 1～7 号迁移，再初始化管理员、启动应用。旧库即使已标记版本 7，也不等于新结构；不要直接修改版本号或使用 `migrate force` 绕过结构检查。`demo -reset` 保留身份权限表，不能替代旧库的完整初始化。本次代码调整不自动操作数据库。

设计与接口见 [授权设计](docs/access-design.md) 和 [授权 OpenAPI](docs/access.yaml)。菜单最大深度通过 `LITEOMS_MENU_MAX_DEPTH` 设置，默认 8、允许 2～32。

当前服务提供身份、商品、多 SKU、仓库、多仓库存、订单部分履约、模拟渠道及导入任务管理，并在启动时验证 MySQL 连接。需要 Go 1.27.4 或更新的兼容版本及 MySQL 8.4。

## 数据库准备

创建 `liteoms_dev` 数据库，并准备对该数据库有访问权限的账号。数据库迁移使用 golang-migrate 的 MySQL CLI。可用以下命令安装，并确保 Go 的可执行文件目录在 PATH 中：

```powershell
go install -tags mysql github.com/golang-migrate/migrate/v4/cmd/migrate@v4.19.1
```

迁移以版本化 SQL 管理，首个迁移验证流程，业务表随功能开发创建。

项目根目录的 `.env` 保存本地数据库连接信息。服务从当前工作目录读取该文件，已有环境变量优先。当前文件使用本机开发数据库及 root 账号，请根据实际环境修改。

`migrate` 命令不会自动读取 `.env`，运行迁移前请在 PowerShell 当前会话中设置连接信息：

```powershell
$env:LITEOMS_DB_ADDR = "127.0.0.1:3306"
$env:LITEOMS_DB_NAME = "liteoms_dev"
$env:LITEOMS_DB_USER = "root"
$securePassword = Read-Host "数据库密码" -AsSecureString
$credential = [System.Management.Automation.PSCredential]::new("database", $securePassword)
$env:LITEOMS_DB_PASSWORD = $credential.GetNetworkCredential().Password
```

以上变量只在当前 PowerShell 会话生效。使用 `migrate` 前，按照其 MySQL 驱动文档构造数据库 URL。密码含有特殊字符时应按 URL 规则编码。运行迁移时使用独立的开发数据库，并确保迁移账号具有建表权限。

```powershell
$migrationPassword = [uri]::EscapeDataString($env:LITEOMS_DB_PASSWORD)
$migrationURL = "mysql://$($env:LITEOMS_DB_USER):$migrationPassword@tcp($($env:LITEOMS_DB_ADDR))/$($env:LITEOMS_DB_NAME)"
migrate -path migrations -database $migrationURL up
```

迁移工具会维护 `schema_migrations` 版本记录。完成迁移后可移除当前会话中的 `$migrationURL` 和 `$migrationPassword`。

参考 [golang-migrate 安装说明](https://github.com/golang-migrate/migrate/tree/master/cmd/migrate) 和 [MySQL 驱动说明](https://github.com/golang-migrate/migrate/tree/master/database/mysql)。

## 初始化管理员和登录

执行数据库迁移后，在仓库根目录设置管理员账号并安全输入密码。账号最多 64 字节，密码为 8 至 72 字节。重复执行不会覆盖已有管理员或密码。

```powershell
$env:LITEOMS_ADMIN_USER = "admin"
$adminPassword = Read-Host "管理员密码" -AsSecureString
$adminCredential = [System.Management.Automation.PSCredential]::new("admin", $adminPassword)
$env:LITEOMS_ADMIN_PASSWORD = $adminCredential.GetNetworkCredential().Password
go run ./cmd/init-admin
Remove-Item Env:LITEOMS_ADMIN_PASSWORD
```

登录接口为 `POST /auth/login`，JSON 请求包含 `username` 和 `password`。成功后使用 Cookie 访问 `GET /auth/me`，调用 `POST /auth/logout` 撤销当前会话。完整契约见 `docs/openapi.yaml`。

已登录用户可调用 `POST /auth/change-password`，提交 `current_password` 和 `new_password`。新密码为 8 至 72 字节。修改成功会撤销该用户全部会话，客户端需要重新登录。

会话有效期为 24 小时。Cookie 使用 HttpOnly 和 SameSite=Strict，本地 HTTP 默认不启用 Secure。部署到 HTTPS 时设置 `LITEOMS_COOKIE_SECURE=true`。当前配置适合前后端同站点部署，跨站点部署需要结合实际域名调整 Cookie、跨域和 CSRF 策略。

新增受保护接口时，在 Gin 路由组使用 `auth.Handler.Authenticate()` 校验会话，再使用 `auth.Require("资源:能力")` 检查明确能力，通过 `auth.CurrentUser(c)` 获取当前用户。会话无效返回 401，没有能力返回 403；订单应用服务还会检查该能力对应的数据范围。不要比较角色名称或使用已移除的 `RequireRole`。

用户管理按独立能力授权：`POST /users` 创建普通账号，`GET /users` 分页查询，`PUT /users/{id}` 修改资料，`PUT /users/{id}/status` 启停，`DELETE /users/{id}` 逻辑删除；管理写携带 `request_id`，修改还须携带当前 `version`。禁用、删除和重置密码会撤销会话。超级管理员身份受保护，角色分配通过独立 `PUT /users/{id}/roles` 接口执行且仅超级管理员开放，参数和响应见 OpenAPI 文档。

商品功能需要先执行第 3 号数据库迁移。登录用户可查询商品列表和详情（包含草稿与下架商品）；管理员可创建、编辑和上下架商品。创建时同时生成一个默认 SKU，商品与 SKU 编号创建后不可更改，价格以整数分保存。支持默认 SKU 编辑及独立的多规格维护。接口契约见 OpenAPI 文档。

商品创建不再自动建库存。管理员通过 SKU 加入仓库建立零库存，再用补货登记初始数量。第 4 号迁移建立多仓库存，第 5 号迁移建立数量履约订单，第 6 号迁移建立渠道与任务。合并前的旧演示库按本文开头说明完整初始化，再按需生成演示业务数据。

## 库存接口

学习模块设计建议先阅读 [库存模块设计与阅读指南](docs/inventory-design.md)，
其中包含分层、事务、幂等和并发的图解；包级概览见 `internal/inventory/doc.go`。

登录用户可以调用 `GET /inventory`（名称、SKU 编号筛选及分页）和 `GET /inventory/{inventoryId}/movements`（流水分页）。
管理员使用 `POST /inventory/{inventoryId}/receipts` 补货，请求包含 `request_id`、正整数 `quantity` 和可选 `reason`；
使用 `POST /inventory/{inventoryId}/adjustments` 盘点，请求包含 `request_id`、非负整数 `target_on_hand`、`version` 、必填 `reason_code`（启用的库存调整原因）和 `reason`。
数量单位为件。请求标识使用 1 至 128 位英文字母、数字、下划线或连字符。

写操作将库存、流水和首次响应一并提交。相同标识及内容重放首次结果，同标识不同内容返回 409。
盘点版本过期或低于预留数量返回 409；无变化盘点保存请求结果，不写流水、不递增版本。
超时或结果未知时复用原请求标识及全部内容；页面刷新后重新确认的盘点视为新操作。
写接口返回稳定的 `code` 和 `error`；认证和角色中间件沿用已有 `error` 字段。
具体响应见 `docs/inventory.yaml`，已由主 OpenAPI 文档引用。
库存前端页面见相邻 `liteoms-web` 项目；已提供多仓库存和手工订单页面。

库存写服务在进入事务前统一校验请求标识、库存 ID、可信操作人、操作类型和输入数量；
HTTP 层只负责正文格式及字段存在性等传输校验，内部调用方仍需完成认证和授权。
幂等请求统一使用固定的 `liteoms.inventory.v2` 摘要协议；只要已存摘要与 V2 不匹配就返回冲突。
未来变更内部命令类型时不得改写摘要协议；业务语义变化需另行设计版本演进。

库存查询按三层阅读：`internal/inventory/handler.go` 解析 HTTP 参数及响应，
`query_service.go` 校验规则、计算可用库存并组织分页，
`query_repository.go` 集中 SQL、扫描和游标释放；`query_model.go` 定义明确的查询类型。
列表总数与数据采用独立普通查询，并发写入时可能短暂不一致，未使用长事务锁定查询结果。

## 启动

在仓库根目录运行：

```powershell
go run ./cmd/server
```

启动时读取当前工作目录的 `.env`，已有环境变量优先。如果文件不存在，仍可只使用环境变量。`LITEOMS_DB_ADDR` 未设置时默认为 `127.0.0.1:3306`，数据库名、账号和密码必须提供。服务启动前会验证数据库连接，连接失败会退出。数据库连接池在服务退出时关闭。

默认监听 `:8080`。设置环境变量 `LITEOMS_HTTP_ADDR` 可修改监听地址，例如：

```powershell
$env:LITEOMS_HTTP_ADDR = "127.0.0.1:8081"
go run ./cmd/server
```

监听地址使用 `主机:端口` 格式，主机可为空、IP 地址或 `localhost`，端口范围为 1 至 65535。在终端按 Ctrl+C 可触发优雅退出，服务最多等待 10 秒。

## 验证

服务启动后访问 `http://localhost:8080/health`。正常响应为 HTTP 200，内容为 `{"status":"ok"}`。该接口检查 HTTP 进程的响应能力。

在仓库根目录运行：

```powershell
go test ./...
go vet ./...
```

商品集成测试在设置 `LITEOMS_TEST_DSN` 时创建随机命名的临时数据库，执行商品迁移和回滚并在结束时删除该数据库；测试账号需有创建及删除数据库权限。未设置该变量时数据库集成测试会跳过。

## 多仓与手工订单（新基线）

设计、规则、锁顺序与阅读路径见 [多仓与订单指南](docs/fulfillment-design.md)，接口见 [履约 OpenAPI](docs/fulfillment.yaml)。

完成当前身份权限基线初始化后，下列命令可重新生成业务演示数据，只允许 `127.0.0.1:3306/liteoms_dev`，清空商品、仓库、库存、订单、渠道与任务并保留账号及授权。它们不用于合并前旧库的结构升级。先停止服务，在后端根目录执行：

```powershell
go run ./cmd/demo -reset
go run ./cmd/check-consistency
```

重建后迁移版本为 7，生成上海、杭州两仓、两个 SKU、四条库存、模拟店铺与映射及一张部分发货订单。DDL 不可整体回滚，失败保持 dirty，修复后可重新执行。空库仍使用前述 golang-migrate 连续执行 1～7 号迁移，然后初始化管理员；演示命令需要已存在启用管理员。

登录用户可查询仓库、SKU 和库存。管理员维护仓库与 SKU、补货、盘点和发货；操作员可创建、查询及取消自己的订单。支持按明细数量部分取消与分批发货，独立单据、收货快照与订单版本检查已经落地。

库存 ID 与 SKU ID 已分开；库存写路径必须使用列表的 `id`。旧标签页的单仓请求草稿不再使用。新幂等协议绑定库存 ID，旧演示请求数据不兼容，重建已清除。

## 模拟渠道与导入任务

管理员先配置渠道店铺及外部 SKU 映射，再在前端“导入与异常”上传 JSON；可下载虚构样例。默认后台工作器逐项创建渠道订单和库存预留。通过任务项详情查看错误、执行历史、外部事实与解析版本。补货后可原解析重试；改仓或改映射后先预览再重新解析。成功、处理中的任务不能直接改状态。

配置 `LITEOMS_IMPORT_WORKERS=1`（0～4；0 禁用）。工作器依赖 MySQL 8 的 SKIP LOCKED，服务连接统一 UTC，会话时区由连接池设置。数据库结构要求迁移版本 7。事务、租约和恢复规则见 [渠道导入设计](docs/channels-design.md)，完整接口见 [渠道契约](docs/channels.yaml)。

测试设置 `LITEOMS_TEST_DSN` 后，订单、导入和工作器测试建立随机隔离库并清理；未设置会跳过真实数据库场景。前端使用 `npm test` 与 `npm run build`。本地重建命令会清空演示业务数据，保留账号和会话，运行前停止旧服务。

## 服务端健壮性与回归

启动会检查迁移版本 7、dirty、必要结构及单号排序规则，不符合要求时退出；不会自动迁移。`/health` 检查进程存活，`/ready` 检查数据库就绪并受一秒总截止约束。每个响应的 `X-Request-ID` 可关联安全结构化日志，不同于业务幂等请求号。

外部单号按统一大小写规则处理；合并前旧库按本文开头说明完整初始化，不使用仅保留身份权限表的演示重建命令升级。对账检查实际库存流水余额、连续性、出库来源和预留事件；任务详情使用同一个只读快照。

设置 `LITEOMS_TEST_DSN` 后运行 `./scripts/test-integration.ps1`，会执行真实 MySQL 回归、静态检查和构建；缺少连接配置直接失败。详细规则见 [服务端健壮性与运行检查](docs/operational-hardening.md)。

## 通用字典

已实现字典类型、字典项管理及全量可用快照。设计与接口见 [字典设计指南](docs/dictionary-design.md) 和 [字典 OpenAPI](docs/dictionary.yaml)。管理员维护，登录用户读取；取消订单与盘点调整必须提交原因编码，并保存名称快照。

第 7 号迁移负责字典结构，身份与权限已整理到第 2 号初始迁移。空库统一执行当前 1～7 号迁移；合并前建立的旧库按本文开头说明重新初始化，不直接套用旧的增量升级步骤。应用启动不自动迁移。
