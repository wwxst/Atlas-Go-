# 认证与账号

`Register` 注册 `/api/sys-user/auth`：登录、当前系统用户、刷新、退出和登录保护指标。`Handler.Require` 为受保护路由校验账号类型，`AccountID` 只应在挂载该中间件的路由中使用。普通用户 HTTP 流程及真实发送仍需阶段 C-02 实现。

- Handler 负责请求约束和统一响应。Service 负责登录保护、凭据验证、会话生命周期和状态/版本校验。Repository 使用 GORM 访问现有账号表，Redis 按旧 Java 命名空间存储会话和账号在线状态。
- Go 服务要求有效密钥和可连接的 Redis。切换时应由运维安全注入旧环境相同的 `ATLAS_AUTH_SECRET`（旧 `JWT_SECRET`）及 issuer；不要为保留会话临时生成新密钥，也不要从终端打印现有密钥。切换前验证实际会话，不以样本格式测试替代联调。
- 登录默认每 60 秒最多每 IP 60 次、每账号 20 次，bcrypt 并发 8。默认只信任连接来源；确需代理转发时配置 `ATLAS_AUTH_TRUSTED_PROXIES`，仅填写明确受控的代理地址或 CIDR。生产部署禁止信任所有来源。
- 写入/校验失败不会生成有效会话或代替成功；活动状态独立于权限。密码哈希和 Token 不写日志，错误响应不会回显凭据。

## 空库初始化管理员

先在确认为空的目标库执行 Goose。通过受控工具将一行新密码传给 `atlas-api bootstrap-admin <用户名> <昵称>` 的标准输入。不要把密码放到参数或 shell 历史中。可使用 `go run ./cmd/api bootstrap-admin <用户名> <昵称>`（相同标准输入），镜像则用 `docker run -i ... <镜像> bootstrap-admin <用户名> <昵称>` 并注入正常配置。仅允许空 `sys_user` 且身份序列尚未分配 ID 1 的库；不会覆盖已有账号或调整历史序列。

## 测试

JWT 契约运行 `go test ./internal/auth -run TestJWTContract`。集成需独占的 PostgreSQL 17 已执行 Goose 的空库（`ATLAS_TEST_AUTH_DATABASE_URL`，运行后保留测试账号，不要指向已有或共享数据）和独占的 Redis（`ATLAS_TEST_REDIS_ADDR`，系统测试用 DB 11）。执行 `go test -race -count=1 -v ./internal/auth`；缺失环境而跳过不等于通过。
