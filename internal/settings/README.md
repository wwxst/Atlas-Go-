# 系统设置

当前实现以下管理接口，均为既有前端契约；集中在 [PR #10](https://github.com/wwxst/Atlas-Go-/pull/10) 待合并：

| 接口 | 职责 |
| --- | --- |
| `GET /api/sys-user/auth-channels`、`PUT .../{phone\|email}` | 登录渠道及验证码四开关（D-01） |
| `GET/PUT /api/sys-user/login-settings` | 两个登录总开关和短信服务商选择（D-04） |
| `GET/PUT /api/sys-user/login-providers/sms/aliyun` | 阿里云短信配置 |
| `GET/PUT /api/sys-user/login-providers/sms/tencent` | 腾讯云短信配置 |
| `GET/PUT /api/sys-user/login-providers/email` | SMTP 邮件配置 |
| `GET/POST /api/sys-user/sms-templates`、`PUT/DELETE .../{id}` | 本地短信模板分页、登记、完整编辑和删除（D-05） |

D-01/D-04/D-05 已通过各自代码门禁，随 [PR #10](https://github.com/wwxst/Atlas-Go-/pull/10) 待合并，见[开发进度](../../docs/development/progress.md)。不实现消息通知 API 或短信营销投递。

## 职责与依赖

- `app` 使用同一个 `auth.Handler.Require(auth.System)` 路由组挂载渠道及服务商 Handler；普通用户、无效会话不能访问，Redis 故障不放行。
- Handler 校验路径、16 KiB/5 秒 JSON 边界和表单类型/长度，使用既有响应包装。布尔值、可留空的秘密字段区分缺失/null 与显式 false/空串；敏感输入不写日志。
- 渠道 `Service` 显式事务按固定顺序锁定两个总开关，至少保留一个开启，否则 `40018`。所选渠道两行同时更新，缺失配置回滚。
- `ProviderService` 负责登录方式和短信/SMTP 配置，独立于认证发送端；`repository` 仅使用既有 GORM 读写 `sys_config`，不隐式插入、不隐藏事务。
- 登录方式修改沿用相同总开关锁顺序，再锁服务商行；不改验证码开关。服务商多行原子保存，按键顺序锁定，任何影响行数异常或加密错误都失败。
- 复用 `platform/credential.Cipher` 和 `cfg.Auth.CredentialKey`（部署环境注入），AES-256-GCM 格式与旧 Java 兼容。首次保存必须提供非空白密钥，已有密文时空白保留；新密钥按原字符串加密，不剥离首尾空白。
- GET/PUT 响应不包含 Secret、SMTP 密码或密文，查询不解密。`configured` 仅说明配置已填写，并非云端/邮件投递验证。缺失配置行或非法端口数值返回服务器错误。
- SMTP PUT 仅允许 `SSL`/`STARTTLS`；旧 `NONE` 记录可读取以便修正，但 `configured:false`，不静默迁移。保存配置不向外发消息，不验证云端凭据。
- `TemplateService` 显式管理模板写事务，`templateRepository` 只持久化既有 sms_template 表。写后读取真实 identity、触发器时间和变量 JSON，读取失败亦回滚；唯一约束兜底重复登记，不依赖先查后写。删除只移除登记，由既有外键将通知引用置空，不删除通知数据。
- 模板 Handler 保留分页默认20/最大100、枚举与 UTF-16 长度、非空布尔和非null变量数组边界；变量最多20个且为不重复的有界 ASCII 标识符。模板数字 ID 及无时区后缀 UTC 时间沿用前端契约；不把 GORM 模型直接返回 HTTP。
- 每次直接读数据库，无配置缓存；不修改历史迁移。真实发送由 auth 负责，目标 TLS SMTP/云短信投递仍为切换验收待办。

## 测试

单元测试：`go test ./internal/settings`。完整集成入口 `TestChannelsIntegration` 需要独占已 Goose 初始化的 PostgreSQL 17 空账号库 `ATLAS_TEST_SETTINGS_DATABASE_URL` 和 Redis `ATLAS_TEST_REDIS_ADDR`（独占 DB 10）；不得指向已有/共享环境。

该用例创建账号、修改/删除配置与模板，并临时创建故障注入函数/触发器以验证写入/写后读取失败的真实事务回滚；不能重复使用同一库，需重新准备可丢弃的空库。服务商和模板场景在同一生命周期执行，不另起相互污染的测试。所有凭据为合成数据，不调用外部提供商。模板用例还验证筛选/排序/数字 ID、完整替换和并发唯一性、损坏 JSON 拒绝及通知外键置空和数据保留。

`go test -race -count=1 -v ./internal/settings` 验证真实 HTTP/权限、渠道即时生效、密码/验证码开关区别、密钥加密和空白保留、不回传、配置缺失/非法及回滚、跨接口总开关锁等待、并发关闭、Redis 故障拒绝。锁等待用 `pg_blocking_pids` 观察实际数据库阻塞后再释放；原八轮并发是压力回归，不作为确定性锁重叠证明。

CI 为 settings 单独创建迁移库，与 auth 测试数据库及 Redis DB 隔离；环境缺失时 SKIP 不算真实集成通过。本机 race/lint/Docker 未执行时单独报告，不拿单元测试成功替代门禁。
