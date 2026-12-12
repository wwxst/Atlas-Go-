# Atlas Go 测试与验收

本页只定义 Atlas 的验证命令、隔离要求和通过标准。通用研发方法见 [AGENTS.md](../../AGENTS.md)。

## 本地与 CI 命令

- 开发时按改动范围运行针对性测试，例如 `go test -count=1 -v ./internal/auth ./internal/settings`；格式化只改动本次 Go 文件：`gofmt -w <Go 文件>`。
- 模块交付时运行 `make verify`，覆盖格式检查、`go vet ./...`、`go test -race -count=1 ./...`、应用构建和 `golangci-lint run`。工具版本由 `go.mod` 与 [Makefile](../../Makefile) 固定。
- [GitHub Actions](../../.github/workflows/go-quality.yml) 另验证镜像构建、运行镜像中的 Goose、`bash scripts/db/test-migrations.sh`（空库与 Flyway V3 接管）、真实依赖下的 `go test -race -count=1 -v ./...`、容器就绪检查及 SIGTERM 退出。
- 纯文档修改核对事实、相对链接和 Markdown，执行 `git diff --check`；不要求运行应用测试。

## 真实依赖测试

使用可丢弃、独占的 PostgreSQL 17 数据库及 Redis 7 实例、合成凭据与数据，不指向共享或生产服务。数据库测试使用 `ATLAS_TEST_DATABASE_URL`；认证包使用 `ATLAS_TEST_AUTH_DATABASE_URL`；设置包使用 `ATLAS_TEST_SETTINGS_DATABASE_URL`；存储包使用 `ATLAS_TEST_STORAGE_DATABASE_URL`，防止并行修改同一份账号、配置和文件记录。各库先执行 Goose 迁移；Redis 地址通过 `ATLAS_TEST_REDIS_ADDR` 传入。存储集成测试不访问真实 OSS，使用进程内受控替身验证业务规则；真实云端验收需另行提供最小权限测试凭据。具体初始化命令以 CI 和[迁移说明](../../migrations/README.md)为准。

| 改动 | Atlas 验收重点 |
| --- | --- |
| Handler、路由、响应或错误码 | 实际 HTTP 状态、响应包装、字段与业务码符合[前端契约](../api/frontend-compatibility.md)。涉及前端操作时，区分 API 测试和真实客户端联调。 |
| PostgreSQL、GORM、事务或迁移 | 实测事务、唯一约束与并发；迁移验证空库及上一受支持版本升级，接管时核对 Flyway 历史与实际 schema。遵守[迁移策略](../database/migration-strategy.md)，不修改已发布迁移。 |
| Redis Session、验证码、限流 | 实测 TTL、并发与消费行为；Redis 故障不得放行受保护请求。 |
| JWT、密码或权限 | 两类 Token 用途、签名、issuer、过期、账号类型、状态、版本及资源权限按[认证契约](../security/authentication.md)校验。 |
| 并发或共享状态 | 夹具实际制造重叠操作，并检查事务或同步约束保护的结果；Race 不替代业务并发验证。 |
| 文件或 OSS | 真实字节读回、路径与权限边界及失败清理；云端实测与本地验证分别记录。 |
| 配置或依赖 | 验证启动、缺失或非法配置以及运行时行为。 |

通过标准以 [PRD 验收表](../requirements/backend-v1-prd.md)和上述适用检查为准。CI 证据必须来自待合并版本；真实依赖用例要确认实际运行，跳过、失败和未执行不能计为通过。没有必要环境时，明确记录仍未验证的项目。提交物不得包含凭据、环境文件、数据库备份、临时测试数据或构建产物。
