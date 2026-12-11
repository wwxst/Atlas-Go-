# Atlas Go 开发规范

本页描述 Atlas 的 Go 实现边界；运行命令和验收见[测试与验收](quality-gates.md)。

## 包与分层

- `cmd` 只负责进程入口；`internal` 存放项目内部实现，`internal/app` 显式组装依赖。模块边界见[总体架构](../architecture/overview.md)。
- Handler 负责路由、输入校验、认证身份和响应映射，不直接操作 GORM、Redis 或外部服务 SDK。
- Service 负责业务规则、账号状态、资源归属和事务边界；Repository 负责 PostgreSQL 持久化，不负责 HTTP 语义。Redis、SMTP、短信与 OSS 调用通过相应设施封装。
- 配置集中解析并在启动时校验，依赖通过构造函数传入，不使用包级可变连接或隐式初始化。
- 使用 `gofmt`。注释用于解释不明显的业务约束和兼容原因，不要求逐函数注释、统一注释语言或每个模块都有 README。
- 若采用代码生成器，保留生成器、版本、源文件及命令；修改源文件后重新生成，不手改产物。

## HTTP 与错误

- 请求与响应结构独立于 GORM Model。输入格式、长度与范围在 HTTP 边界校验；分页有上限，查询排序字段使用白名单。
- 路径、方法、默认值、camelCase 字段、分页、统一响应和错误码遵循[前端兼容契约](../api/frontend-compatibility.md)。普通用户 ID 输出十进制字符串，系统用户和存储 ID 沿用数字契约。
- 使用 `errors.Is` / `errors.As` 判断原因，跨层包装用 `%w` 保留错误链。数据库、Redis 和外部服务故障不能伪装成空结果或成功。使用统一 HTTP 错误映射，不暴露 SQL、堆栈、内部路径或敏感值。
- `context.Context` 沿请求和 I/O 调用传递。PostgreSQL、Redis 与外部服务设置明确的连接及操作超时；后台任务响应应用关闭信号，不使用无界并发或重试。

## PostgreSQL 与 GORM

- PostgreSQL 17 是唯一主数据库，GORM 是唯一业务 ORM；pgx 是 PostgreSQL 驱动的间接依赖。未经 ADR 和人工批准，不引入 sqlc 或平行数据访问框架。
- 结构变更只通过仓库中的 Goose SQL 迁移，不在应用启动时调用 GORM AutoMigrate。历史迁移、数据保护和时间语义见[数据库迁移策略](../database/migration-strategy.md)。
- GORM 事务显式放在 Service 用例边界，不藏在 Repository 或通用封装中。唯一性由 PostgreSQL 约束兜底，不能只依赖先查后写。
- 查询只读取需要的列；更新明确指定字段，不用 `Save` 做隐式 upsert。SQL 绑定参数，动态标识符来自白名单；复杂查询按需要保留独立 SQL 文件。
- BIGINT 主键用 `int64`，现有不带时区的时间戳按 UTC 读写。

## 安全

- 密码使用 bcrypt；JWT 与 Redis Session 遵循[认证与会话安全](../security/authentication.md)，Redis 不可用时拒绝受保护请求。验证码使用安全随机数并保持过期、限流及一次性消费约束。
- 密钥、密码、Token、验证码和完整敏感联系方式不得出现在日志、错误响应或测试报告。Secret 通过环境变量或受控密钥配置注入，不写入仓库；本地默认配置不包含可用于生产的凭据。
- 文件上传校验真实内容、大小、格式及存储位置，不信任客户端 MIME，遵守[存储需求](../requirements/storage.md)。SQL、命令、URL 和模板使用参数化、转义或白名单，不直接拼接不可信输入。
