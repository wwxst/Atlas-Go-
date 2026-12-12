# Atlas Go Backend

Atlas 系统中台的 Go 后端主仓库。该项目用于逐步替换现有 Java 后端，继续为 Atlas Console 提供账号认证、用户管理、系统配置和文件存储等通用后台能力。

## 关联仓库

- 管理端前端及现有 Java 后端：<https://github.com/wwxst/atlas-console>
- Go 后端（本仓库）：<https://github.com/wwxst/Atlas-Go->

现有 Java 后端位于 `atlas-console/backend/`。Go 版本独立维护在本仓库；前端不因后端语言切换而重写。

## 当前状态

已建立 Go 服务、健康检查以及 PostgreSQL/Redis 连接，已合并数据库接管和阶段 C 两类账号认证。阶段 D 用户管理、系统设置与阶段 E 本地/阿里云 OSS 文件存储已在 `feat/phase-e-storage` 完成真实依赖测试、干净克隆全量 Race 和前端联调，集中在 [PR #10](https://github.com/wwxst/Atlas-Go-/pull/10) 待合并。验收证据及待办见[开发进度](docs/development/progress.md)；代码合并不代表已发布或完成目标外部 OSS、短信、邮箱和浏览器生产联调。

开始写业务代码前，先阅读根目录 [AGENTS.md](AGENTS.md) 和 [文档索引](docs/README.md)。

## 已确定的技术方向

| 层次 | 选型 |
| --- | --- |
| 语言 | Go |
| HTTP 框架 | Gin |
| ORM | GORM |
| 主数据库 | PostgreSQL 17 |
| 缓存与会话 | Redis |
| 登录认证 | JWT |
| 密码哈希 | bcrypt |
| 数据库迁移 | Goose |
| 文件存储 | 本地存储、阿里云 OSS |
| 邮件 | SMTP |
| 短信 | 阿里云短信、腾讯云短信 |

采用**单体应用、模块化分层**。第一版不拆微服务，不引入没有实际需求的消息中间件和复杂任务调度框架。Go 版本以 go.mod 为准，当前固定为 Go 1.26.0。

## 第一阶段范围

- 系统管理员登录、退出、Token 刷新和个人信息。
- 系统用户管理。
- 普通用户注册、登录、验证码、密码管理、个人资料和管理端维护。
- 手机号、邮箱登录开关及短信、SMTP 服务商配置。
- 已有前端使用的短信模板登记与管理。
- 本地文件和阿里云 OSS 存储配置、空间管理及头像文件服务。
- 基础工作台、健康检查和必要的登录/操作记录。

动态 RBAC、多租户、组织架构、审批流、消息投递中心、营销系统、AI 能力和社交媒体业务不属于第一阶段。具体边界见 [第一阶段需求范围](docs/requirements/v1-scope.md)。

## 前后端兼容原则

Go 后端以现有前端实际调用和旧后端接口文档为迁移基线：

- 保持现有 API 路径、JSON 字段、响应包装和错误码，除非用户明确批准变更。
- 保持普通用户大整数 ID 的字符串 JSON 契约，避免 JavaScript 精度丢失。
- 保持 Access Token、Refresh Token、Redis Session 和密码哈希的既有语义。
- 保留 PostgreSQL 现有业务数据，不通过重建数据库完成语言迁移。
- 接口文档描述的是迁移目标契约，不代表 Go 实现已完成。详见 [前端接口兼容基线](docs/api/frontend-compatibility.md)。

## 数据库原则

- 只支持 PostgreSQL 17。
- Go 版本使用 Goose 管理版本迁移。
- 禁止使用 GORM `AutoMigrate` 作为生产数据库结构管理方式。
- 已发布迁移不可修改，后续结构变化新增迁移文件。
- 迁移前检查目标环境、备份和现有 Flyway 状态；不得直接清空或重建已有数据库。

## 本地开发

需要 Go 1.26 或更新的兼容版本、PostgreSQL 17 和 Redis。启动时要求注入 JWT 密钥并验证依赖连接。

~~~bash
cp configs/config.example.yaml configs/config.yaml
export ATLAS_DATABASE_URL='postgres://atlas:密码@127.0.0.1:5432/atlas?sslmode=disable&options=-c%20TimeZone%3DUTC'
# 仅对确认是空库的本地目标：使用 make tools 安装的 Goose
make migrate-up
export ATLAS_REDIS_ADDR='127.0.0.1:6379'
# 密钥由部署环境注入；仅对本地隔离开发环境可临时生成：
export ATLAS_AUTH_SECRET="$(openssl rand -base64 32)"
# 头像等本地文件目录；也可在 configs/config.yaml 的 storage.upload_dir 设置。
export ATLAS_STORAGE_UPLOAD_DIR='./uploads'
make run
~~~

应用启动不跑迁移。新库初始化及测试见 [迁移说明](migrations/README.md)；已有 Flyway 库须按 [接管运行手册](docs/database/flyway-v3-takeover.md) 操作，不直接跑初始化。

健康检查：GET /health/live 检查进程存活；GET /health/ready 检查 PostgreSQL 和 Redis。受控初始化新库管理员和认证测试见 [认证模块](internal/auth/README.md)。

常用验证：make verify。需要真实 PostgreSQL/Redis 的集成测试时，设置 ATLAS_TEST_DATABASE_URL 和 ATLAS_TEST_REDIS_ADDR。

## 开发入口

- [AGENTS.md](AGENTS.md)：项目约束、专题文档与 Pstack 研发方法入口。
- [Go 开发规范](docs/development/go-standards.md)：Go 代码组织、错误处理、并发、数据库和安全要求。
- [测试与验收](docs/development/quality-gates.md)：实际检查命令、真实依赖和验收标准。
- [架构说明](docs/architecture/overview.md)：模块边界和依赖方向。
- [Java 到 Go 迁移方案](docs/migration/java-to-go.md)：迁移步骤、数据保护和切换要求。

