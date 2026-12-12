# Atlas Go 后端开发入口

本仓库维护 Atlas Go 后端。[atlas-console](https://github.com/wwxst/atlas-console) 是 React 管理端；其中 `backend/` 的 Java 服务仅作迁移和现有行为参考。

## 研发方法

Pstack 是本项目唯一的通用软件研发方法论。使用原版技能包，按任务复杂度选择相关技能与 Playbook；不机械加载全部技能，不叠加 Atlas 自有流程、拆分规则、评审或 PR 流程，不为形式创建文档。以下文档只定义 Atlas 的业务、技术和交付边界。

## 按改动范围查阅

| 改动 | 项目依据 |
| --- | --- |
| 功能、产品规则与验收 | [第一阶段范围](docs/requirements/v1-scope.md)、[PRD](docs/requirements/backend-v1-prd.md)、[存储需求](docs/requirements/storage.md) |
| 架构、实现与运行配置 | [README](README.md)、[总体架构](docs/architecture/overview.md)、[Go 开发规范](docs/development/go-standards.md) |
| API、认证与权限 | [前端兼容契约](docs/api/frontend-compatibility.md)、[认证与会话安全](docs/security/authentication.md) |
| 数据库、迁移与切换 | [数据库迁移策略](docs/database/migration-strategy.md)、[Java 到 Go 迁移方案](docs/migration/java-to-go.md) |
| 测试与发布 | [测试与验收](docs/development/quality-gates.md)、[生产发布边界](docs/development/release.md) |

其他资料见[文档索引](docs/README.md)。

## Atlas 约束

- 第一阶段采用 Go + Gin + GORM 的模块化单体，PostgreSQL 17 是唯一主数据库，Goose 管理 SQL 迁移，Redis 存放会话、验证码和限流等短期状态。技术栈或重大架构变化须经人工确认并记录 ADR；未确认的业务规则不自行补全。
- 已确认的产品规则、对外契约和数据库约束优先于通用偏好。文档、现有行为和前端调用不一致时，先查明事实与影响；不擅自改动 API 或把计划功能写成已支持。行为变更时更新对应事实文档。
- 不提交或记录凭据及敏感数据，不用生产或共享数据跑测试。遵守仓库合并保护；代码合并不等于批准生产发布。生产部署、数据写入或修复、权限变更必须单独获得人工批准。
