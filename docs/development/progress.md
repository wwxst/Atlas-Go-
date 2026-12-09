# 后端迁移开发进度

实施顺序见 [Java 到 Go 迁移方案](../migration/java-to-go.md)。真实迁移、数据完整性、全部适用 CI 和最终独立审查通过后，阶段 B 才进入「待验收」；「待验收」不等于已合并、已发布或已接管目标环境。

| 编号 | 任务及依赖 | 状态 | 变更边界及独立验收 |
| --- | --- | --- | --- |
| A-01 | 核对工程基础 | 已完成（源码核对） | 只检查，不重建；基线执行结果见下文 |
| B-01 | 移植 Flyway V1–V3 的最终结构（依赖 A-01） | 待验收 | `migrations/00001_atlas_initial_schema.sql`；PostgreSQL 17 空库初始化与约束、触发器、种子及主键语义验证通过 |
| B-02 | 已有 V3 库基线接管（依赖 B-01） | 待验收 | `scripts/db/adopt-flyway-v3.sh`、`scripts/db/record-flyway-v3-baseline.sql`、`docs/database/flyway-v3-takeover.md`；合成 V3 接管、异常拒绝、结构和数据保留验证通过 |
| B-03 | 真实集成测试、独立审查和交付（依赖 B-01/B-02） | 待验收 | `scripts/db/test-migrations.sh`、`scripts/db/testdata/`、`.github/workflows/go-quality.yml`；真实数据库用例和代码门禁通过，独立复审没有阻断问题 |
| C-01 | 系统用户与公共认证（依赖阶段 B 合并） | 已实现，待 CI | `internal/auth`、启动配置、受控管理员初始化；待真实 PostgreSQL/Redis 验证 |
| C-02 | 普通用户与验证码（依赖 C-01） | 开发中 | 注册、登录、找回密码、验证码与发送 |
| C-03 | 阶段 C 验收（依赖 C-01/C-02） | 待验证 | 旧前端、哈希、Token、Session、权限和 CI |
| D | 用户管理和系统设置（依赖 C） | 待开发 | 暂无 |
| E | 文件存储（依赖 D） | 待开发 | 暂无 |
| F | 前后端联调与切换（依赖 E） | 待开发 | 暂无 |

## 阶段 B 记录

- 基线：远端 `main` 的 `3d92551`，分支 `feat/phase-b-database-baseline`。旧 Java 参考：`atlas-console` 的 `f7d5947ec387cb17170b9a876d9cb71bd775b468`。逐文件对照确认 V2、V3 等同于仓库历史参考；V1 仅省略旧管理员种子，不改变表结构。
- 测试：静态核对七张表、八个显式索引、七个更新时间触发器、26 条系统配置和四条通知种子；`bash -n`、缺少连接配置时拒绝执行、文档链接及 `git diff --check` 已通过。本机 Redis `PING` 返回 `PONG`，不代表 Go 集成测试通过。
- 代码验收：[PR #2 的验收运行](https://github.com/wwxst/Atlas-Go-/actions/runs/48312648863) 对代码提交 `44574ea` 全绿。格式、vet、race、Go 构建、Docker 构建、镜像内 Goose 版本、迁移测试、容器就绪及优雅停止、golangci-lint 均成功。
- 真实依赖：[验证任务日志](https://github.com/wwxst/Atlas-Go-/actions/runs/48312648863/job/148333611534) 中，真实 PostgreSQL 17 和 Redis 的 `TestPostgresConnectionIntegration` 与 `TestRedisConnectionIntegration` 都实际执行并 `PASS`。镜像内 Goose v3.30.2 执行空库 `00001`；同一 PostgreSQL 17 测试通过合成 Flyway V3 样本接管、重复接管、接管前后主键/索引/约束/数据/序列快照一致、拒绝回退/非空初始化及异常连接/结构/历史/无效索引拒绝。
- 独立审查：连接串优先级、跨 schema 外键遗漏已修复并独立复核。对 `58364b9` 的全量审查没有 P0/P1；两项 P2（其他 schema 非空、`pg_dump` 省略无效索引）在 `44574ea` 修复，独立复审无阻断项，相应 PostgreSQL 回归通过。`00001` 尚未合并或发布，只在隔离 CI 临时库执行过；修正仅加强前置检查，不改历史 Flyway 或业务结构。
- 合并门禁：项目已授权常规开发与合并，但 [研发流程](ai-assisted-workflow.md#阶段-8ci合并与发布) 要求人工在本 PR 的最终 CI 和审查证据齐备后确认。通过后提交人工审批，不绕过分支保护。
- 未验证：测试使用隔离的合成 V3 数据，不是任何目标环境的脱敏备份；实际切换前仍须按接管手册完成目标备份恢复演练。未操作生产库或启动阶段 C。
- Git 提交及 PR：初始实现 `11e6f74`，验收测试补充 `46e046a`，审查修复 `44574ea`，开发分支 `feat/phase-b-database-baseline`。以 [PR #2 的最新提交和检查](https://github.com/wwxst/Atlas-Go-/pull/2/checks) 为合并证据；确认进度文档更新后的 PR 头提交也通过完整 CI 和文档复审，随后提交人工审批。
## 阶段 C 记录

- 阶段 B 经人工批准后以 `d28858c` 合并，最终 [CI](https://github.com/wwxst/Atlas-Go-/actions/runs/48313924168) 及独立审查通过。未接管真实目标环境。
- 合并门禁更新见 [PR #3](https://github.com/wwxst/Atlas-Go-/pull/3)。`771c1e0` 的独立审查无阻断，[完整 CI](https://github.com/wwxst/Atlas-Go-/actions/runs/48347975646) 通过，真实连接测试实际运行。合并调用被工具审批门禁拒绝，未重试或绕过。
- 分支 `feat/phase-c-auth` 从已合并的 `d28858c` 切出。任务和验证矩阵见 [阶段 C 设计](../design/phase-c-auth.md)。本机 Go 依赖缓存不全且官方代理超时，依赖测试在 CI 验证。阶段 C 未验收，不启动 D。
