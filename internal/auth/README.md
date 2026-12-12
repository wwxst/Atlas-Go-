# 认证与账号

`Register` 注册两类账号的登录、刷新和退出，以及系统用户资料与登录保护指标。普通用户接口还包括注册、验证码、密码设置、个人资料和联系方式换绑。`Handler.Require` 为受保护路由校验账号类型，`AccountID` 只应在挂载该中间件的路由中使用。

- Handler 负责请求约束和统一响应。Service 负责登录保护、凭据验证、会话生命周期和状态/版本校验。Repository 使用 GORM 访问现有账号表，Redis 按旧 Java 命名空间存储会话和账号在线状态。
- Go 服务要求有效密钥和可连接的 Redis。切换时应由运维安全注入旧环境相同的 `ATLAS_AUTH_SECRET`（旧 `JWT_SECRET`）及 issuer；兼容标准 Base64 有填充和无填充的旧密钥。不要为保留会话临时生成新密钥，也不要从终端打印现有密钥。切换前验证实际会话，不以样本格式测试替代联调。
- 认证 JSON 请求体最多 16 KiB，读取期限 5 秒。登录默认每 60 秒最多每 IP 60 次、每账号 20 次，bcrypt 并发 8。默认只信任连接来源；确需代理转发时配置 `ATLAS_AUTH_TRUSTED_PROXIES`，仅填写明确受控的代理地址或 CIDR。生产部署禁止信任所有来源。
- Redis 验证码原子执行 60 秒发送间隔、上海自然日额度、5 分钟有效期、失败上限和单次消费；应用 Redis 客户端不会因通信错误自动重放命令。登录、重置和换绑验证码还绑定签发时的账号，避免联系方式换绑后旧验证码被另一个账号消费；切换或回退后，这些场景的在途验证码需重新获取。该规则不影响注册验证码、JWT 或 Redis Session。
- 通过 PostgreSQL 中现有配置实际调用阿里云、腾讯云或 SMTP。发送密钥由 `STORAGE_ENCRYPTION_KEY` 或优先的 `ATLAS_AUTH_CREDENTIAL_KEY` 解密；密钥缺失或发送失败返回 500，不提供模拟成功。SMTP 仅支持 `SSL`/`STARTTLS`，禁止 `NONE`，TLS 失败不得降级。该决策已正式确认；目标环境 TLS 中继真实投递及旧 `NONE` 配置迁移是正式切换前的验收条件，不阻塞代码合并。
- 写入/校验失败不会生成有效会话或代替成功；活动状态独立于权限。密码哈希和 Token 不写日志，错误响应不会回显凭据。

## 管理端系统用户（D-02）

`Handler.RegisterSystemManagement` 在系统用户鉴权组挂载 `GET/POST /api/sys-user/sys-users`、`PUT /api/sys-user/sys-users/{id}`、`PATCH /api/sys-user/sys-users/{id}/status`、`PATCH /api/sys-user/sys-users/{id}/password`、`POST /api/sys-user/sys-users/{id}/avatar` 和 `DELETE /api/sys-user/sys-users/{id}`。列表、创建和编辑只返回安全资料、数字 ID、数据库时间和在线标志；已有头像引用映射为 `/files/{id}`。头像上传写入 `storage.Service` 后更新引用，删除账号提交成功后清理头像文件；文件读取见 `internal/storage`。

`systemManagementService` 负责写事务和 ID 1 停用保护。创建由 identity 分配 ID；用户名大小写不敏感唯一性由 PostgreSQL 保证。编辑只写用户名和昵称。创建和编辑回显前重读真实资料，在线读取失败回滚。密码使用 bcrypt；状态写入（含同状态提交）或重置密码原子递增 `auth_version`，旧 Access/Refresh 无法通过数据库校验，无需批量删除 Redis Session。

`go test ./internal/auth -run TestManagedSystem` 验证表单和分页边界；`TestChannelsIntegration` 在迁移后的 settings 独占库及真实 Redis 验证鉴权、分页、写入、回滚和凭据失效。缺少依赖时跳过不算验收通过。

## 管理端普通用户（D-03）

`Handler.RegisterUserManagement` 在已要求系统用户身份的路由组挂载 `GET /api/sys-user/users`、`PUT /api/sys-user/users/{id}` 和 `PATCH /api/sys-user/users/{id}/status`。启停与凭据失效语义见[阶段 D 设计](../../docs/design/phase-d-management.md#d-03-启停与凭据失效)。

管理 Handler 与独立的 `userManagementService` 复用既有 GORM Repository、联系方式规范化及 Redis 活动标记。列表只查安全字段、一次 MGET 查询活跃账号；停用账号离线。编辑在 Service 事务中完整替换昵称、手机号、邮箱，至少保留一种联系方式，不受渠道开关限制，不改密码、版本、状态或会话。冲突由 PostgreSQL 唯一约束兜底；写后重读真实资料和时间，在线查询失败则回滚。列表/编辑沿用字符串 ID、无时区后缀的 UTC 时间和既有包装。

`go test ./internal/auth -run TestManagedUser` 验证输入边界；实际分页、编辑、权限与在线状态由 settings 独占库的 `TestChannelsIntegration` 覆盖，在线依赖故障后的写入回滚由 `TestUserAuthIntegration` 覆盖。依赖缺失导致 SKIP 不算验收通过。

## 空库初始化管理员

先在确认为空的目标库执行 Goose。通过受控工具将一行新密码传给 `atlas-api bootstrap-admin <用户名> <昵称>` 的标准输入。不要把密码放到参数或 shell 历史中。可使用 `go run ./cmd/api bootstrap-admin <用户名> <昵称>`（相同标准输入），镜像则用 `docker run -i ... <镜像> bootstrap-admin <用户名> <昵称>` 并注入正常配置。仅允许空 `sys_user` 且身份序列尚未分配 ID 1 的库；不会覆盖已有账号或调整历史序列。

## 测试

JWT 契约可运行 `go test ./internal/auth -run TestJWTContract`。完整认证集成需独占的 PostgreSQL 17 已执行 Goose 的空库（`ATLAS_TEST_AUTH_DATABASE_URL`，会创建测试账号和修改 SMTP 配置，不要指向已有或共享数据）和独占的 Redis（`ATLAS_TEST_REDIS_ADDR`，认证测试用 DB 11–13）。执行 `go test -race -count=1 -v ./internal/auth`；缺失环境而跳过不等于通过。TLS 测试只通过本机环回向隔离接收端投递合成消息。
