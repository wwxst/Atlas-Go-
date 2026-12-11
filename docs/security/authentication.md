# 认证与会话安全要求

本文档记录 Go 后端必须兼容的现有认证语义。具体接口请求/响应见 [前端接口兼容基线](../api/frontend-compatibility.md)。

## 1. 账号类型

系统包含两类账号：

- 系统用户：用户名和密码登录，权限范围为 admin。
- 普通用户：手机号或邮箱注册/登录，权限范围为 user。

两类账号可以共用认证基础设施，但账号类型、权限范围和 Session 必须相互隔离。

## 2. Token 契约

| Token | 默认有效期 | 用途 |
| --- | --- | --- |
| Access Token | 30 分钟 | 调用受保护 API |
| Refresh Token | 30 天 | 换取新的 Access Token |

公共 claims：

| Claim | 说明 |
| --- | --- |
| sub | 账号主键的字符串形式 |
| accountType | SYS_USER 或 USER |
| sessionId | 当前登录会话 |
| scope | admin 或 user |
| tokenType | access 或 refresh |

普通用户 Token 额外携带 passwordVersion；系统用户 Token 额外携带 authVersion。

资源 API 只接受 Access Token；Refresh API 只接受 Refresh Token。必须验证签名、issuer、有效期、账号类型和 tokenType。

## 3. Redis Session

- 登录或注册成功时创建新的 sessionId。
- Redis Key 沿用 auth:session:{accountType}:{sessionId}。
- Session TTL 与 Refresh Token 生命周期一致。
- 每个受保护请求都检查 Redis Session。
- Logout 删除当前 Session；后续受保护请求和 Refresh 必须拒绝旧 Token。
- Redis 不可用时 fail closed，不得跳过 Session 检查放行。
- Refresh Token 在当前 Session 生命周期内不轮换，这是现有契约，不擅自改变。

## 4. 密码与版本失效

- 密码使用 bcrypt 哈希。
- 普通用户修改或重置密码、或由管理员成功写入状态时，递增 `password_version`。访问和刷新均核对数据库中的状态和版本；重新启用不会恢复旧凭据，无需批量删除 Redis Session。
- 系统用户重置密码或变更状态时递增 auth_version。
- 系统用户受保护请求需要核对当前状态和 auth_version；停用、密码重置或版本变化后旧 Token 失效。
- 重新启用系统用户不能恢复旧版本 Token。

## 5. 验证码

验证码用于当前认证流程，必须具备：

- 安全随机生成。
- 有效期。
- 发送间隔限制。
- 每日发送次数上限。
- 错误尝试次数限制。
- 一次性消费，防止并发重复使用。
- 按账号类型、联系方式和业务场景隔离。

验证码发送和校验失败必须明确返回错误，不得将 Redis 故障伪装成验证码错误或频率限制。

## 6. 登录保护

登录入口按既有业务要求实施账号/IP 维度限流，并保护 bcrypt 校验资源。不得记录明文密码、密码哈希、验证码、JWT、Refresh Token 或完整联系方式。

## 7. 默认管理员

Go 版本不得把可复用的固定默认密码写入源码、迁移或公开文档。首次初始化必须通过受控方式设置管理员凭据；生产开放前必须完成管理员密码修改。初始管理员保护规则以现有接口契约为准。
