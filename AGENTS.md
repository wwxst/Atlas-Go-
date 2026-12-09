# Atlas Go 后端开发规则

本文件是本仓库的开发入口。开发者和 AI Agent 在修改代码、配置、数据库或文档前，必须先阅读本文件及对应专题文档。

## 1. 必读文档

- [README.md](README.md)：项目定位、技术栈和当前状态。
- [文档索引](docs/README.md)：全部规范、需求和设计文档入口。
- [第一阶段需求范围](docs/requirements/v1-scope.md)：决定当前做什么、不做什么。
- [第一阶段产品需求文档](docs/requirements/backend-v1-prd.md)：第一阶段功能、业务规则和验收标准。
- [Go 开发规范](docs/development/go-standards.md)：代码组织、错误处理、并发、数据库和安全要求。
- [质量门禁](docs/development/quality-gates.md)：修改后的检查、测试和交付标准。
- [AI 辅助研发流程](docs/development/ai-assisted-workflow.md)：需求、设计、任务拆分、测试、编码、独立 Review、CI 和人工发布审批。
- [架构说明](docs/architecture/overview.md)：模块边界和依赖方向。
- [前端接口兼容基线](docs/api/frontend-compatibility.md)：现有前端依赖的 API 契约。
- [数据库迁移策略](docs/database/migration-strategy.md)：PostgreSQL、Goose 和历史 schema 迁移要求。
- [Java 到 Go 迁移方案](docs/migration/java-to-go.md)：迁移顺序、数据保护和切换约束。

## 2. 规则优先级

发生冲突时按以下顺序处理：

1. 用户在当前任务中的明确要求。
2. 当前已确认的业务需求、API 契约和数据库结构。
3. 已存在且仍被调用的代码行为及自动化测试。
4. 本仓库 Go 开发规范。
5. 通用技术偏好。

文档、代码、前端调用和数据库定义不一致时，先查明真实行为和影响范围，再提出修正；不能为了实现方便自行改变对外契约。

## 3. 项目边界

- 本仓库是 Atlas Go 后端的唯一主仓库。
- 管理端前端位于 https://github.com/wwxst/atlas-console。
- 现有 Java 后端位于 atlas-console/backend/，是迁移参考和当前接口行为来源，不是 Go 代码的存放位置。
- 第一阶段采用单体应用和模块化分层，不拆微服务。
- 不擅自引入多租户、动态 RBAC、组织架构、审批流、复杂消息队列或社交媒体业务。
- Go 服务尚未实现的能力必须标记为计划或待实现，不能写成已支持。

## 4. AI 辅助研发流程

- 非简单任务必须先阅读 [AI 辅助研发流程](docs/development/ai-assisted-workflow.md)，按风险决定是否需要独立需求、设计和任务文档。
- 默认采用一个主开发 Agent 加一个独立只读审查会话；只有任务边界和文件所有权明确时才并行多个开发 Agent。
- 需求、架构、数据库、安全、权限、合并和生产发布等重大决策由人确认；AI 不得根据聊天上下文猜测未确认的业务规则。
- 测试、Lint、构建和 CI 结果必须来自实际执行；模型自我判断不能作为通过证据。
- 本流程约束 AI 参与研发的方式，不代表运行时必须引入 LangGraph 或多 Agent 框架。

## 5. 修改原则

- 先阅读目标代码、直接调用方、接口契约、数据结构、配置和相关测试。
- 实现满足当前需求的最小正确方案，不为假想需求添加框架、抽象、兼容层、缓存、锁或重试。
- 保持修改范围集中，不顺手重构无关模块。
- 保留用户已有修改，不通过 reset、覆盖或批量格式化清除无关工作。
- 外部输入在 HTTP、配置、文件等可信边界校验；内部代码依赖已建立的契约，不逐层重复同一校验。
- 账号状态、资源归属、权限、唯一性和事务约束各司其职，不能当成重复校验删除。
- 失败必须真实反映为错误，不能吞错或返回伪成功。
- 接口、配置、数据库或运行方式变化时，同步更新对应事实文档和测试。

## 6. Go 与数据库硬性约束

- Go 代码必须通过 gofmt。
- HTTP Handler 不直接操作数据库，不承载完整业务流程。
- Service 承担业务规则和事务边界；Repository 负责持久化。
- context.Context 必须沿请求和 I/O 调用链传递。
- 错误使用 errors.Is / errors.As 判断，跨层包装使用 %w 保留原因。
- PostgreSQL 17 是唯一主数据库。
- 数据库结构只通过 Goose 版本迁移管理。
- 禁止在生产启动流程中使用 GORM AutoMigrate。
- 已发布迁移不可修改，后续只新增迁移。
- Redis 会话校验失败或 Redis 不可用时，不得绕过认证放行请求。
- 密码使用 bcrypt；密码、Token、验证码、密钥和完整敏感联系方式不得写入日志。

## 7. 前后端兼容

除非用户明确批准接口变更：

- 保持现有 API 路径、HTTP 方法、请求字段、响应字段、响应包装和错误码。
- 保持 JSON 字段使用 camelCase。
- 保持普通用户 ID 以十进制字符串返回；系统用户和存储 ID 沿用现有数字契约。
- 保持 Access Token、Refresh Token、Redis Session 和密码版本语义。
- 前端 API 兼容文档是迁移目标，不是 Go 已实现状态。

## 8. 完成任务前

按 [质量门禁](docs/development/quality-gates.md)执行适用检查。交付时准确区分通过、失败、跳过、未执行和不适用；没有实际运行的命令不能声称通过。检查最终 diff，不提交凭据、环境文件、构建产物或临时测试数据。
