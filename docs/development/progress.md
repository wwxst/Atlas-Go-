# 后端迁移开发进度

实施顺序见 [Java 到 Go 迁移方案](../migration/java-to-go.md)。真实迁移、数据完整性、全部适用 CI 和最终独立审查通过后，阶段 B 才进入「待验收」；「待验收」不等于已合并、已发布或已接管目标环境。

| 编号 | 任务及依赖 | 状态 | 变更边界及独立验收 |
| --- | --- | --- | --- |
| A-01 | 核对工程基础 | 已完成（源码核对） | 只检查，不重建；基线执行结果见下文 |
| B-01 | 移植 Flyway V1–V3 的最终结构（依赖 A-01） | 开发中（待 CI 验证） | `migrations/00001_atlas_initial_schema.sql`；空库初始化，校验约束、触发器、种子及 ID 生成方式，不写入默认管理员密码 |
| B-02 | 已有 V3 库基线接管（依赖 B-01） | 开发中（待 CI 验证） | `scripts/db/adopt-flyway-v3.sh`、`scripts/db/record-flyway-v3-baseline.sql`、`docs/database/flyway-v3-takeover.md`；比较历史和结构，不执行初始 DDL 或改写业务数据 |
| B-03 | 真实集成测试、独立审查和交付（依赖 B-01/B-02） | 开发中（待 CI 验证） | `scripts/db/test-migrations.sh`、`scripts/db/testdata/`、`.github/workflows/go-quality.yml`；在 CI PostgreSQL 17 服务验证空库、已有 V3 样本、失败路径和结构/数据保留 |
| C | 认证与账号（依赖阶段 B 验收并合并） | 待开发 | 暂无 |
| D | 用户管理和系统设置（依赖 C） | 待开发 | 暂无 |
| E | 文件存储（依赖 D） | 待开发 | 暂无 |
| F | 前后端联调与切换（依赖 E） | 待开发 | 暂无 |

## 阶段 B 记录

- 基线：远端 `main` 的 `3d92551`，分支 `feat/phase-b-database-baseline`。旧 Java 参考：`atlas-console` 的 `f7d5947ec387cb17170b9a876d9cb71bd775b468`。逐文件对照确认 V2、V3 等同于仓库历史参考；V1 仅省略旧管理员种子，不改变表结构。
- 测试：静态核对七张表、八个显式索引、七个更新时间触发器、26 条系统配置和四条通知种子；`bash -n`、缺少连接配置时拒绝执行、文档链接及 `git diff --check` 已通过。本机 Redis `PING` 返回 `PONG`，不代表 Go 集成测试通过。
- CI：[PR #2 的正式验证运行](https://github.com/wwxst/Atlas-Go-/actions/runs/48310634752) 对 `58364b9` 全绿。格式、vet、race、Go 构建、Docker 构建、镜像内 Goose 版本、迁移测试、容器就绪及优雅停止、golangci-lint 均成功。
- 真实依赖：[验证任务日志](https://github.com/wwxst/Atlas-Go-/actions/runs/48310634752/job/148326528421) 显示 PostgreSQL 17 和 Redis 服务启动，`TestPostgresConnectionIntegration` 与 `TestRedisConnectionIntegration` 均实际执行并 `PASS`。镜像内 Goose v3.30.2 实际执行空库 `00001`。同一任务在真实 PostgreSQL 17 上通过合成 Flyway V3 样本接管、重复接管、拒绝回退、异常连接/结构/历史拒绝，以及接管前后主键、索引、约束、数据和序列快照相等检查。
- 独立审查：连接串优先级、跨 schema 外键遗漏已修复并独立复核。针对 `58364b9` 的全量只读复审未发现 P0/P1，发现两项有影响的 P2：空库保护遗漏其他 schema 的非 Atlas 表，结构 dump 可能跳过仍影响写入的无效索引。已加强空库检查和在接管事务内校验索引状态，新增两条 PostgreSQL 回归用例。`00001` 尚未合并或发布，只在隔离 CI 临时库执行过；本次只修正前置检查，不修改原 Flyway 或业务结构。
- 合并门禁：项目已授权常规开发与合并，但 [研发流程](ai-assisted-workflow.md#阶段-8ci合并与发布) 要求人工在本 PR 的最终 CI 和审查证据齐备后确认。通过后提交人工审批，不绕过分支保护。
- 未验证：测试使用隔离的合成 V3 数据，不是任何目标环境的脱敏备份；实际切换前仍须按接管手册完成目标备份恢复演练。未操作生产库或启动阶段 C。
- Git 提交及 PR：初始实现 `11e6f74`，验收测试补充 `46e046a`，开发分支 `feat/phase-b-database-baseline`，[PR #2](https://github.com/wwxst/Atlas-Go-/pull/2)。进度文档更新后的最终提交仍须核对 PR 上的 CI 与独立审查。
