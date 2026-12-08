# LiteOMS API

当前服务提供 HTTP 健康检查，并在启动时验证 MySQL 连接。需要 Go 1.27.4 或更新的兼容版本及 MySQL 8.4。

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

新增受保护接口时，在 Gin 路由组使用 `auth.Handler.Authenticate()` 校验会话。需要管理员权限的接口在认证之后使用 `auth.RequireRole("admin")`，并通过 `auth.CurrentUser(c)` 获取当前用户。会话无效返回 401，角色不符返回 403。

管理员可使用 `POST /users` 创建业务员，`GET /users` 分页查询，`PATCH /users/{id}/status` 启用或禁用，`DELETE /users/{id}` 逻辑删除。删除将状态设为 `deleted` 并撤销会话，用户记录和账号名保留，列表不显示已删除账号。禁用同样撤销会话，重新启用后需要重新登录。接口仅允许操作业务员，参数和响应见 OpenAPI 文档。

商品功能需要先执行第 3 号数据库迁移。登录用户可查询商品列表和详情（包含草稿与下架商品）；管理员可创建、编辑和上下架商品。创建时同时生成一个默认 SKU，商品与 SKU 编号创建后不可更改，价格以整数分保存。首版页面仅维护默认 SKU，库存和多规格维护尚未实现。接口契约见 OpenAPI 文档。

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
