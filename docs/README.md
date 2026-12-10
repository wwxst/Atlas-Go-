# 文档索引

## 项目与需求

- [第一阶段需求范围](requirements/v1-scope.md)：第一版必做、简化和暂不做的功能边界。
- [第一阶段产品需求文档](requirements/backend-v1-prd.md)：第一阶段详细功能需求、业务规则和验收标准。
- [存储需求](requirements/storage.md)：本地存储、阿里云 OSS、凭据和文件安全要求。

## 架构与技术决策

- [总体架构](architecture/overview.md)：单体结构、模块职责、依赖方向。
- [Go 技术栈与单体架构决策](adr/0001-go-stack-and-monolith.md)：当前已确定的技术选型及不采用的方案。

## 开发规范

- [Go 开发规范](development/go-standards.md)：命名、分层、错误、并发、GORM、HTTP、安全和测试。
- [AI 辅助研发流程](development/ai-assisted-workflow.md)：需求、设计、任务拆分、测试、编码、独立 Review、CI 和人工审批。
- [质量门禁](development/quality-gates.md)：修改前检查、格式化、静态检查、测试和交付记录。
- [发布与升级流程](development/release.md)：未来接入生产发布时的数据库备份、迁移、部署和失败处理门禁。
- [排障手册](development/troubleshooting.md)：按 request_id、依赖和数据库迁移定位问题。

## API 与安全

- [前端接口兼容基线](api/frontend-compatibility.md)：从现有 Java 后端迁移的 API 契约。
- [未来消息通知接口约定](api/future-message-notifications.md)：只作未来需求参考，不代表第一阶段已实现。
- [认证与会话安全](security/authentication.md)：Token、Redis Session、密码版本、登录保护。

## 数据库与迁移

- [数据库迁移策略](database/migration-strategy.md)：PostgreSQL 17、Goose、schema 兼容和迁移安全。
- [当前数据库结构](database/current-schema.md)：七张业务表和时间语义。
- [Flyway V3 接管运行手册](database/flyway-v3-takeover.md)：从备份演练、结构比对到 Goose 版本登记。
- [历史 Flyway SQL 参考](database/legacy-flyway/)：旧后端 V1–V3 迁移脚本的参考副本，不由 Goose 自动执行。

## 迁移计划

- [Java 到 Go 迁移方案](migration/java-to-go.md)：分阶段迁移、数据保护、前后端联调和切换。
- [阶段 D 实施设计](design/phase-d-management.md)：用户管理与系统设置切片、事务边界和独立验证。
- [开发进度清单](development/progress.md)：阶段任务、交付证据与未完成事项。

## 可复用模板

- [需求模板](templates/requirement-template.md)：需求背景、范围、规则和验收标准。
- [技术设计模板](templates/technical-design-template.md)：模块、数据库、API、权限、测试和发布设计。
- [任务拆分模板](templates/task-breakdown-template.md)：依赖关系、文件边界和独立验收任务。

## 文档维护规则

- 计划中的能力写入需求或方案文档，不写入“当前已实现接口”。
- 已实现行为以 Go 代码、自动化测试和实际运行结果为准。
- API、配置、数据库或部署行为改变时，更新唯一负责该事实的文档，避免多份文档维护相同细节。
- 旧 Java 文档仅作为迁移来源；与 Go 最终实现不一致时，必须明确记录差异和变更依据。
