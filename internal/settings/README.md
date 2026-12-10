# 系统设置

当前实现登录渠道配置的查询与修改：`GET /api/sys-user/auth-channels`、`PUT /api/sys-user/auth-channels/{phone|email}`。短信服务商、SMTP 管理配置和短信模板登记仍待阶段 D 后续切片实现，不将认证模块已有的发送实现当成管理接口。

- 应用组装时把路由挂载到 `auth.Handler.Require(auth.System)` 保护的组中；普通用户和无效会话不能访问。
- Handler 校验路径、请求体大小/读取期限和两个必填布尔字段，使用既有响应包装。
- Service 显式创建事务，Repository 使用已有 GORM 访问 `sys_config`。按固定顺序锁定两个总开关，至少保留一个开启；业务拒绝为 `40018`。所选渠道的总开关和验证码开关一起提交，缺失记录导致整次回滚，不自动补种。
- 每次读取数据库，不加缓存；非法/缺失布尔配置是错误而不是关闭。该模块不保存密码、不投递验证码、不修改历史迁移。

## 测试

单元测试：`go test ./internal/settings`。完整集成用例 `TestChannelsIntegration` 需要独占已 Goose 初始化的 PostgreSQL 17 空账号库 `ATLAS_TEST_SETTINGS_DATABASE_URL` 和独占 Redis `ATLAS_TEST_REDIS_ADDR`（DB 10）；不得指向已有/共享环境。用例创建账号并修改/删除测试库配置，不能重复使用同一库，需重新准备可丢弃的空库。

`go test -race -count=1 -v ./internal/settings` 覆盖真实 HTTP/权限、渠道立即生效、密码/验证码开关区别、缺失配置回滚、非法值、并发关闭及 Redis 故障拒绝。CI 为 settings 单独创建库，避免与 auth 测试并发互相污染；缺环境跳过不算集成通过。
