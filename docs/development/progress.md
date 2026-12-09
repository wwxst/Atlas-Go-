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
- 未通过/未执行：默认 Go 代理下载 Go 1.26.0 及项目依赖超时；本机 Go 1.27.1 的 `go test -race` 因无 CGO 编译器失败；`make verify` 因缺 `make` 未运行。没有可用 PostgreSQL 17、Goose 或 Docker，真实迁移测试、镜像验证和 GitHub Actions 尚未执行。
- 独立审查：报告 1 项高优先级（`DATABASE_URL` 可能覆盖应用连接串）、1 项中优先级（仅导出 `public` 会漏掉跨 schema 外键）。已将 `ATLAS_DATABASE_URL` 作为首选，并改为比较全库结构，增加连接串优先级和跨 schema 回归测试。修复后独立只读复核确认两项均解决；真实运行待验证。
- 未解决：尚未获得目标环境脱敏备份，不能声称完成实际已有库的接管验收；阶段 C 未启动。
- 收尾改动：`go test -race -count=1 -v ./...` 记录 PostgreSQL 和 Redis 测试的 `PASS`/`SKIP`；新增参考库不可用拒绝用例，并比较接管前后含结构、主键、索引、约束、数据和序列的快照。上述场景尚未在真实数据库执行。
- Git 提交及 PR：初始实现 `11e6f74`，验收测试补充 `46e046a`（独立只读复核无阻断发现），开发分支 `feat/phase-b-database-baseline`。Draft PR 尚未创建；官方 `gh` 发行件下载因连接重置和超时未完成，未执行校验失败的文件。最新提交的 Actions 与最终审查证据待登记。
