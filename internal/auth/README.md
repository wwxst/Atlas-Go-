# 认证与账号

`Register` 注册两类账号的登录、刷新和退出，以及系统用户资料与登录保护指标。普通用户接口还包括注册、验证码、密码设置、个人资料和联系方式换绑。`Handler.Require` 为受保护路由校验账号类型，`AccountID` 只应在挂载该中间件的路由中使用。

- Handler 负责请求约束和统一响应。Service 负责登录保护、凭据验证、会话生命周期和状态/版本校验。Repository 使用 GORM 访问现有账号表，Redis 按旧 Java 命名空间存储会话和账号在线状态。
- Go 服务要求有效密钥和可连接的 Redis。切换时应由运维安全注入旧环境相同的 `ATLAS_AUTH_SECRET`（旧 `JWT_SECRET`）及 issuer；兼容标准 Base64 有填充和无填充的旧密钥。不要为保留会话临时生成新密钥，也不要从终端打印现有密钥。切换前验证实际会话，不以样本格式测试替代联调。
- 认证 JSON 请求体最多 16 KiB，读取期限 5 秒。登录默认每 60 秒最多每 IP 60 次、每账号 20 次，bcrypt 并发 8。默认只信任连接来源；确需代理转发时配置 `ATLAS_AUTH_TRUSTED_PROXIES`，仅填写明确受控的代理地址或 CIDR。生产部署禁止信任所有来源。
- Redis 验证码原子执行 60 秒发送间隔、上海自然日额度、5 分钟有效期、失败上限和单次消费；应用 Redis 客户端不会因通信错误自动重放命令。登录、重置和换绑验证码还绑定签发时的账号，避免联系方式换绑后旧验证码被另一个账号消费；切换或回退后，这些场景的在途验证码需重新获取。该规则不影响注册验证码、JWT 或 Redis Session。
- 通过 PostgreSQL 中现有配置实际调用阿里云、腾讯云或 SMTP。发送密钥由 `STORAGE_ENCRYPTION_KEY` 或优先的 `ATLAS_AUTH_CREDENTIAL_KEY` 解密；密钥缺失或发送失败返回 500，不提供模拟成功。SMTP 仅支持 `SSL`/`STARTTLS`，禁止 `NONE`，TLS 失败不得降级。该决策已正式确认；目标环境 TLS 中继真实投递及旧 `NONE` 配置迁移是正式切换前的验收条件，不阻塞代码合并。
- 写入/校验失败不会生成有效会话或代替成功；活动状态独立于权限。密码哈希和 Token 不写日志，错误响应不会回显凭据。

## 空库初始化管理员

先在确认为空的目标库执行 Goose。通过受控工具将一行新密码传给 `atlas-api bootstrap-admin <用户名> <昵称>` 的标准输入。不要把密码放到参数或 shell 历史中。可使用 `go run ./cmd/api bootstrap-admin <用户名> <昵称>`（相同标准输入），镜像则用 `docker run -i ... <镜像> bootstrap-admin <用户名> <昵称>` 并注入正常配置。仅允许空 `sys_user` 且身份序列尚未分配 ID 1 的库；不会覆盖已有账号或调整历史序列。

## 测试

JWT 契约可运行 `go test ./internal/auth -run TestJWTContract`。完整认证集成需独占的 PostgreSQL 17 已执行 Goose 的空库（`ATLAS_TEST_AUTH_DATABASE_URL`，会创建测试账号和修改 SMTP 配置，不要指向已有或共享数据）和独占的 Redis（`ATLAS_TEST_REDIS_ADDR`，认证测试用 DB 11–13）。执行 `go test -race -count=1 -v ./internal/auth`；缺失环境而跳过不等于通过。TLS 测试只通过本机环回向隔离接收端投递合成消息。
