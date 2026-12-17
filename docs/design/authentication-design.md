# 认证与执行身份设计

## 1. 会话认证

`internal/auth/auth.go` 注册登录、当前用户、当前能力、退出和修改密码接口。登录校验启用状态和 bcrypt 密码哈希，生成随机凭证；数据库保存凭证摘要和到期时间，浏览器接收 `liteoms_session` Cookie。会话有效期为 24 小时，Cookie 使用 HttpOnly、SameSite Strict；Secure 由 `LITEOMS_COOKIE_SECURE` 控制。

`Authenticate` 从 Cookie 读取凭证并查找未过期会话与启用用户，再装载用户能力。`Require` 对路由要求的能力执行校验；资源范围等业务规则还需要服务层检查。角色、能力和数据范围见 [授权设计](access-design.md)。

退出撤销当前会话并清除 Cookie。修改密码验证当前密码，在事务中更新密码并删除该用户会话；客户端需重新登录。用户状态变更和管理员重置密码的具体行为应同时查阅授权模块及其测试。

## 2. 人工与系统身份

`internal/identity/actor.go` 用 `Actor` 表达可信执行身份。`identity.User` 从认证用户构造人工身份并携带能力；`identity.ImportWorker` 构造内部导入工作器身份。系统身份不能通过 HTTP 正文直接指定，也不能通过 `Actor.Can` 获取人工能力。

人工及导入任务的业务授权与审计边界见 [渠道与导入设计](channels-design.md)。变更身份结构时还应检查库存、订单和导入的幂等摘要与审计记录。

## 3. 阅读路径

1. `internal/auth/auth.go`：会话生命周期与鉴权中间件。
2. `internal/identity/actor.go`：人工和系统执行身份。
3. `internal/access` 与 [授权设计](access-design.md)：能力、角色和数据范围。
4. `internal/auth/auth_test.go`：认证和授权测试入口。
