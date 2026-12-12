# 后端迁移开发进度

实施顺序见 [Java 到 Go 迁移方案](../migration/java-to-go.md)。合并代码不等于已发布或已接管目标环境。

| 编号 | 任务及依赖 | 状态 | 变更边界及独立验收 |
| --- | --- | --- | --- |
| A-01 | 核对工程基础 | 已完成（源码核对） | 只检查，不重建；基线执行结果见下文 |
| B-01 | 移植 Flyway V1–V3 的最终结构（依赖 A-01） | 已合并 | `migrations/00001_atlas_initial_schema.sql`；PostgreSQL 17 空库初始化与约束、触发器、种子及主键语义验证通过 |
| B-02 | 已有 V3 库基线接管（依赖 B-01） | 已合并 | `scripts/db/adopt-flyway-v3.sh`、`scripts/db/record-flyway-v3-baseline.sql`、`docs/database/flyway-v3-takeover.md`；合成 V3 接管、异常拒绝、结构和数据保留验证通过 |
| B-03 | 真实集成测试、独立审查和交付（依赖 B-01/B-02） | 已合并 | `scripts/db/test-migrations.sh`、`scripts/db/testdata/`、`.github/workflows/go-quality.yml`；真实数据库用例和代码门禁通过，独立复审没有阻断问题 |
| C-01 | 系统用户与公共认证（依赖阶段 B 合并） | 已合并 | JWT/Session、权限和真实 PostgreSQL/Redis 测试通过 |
| C-02 | 普通用户与验证码（依赖 C-01） | 已合并 | 账号、验证码与隔离 TLS SMTP 测试通过；目标外部服务切换验收待办保留 |
| C-03 | 阶段 C 代码验收（依赖 C-01/C-02） | 已合并 | 最终提交 CI 和独立审查通过；目标环境及浏览器联调留待切换验收 |
| D | 用户管理和系统设置（依赖 C） | 待合并（PR #10） | 登录渠道、服务商配置、模板管理、普通用户列表/编辑/启停、系统用户增删改查与密码重置；真实 PostgreSQL/Redis 用例与干净克隆全量 Race 通过 |
| E | 文件存储（依赖 D） | 待合并（PR #10） | 本地与阿里云 OSS 头像、公开文件访问、空间与凭据管理；真实云端 OSS 验收待最小权限测试凭据 |
| F | 前后端联调与切换（依赖 E） | 联调完成，待合并（PR #10） | 本地真实 UI 联调与备份恢复演练通过；生产切换演练、真实 OSS/SMTP/短信联调仍需单独授权 |

## 阶段 B 记录

- 基线：远端 `main` 的 `3d92551`，分支 `feat/phase-b-database-baseline`。旧 Java 参考：`atlas-console` 的 `f7d5947ec387cb17170b9a876d9cb71bd775b468`。逐文件对照确认 V2、V3 等同于仓库历史参考；V1 仅省略旧管理员种子，不改变表结构。
- 测试：静态核对七张表、八个显式索引、七个更新时间触发器、26 条系统配置和四条通知种子；`bash -n`、缺少连接配置时拒绝执行、文档链接及 `git diff --check` 已通过。本机 Redis `PING` 返回 `PONG`，不代表 Go 集成测试通过。
- 代码验收：[PR #2 的验收运行](https://github.com/wwxst/Atlas-Go-/actions/runs/48312648863) 对代码提交 `44574ea` 全绿。格式、vet、race、Go 构建、Docker 构建、镜像内 Goose 版本、迁移测试、容器就绪及优雅停止、golangci-lint 均成功。
- 真实依赖：[验证任务日志](https://github.com/wwxst/Atlas-Go-/actions/runs/48312648863/job/148333611534) 中，真实 PostgreSQL 17 和 Redis 的 `TestPostgresConnectionIntegration` 与 `TestRedisConnectionIntegration` 都实际执行并 `PASS`。镜像内 Goose v3.30.2 执行空库 `00001`；同一 PostgreSQL 17 测试通过合成 Flyway V3 样本接管、重复接管、接管前后主键/索引/约束/数据/序列快照一致、拒绝回退/非空初始化及异常连接/结构/历史/无效索引拒绝。
- 独立审查：连接串优先级、跨 schema 外键遗漏已修复并独立复核。对 `58364b9` 的全量审查没有 P0/P1；两项 P2（其他 schema 非空、`pg_dump` 省略无效索引）在 `44574ea` 修复，独立复审无阻断项，相应 PostgreSQL 回归通过。修正发生在 `00001` 合并前，未改历史 Flyway 或业务结构。
- 未验证：测试使用隔离的合成 V3 数据，不是任何目标环境的脱敏备份；实际切换前仍须按接管手册完成目标备份恢复演练。未操作生产库。
- [PR #2](https://github.com/wwxst/Atlas-Go-/pull/2) 的最终提交 `ff1ab36` 已通过 [完整 CI](https://github.com/wwxst/Atlas-Go-/actions/runs/48313924168) 和独立复审，经人工批准后以 `d28858c` 合并并验证远端 `main`。

## 阶段 C 记录

- 合并门禁更新见 [PR #3](https://github.com/wwxst/Atlas-Go-/pull/3)。`771c1e0` 的独立审查无阻断，[完整 CI](https://github.com/wwxst/Atlas-Go-/actions/runs/48347975646) 通过，真实连接测试实际运行。合并调用被工具审批门禁拒绝，未重试或绕过。
- 分支 `feat/phase-c-auth` 从已合并的 `d28858c` 切出，见[草稿 PR #4](https://github.com/wwxst/Atlas-Go-/pull/4)和[阶段 C 设计](../design/phase-c-auth.md)。阶段 C 未验收，不启动 D。
- 初次 [CI](https://github.com/wwxst/Atlas-Go-/actions/runs/48352037244) 构建和迁移通过，认证测试发现成功响应误用了错误结构（`msg:""` 而非 `null`）；已修正，有数据和无数据响应的 `httptest` 回归通过，待 CI 复测。
- 初期 Go 依赖下载因 IPv6 超时失败；使用官方代理的 IPv4 下载后，按原 `go.sum` 校验补齐依赖。发现并修复一个未使用导入。最新 Go 代码的 `go test -count=1 -v ./...`、`go vet ./...` 和 `go build ./...` 均返回成功：Java JWT/bcrypt 样本、SSL/STARTTLS 隔离 SMTP、AES-256-GCM 向量，以及真实 Redis 8.10.1 的连接和验证码集成实际通过；两类账号的 PostgreSQL/Redis 联合测试与 PostgreSQL 连接测试因缺独占库跳过，Windows 本机无 CGO 编译器，未运行 `-race`。
- 独立预审发现账号归属、UTC 注册时间、SMTP 7 位正文兼容和换绑错误优先级问题，已修复并补回归。账号绑定和 SMTP 回归已在本地实际运行；UTC 和换绑回归尚待 PostgreSQL/Redis 联合测试。预审不是对最终提交的独立复审。
- 已在仓库外的临时目录准备 PostgreSQL 17.12，主要可执行文件的 EnterpriseDB Authenticode 签名有效；未启动数据库。工具拦截下载后执行官方 Goose v3.30.2 的命令，未运行迁移或联合测试。
- 原 Auto mode 提交阻塞已解除。[PR #4](https://github.com/wwxst/Atlas-Go-/pull/4) 的 `15eb51b` 在 [CI 48451911193](https://github.com/wwxst/Atlas-Go-/actions/runs/48451911193) 实际通过 PostgreSQL 17/Goose 迁移和接管、`-race`、真实 PostgreSQL 和 Redis 联合测试（系统用户、普通用户和验证码）、构建和容器冒烟；`golangci-lint` 的 4 项诊断使整次 CI 失败，不能作为合并证据。
- 对 `15eb51b` 的独立审查发现旧 Base64 密钥填充、Redis 非幂等命令自动重试、认证请求体读取期限和旧 SMTP `NONE` 兼容问题。已修复前三项和 4 项 lint 诊断；新增回归和真实 Redis、本地全量非 race 测试、vet、构建通过，改动需在新提交重新跑 CI 和独立复审。已静态核对管理端登录、刷新、`/me` 和退出；真实外部短信/SMTP、浏览器联调未验收。
- `a1549b8` 的[完整 CI](https://github.com/wwxst/Atlas-Go-/actions/runs/48453225941) 全部通过；[日志](https://github.com/wwxst/Atlas-Go-/actions/runs/48453225941/job/148834456921) 确认两类账号、验证码及 PostgreSQL/Redis 集成用例实际执行。独立复审关闭 Base64、Redis 重试及请求体期限三项问题，无新代码缺陷；当时的 SMTP 决策现已正式确认。
- 2026-12-10 正式确认 Go 仅支持 `SSL`/`STARTTLS`、禁止 `NONE`；已同步 PRD、API 契约和切换清单。目标 TLS 中继真实邮件投递与旧 `NONE` 配置迁移保留为正式切换验收条件，不阻塞代码合并或后续研发。补充配置拒绝及 STARTTLS 未声明/升级失败时禁止明文认证和投递的环回测试，新提交仍须通过 CI 和独立审查。本次跟进在 Go 1.26.12 下独立运行 SMTP 源文件及测试：SSL/STARTTLS 正常投递、证书拒绝、NONE 配置拒绝、STARTTLS 扩展缺失/升级失败的实际环回测试连续五次通过；针对性 vet 与差异检查通过，完整依赖集成由 CI 验证。

## 阶段 C 合并及阶段 D 启动

- [PR #4](https://github.com/wwxst/Atlas-Go-/pull/4) 最终头提交 `3559c6d` 的[完整 CI](https://github.com/wwxst/Atlas-Go-/actions/runs/48459931250) 全绿，日志确认新增 SMTP、两类账号及 PostgreSQL/Redis 集成实际 PASS；race、迁移、构建、冒烟及 lint 全部通过。最终文档/测试增量独立审查无阻断问题，结合此前 `a1549b8` 的独立复审关闭代码问题。
- 工具允许后已转 Ready 并 squash 合并为 `fcecb5d8562fa9afc08c04e5c3bf10989bb6431b`；远端 main 核验一致，本地 main 快进且文件树与已验收 `3559c6d` 完全一致。合并后 [main CI](https://github.com/wwxst/Atlas-Go-/actions/runs/48461572570) 已实际核验为 completed/success。不操作生产。
- 阶段 D 分支 `feat/phase-d-management` 从该 main 切出。已核对旧 Java 的 AuthChannel Controller/Service/DTO/测试与已确认契约，实现 D-01 登录渠道 GET/PUT、固定行锁事务及配置缺失回滚，挂载系统用户鉴权；服务商配置、账号管理和模板管理尚待后续切片。
- 新增独占 settings 数据库及真实集成测试，避免与 auth 并发污染。当前本机全量非 race test/vet/build 通过，缺 PostgreSQL/Redis 环境而跳过集成，不代表集成通过；后续提交需 CI 与独立审查。
- 正式切换待办继续保留：目标 SMTP TLS 中继真实投递、旧 NONE 迁移、云短信、浏览器联调及数据库备份恢复演练。均不得冒充已经完成；SMTP 目标验证不阻塞后续研发。

## 阶段 D 切片验收与后续开发

- D-01 最终提交 `0681a1bb124bc5fdba348958c7a2eb699a151a95` 的[完整 CI](https://github.com/wwxst/Atlas-Go-/actions/runs/48462547216) 已核验全部成功。[日志](https://github.com/wwxst/Atlas-Go-/actions/runs/48462547216/job/148866276766) 中 `TestChannelsIntegration`、系统/普通用户、验证码和 PostgreSQL/Redis 连接用例均实际 PASS，无集成 SKIP；race、迁移/接管、构建、冒烟及 lint 成功。独立只读审查精确覆盖全部 12 文件，无阻断项；并发压力回归不作为确定性锁重叠证明。
- [PR #5](https://github.com/wwxst/Atlas-Go-/pull/5) 合并命令被工具审批拒绝，整个复合命令未执行；后续仅更新描述/转 Ready 的命令也被外部写入审批拒绝，未执行。PR 仍为 Draft、未合并，main 仍为阶段 C 的 `fcecb5d`；不绕过权限或伪称已更新 GitHub。已确认的第一阶段常规门禁合并授权不等于工具审批已放行。
- `feat/phase-d-provider-settings` 从 D-01 的 `0681a1b` 切出，保留 D-01 最终提交不变，继续独立 D-04 切片。已核对旧 Java 服务商 Controller/Service/DTO/VO 与前端调用，实现登录方式/短信服务商选择、阿里云/腾讯云/SMTP 配置 GET/PUT；显式多行事务、密钥加密/留空保留、不回传、SMTP TLS-only。未修改历史迁移，未访问外部消息提供商。
- 新增表单边界单元测试和接入 settings 独占生命周期的真实集成场景（含故障触发器回滚、跨入口锁等待观测）。本机全量非 race test、vet/build 及文档链接检查通过；本机缺 PostgreSQL/Redis，集成实际 SKIP，race/lint/Docker 未执行。D-01 的旧 CI 不能作为本次 D-04 证据。
- D-04 `da0de0f1950d7c64699d182949b2b34071038684` 的独立只读审查覆盖全部 11 个文件及必要依赖，无确认发现或阻断项。用户继续后新分支已正常推送并创建[草稿 PR #6](https://github.com/wwxst/Atlas-Go-/pull/6)；因 D-01 尚未合并，PR 相对 main 同时包含 D-01 与 D-04，不替代或绕过 PR #5 的审批。
- D-04 首轮 [CI 48468854842](https://github.com/wwxst/Atlas-Go-/actions/runs/48468854842) 整体失败：[日志](https://github.com/wwxst/Atlas-Go-/actions/runs/48468854842/job/148887674561) 确认两类账号、验证码、连接及包含新服务商场景的 `TestChannelsIntegration` 实际 PASS，无集成 SKIP；race、迁移/接管、Go/Docker 构建和容器冒烟成功。最终 lint 报 1 项无效赋值及 2 项德摩根化简，不能合并。已移除无用循环标记并作等价布尔改写，本机全量非 race test/vet/build 和差异检查通过。
- D-04 最终 `e766d4b622bd1c7109afd72589d58929f44c438a` 的[完整 CI 48484511337](https://github.com/wwxst/Atlas-Go-/actions/runs/48484511337) 全部成功；[日志](https://github.com/wwxst/Atlas-Go-/actions/runs/48484511337/job/148939949798) 已核验所有六个 PostgreSQL/Redis 依赖集成实际 PASS，无 SKIP，新增服务商场景随 settings 生命周期执行。增量独立复审确认三文件修改无缺陷或测试语义退化，结合此前完整增量审查无阻断项。PR #6 描述已按最终证据更新且已转 Ready，未合并，也未重试此前被拒绝的 PR #5 合并操作。
- D-05 分支 `feat/phase-d-sms-templates` 从 `e766d4b` 切出；已核对旧 Java 模板 Controller/Service/DTO/VO/SQL 与前端 messages API，完成本地模板分页/登记/完整编辑/删除实现，包含数字 ID、数据库时间、唯一冲突、原子写后重读，不涉及消息通知 API 或云端审核/发送。未修改迁移。
- D-05 最终 `5839cfde5ab80a1379603091da2823e272605e07` 的[完整 CI](https://github.com/wwxst/Atlas-Go-/actions/runs/48486134574) 全部成功；[日志](https://github.com/wwxst/Atlas-Go-/actions/runs/48486134574/job/148945352358) 已核验六个真实 PostgreSQL/Redis 集成实际 PASS，无 SKIP，模板场景随 `TestChannelsIntegration` 执行。独立只读审查精确覆盖 12 个变更文件，无确认发现或阻断项。[PR #7](https://github.com/wwxst/Atlas-Go-/pull/7) 已更新证据并转 Ready，未合并。
- D-03 列表/资料编辑在 `feat/phase-d-user-profiles` 自 `5839cfd` 开发。实现系统用户鉴权、分页筛选和排序、大整数 ID 无损、批量在线查询、事务内替换三个资料字段及唯一冲突映射；没有变更会话校验或历史迁移。新增输入边界和隔离 PostgreSQL/Redis 集成测试。本机 `go test -count=1 -v ./...`、`go vet ./...`、`go build ./...` 通过，六项真实依赖测试明确 SKIP；最终 CI 与独立审查待办。
- D-03 首个提交 `f1a5c36` 已推送到[草稿 PR #8](https://github.com/wwxst/Atlas-Go-/pull/8)。独立审查发现编辑沿用批量在线查询时会把 Redis 键类型错误当作离线，未按旧端回滚。已改为编辑使用单键 GET、仅缺键视为离线；列表保留 MGET。补真实 Redis 类型错误回滚、非空第二页和手机号搜索断言。本机 test/vet/build 与差异检查通过，真实依赖集成仍待修正提交 CI，新增差异需独立复审。
- D-03 最终 `10ca8f59293f8ab64570c99c66318d6e78e17ad1` 的[完整 CI](https://github.com/wwxst/Atlas-Go-/actions/runs/48489705921) 全部成功；[日志](https://github.com/wwxst/Atlas-Go-/actions/runs/48489705921/job/148957301654) 的六项真实 PostgreSQL/Redis 集成全部执行并 PASS，包含资料编辑的 Redis 类型错误回滚。独立复审关闭全部发现。PR #8 已更新最终证据并转 Ready，未合并。
- D-03 启停暂不挂载：已核实旧 Java `updateStatus` 每次写状态都递增密码版本，而已确认 API 基线写明只改状态。旧凭据在重新启用后是否有效取决于此选择，此为早期 PR #8 的状态；现已确认启用不得恢复旧凭据，见[当前设计](../design/phase-d-management.md#d-03-启停与凭据失效)。
- D-02 在 `feat/phase-d-system-accounts` 自 `10ca8f5` 实现系统用户列表、创建、资料编辑、启停和密码重置，保留 ID 1 停用保护、数字 ID、大小写不敏感唯一及状态/密码写入后的 `auth_version` 失效语义。删除、头像上传与真正的文件清理仍待存储实现；不挂空壳路由。不修改迁移或普通用户启停契约。
- D-02 已增加表单边界单元测试及 settings 独占库的集成场景，覆盖真实登录、分页、冲突、Redis 类型错误导致创建/编辑回滚、同状态写入和重置后的 Access/Refresh 拒绝。本机非 race 测试、vet、Go 构建及差异检查通过；未配置独占 PostgreSQL/Redis，六个依赖集成用例本机 SKIP。
- [草稿 PR #9](https://github.com/wwxst/Atlas-Go-/pull/9) 首次提交 `e73a9cf` 的[完整 CI](https://github.com/wwxst/Atlas-Go-/actions/runs/48499214419) 成功；[真实联测日志](https://github.com/wwxst/Atlas-Go-/actions/runs/48499214419/job/148989038136) 确认六个依赖用例全部 PASS、无 SKIP，包含 D-02 场景。独立审查无 P0/P1，提出四项 P2：系统用户名与搜索需按旧端保留非 ASCII 空格、非法 UTF-8 输入不得静默替换、identity 主键碰撞不能报告为用户名重复、需用 PostgreSQL 行锁观测验证并发状态/密码写入。已修正并补回归；等待修正提交的真实 CI 和独立复审。
- `d7ecb3a` 的[完整 CI](https://github.com/wwxst/Atlas-Go-/actions/runs/48500706333) 全绿，[任务日志](https://github.com/wwxst/Atlas-Go-/actions/runs/48500706333/job/148994009074) 确认六项真实依赖用例及并发行锁、主键冲突分类场景实际 PASS。独立复审关闭四项原发现，并指出合法 UTF-8 字节中的未配对代理项转义仍会被标准解码器替换。已补系统用户管理输入校验，保留合法代理项对、字面反斜杠和真实 U+FFFD；单元测试、全量非 race 测试、vet、构建与差异检查通过，新增回归随最终提交重新验收。

## 阶段 D 集成候选 Linux 实测（da34e0c）

- 归档工作区完整保留 `.git` 历史、`da34e0cd` 候选提交及未提交评估产物；候选正好基于 Phase D 顶端 `7807e44`，包含注册提交后建 Session、普通用户启停/凭据版本失效、三个注册故障集成测试和精简后的 Atlas 规范。旧 Phase C 工作副本是主线 squash 前内容，未包含额外有效改动；已单独备份并以带标签 stash 保留。
- 恢复分支 `integration/phase-d-registration` 已推送到远端，服务器从该分支拉取精确 SHA `da34e0cd01c14ba7cb5fe18eaf840f009564370e`，本地与远端一致。
- Linux 测试机 Ubuntu 22.04、Go 1.26.0、gcc 11.4.0、Goose v3.30.2、golangci-lint v2.15.0、PostgreSQL 17.12、Redis 8.12.2。`go mod verify`、gofmt、`go vet ./...`、`go build ./...` 全部实际通过。
- 独占 Goose 迁移库版本 1；`bash scripts/db/test-migrations.sh` 实际通过空库初始化、重复执行、拒绝回退、Flyway V3 接管及结构/数据/序列不变验证。
- 注册五个故障叶子在真实 PostgreSQL/Redis 上全部 PASS：提交失败无账号/Session/在线标记，Redis 拒绝后保留账号且两类登录恢复，成功响应丢失后两类恢复。
- 普通用户启停随 `TestChannelsIntegration` 在独占 settings 库和独立 Redis 实例上 PASS：停用/重复写/启用均推进版本，旧 Access/Refresh 不恢复，新登录与刷新成功。
- 全量 `go test -race -count=1 -v ./...` 在新建独占 auth/settings 数据库和独立 Redis 6380 上实际通过：0 SKIP、0 FAIL；`TestSystemAuthIntegration`、`TestUserAuthIntegration`、`TestChannelsIntegration`、PostgreSQL/Redis 连接用例和响应丢失夹具均实际 PASS。此前一次重跑因复用已污染 Redis DB 导致 settings 失败；改用全新 Redis 实例后通过，代码未改动。
- GitHub Actions 对当前集成分支的 CI 尚未执行；本地 Linux 实测不能替代最终合并门禁。

## 阶段 E 文件存储与头像（feat/phase-e-storage）

- 新增 `internal/storage`：本地与阿里云 OSS 头像存储、公开 `GET/HEAD /files/{id}`、`/api/sys-user/storage` 空间管理、系统用户头像上传和删除联动。本地根目录由 `ATLAS_STORAGE_UPLOAD_DIR`/`storage.upload_dir` 指定，不写入数据库；OSS Secret 复用部署密钥 AES-GCM 加密，查询只返回 `configured`。
- 头像以完整解码确认 JPEG/PNG/WEBP 真实内容，限制 2MB 与 1600 万像素；新文件写入成功后才提交元数据，引用提交成功后才清理旧头像；物理删除失败保留元数据并记录告警。
- 系统用户删除挂载 `DELETE /api/sys-user/sys-users/{id}`，ID 1 拒绝删除；删除提交后清理头像文件。
- 存储集成测试使用独占空库、独立 Redis 实例和进程内 OSS 替身，覆盖本地/OSS 上传、公开读取与重定向、HEAD、替换与删除清理、ACL/地域/凭据校验、默认空间与引用空间删除保护、同步幂等、元数据失败清理。
- Linux 实测（`ab6d486` 的干净 GitHub 克隆，LF 换行）：gofmt 无差异、`go vet ./...`、`go build ./...`、`golangci-lint run`（0 issues）通过；全量 `go test -race -count=1 -v ./...` 在全新独占 auth/settings/storage/base 数据库及全新 Redis 实例上 0 SKIP、0 FAIL（auth 41.6s、settings 44.2s、storage 10.6s 等全部 ok）。`scripts/db/test-migrations.sh` 在同一干净克隆上 EXIT=0，覆盖空库初始化、重复执行、拒绝回退、Flyway V3 接管与结构/数据/序列一致。
- 未做真实阿里云 OSS 云端验收，需要用户提供最小权限测试凭据；本阶段不接触生产 bucket。
- PR 自动审查发现并修正两处：头像元数据写入未与空间删除串行（可能留下悬空 `space_id`），现上传方写入前取 `FOR SHARE`、删除方取 `FOR UPDATE`；凭据校验原先要求所有已绑定空间公共读（同步会绑定私有 Bucket，使凭据更新失败），现拆出只验证访问与地域的 `CheckAccess`，公共读仍适用于默认空间、绑定与设为默认。集成测试用真实 PostgreSQL 持锁会话验证上传确实等待空间行锁，并覆盖同步私有 Bucket 后凭据更新与绑定仍可用。
- 独立审查另发现并修正：`SyncSpaces` 统计引用与更新地域之间缺少锁（与上传并发时可能把旧地域文件指向新地域，现取 `FOR UPDATE` 并在锁内复核地域）；空间分页用 64 位整数解析导致超大页码溢出后回落到第一页（现按 32 位上限解析并拒绝）；`httpx.WriteError` 按原始 `Status` 判断是否回显消息（非法状态码回落 500 时仍会泄露，现按实际状态判断）；公开文件遇到遗留的孤儿 `space_id` 返回 400 而非契约要求的 404（现返回 404）；`uploadAvatar` 事务外读取的旧头像引用被覆盖（现只在锁定事务内声明）。相应补充了同步地域变更、OSS 写入失败无残留、物理删除失败保留元数据、孤儿空间 404、超大页码与非法状态码错误响应的测试。

## 阶段 D/E 合并门禁（PR #10）

- [PR #10](https://github.com/wwxst/Atlas-Go-/pull/10) 汇总阶段 D 全部分支与阶段 E 存储，最终提交 `c728697` 的[完整 CI](https://github.com/wwxst/Atlas-Go-/actions/runs/48925853092) 全部成功：格式、vet、构建、Docker 镜像、镜像内 Goose、空库与 Flyway V3 接管、race 测试、容器冒烟及 golangci-lint 均通过。
- [任务日志](https://github.com/wwxst/Atlas-Go-/actions/runs/48925853092/job/150476030856) 确认 86 个用例实际 PASS、0 SKIP，包含 `TestSystemAuthIntegration`、`TestUserAuthIntegration`（含三个注册故障叶子）、`TestChannelsIntegration`、`TestStorageIntegration`、PostgreSQL/Redis 连接用例；auth 15.5s、settings 16.8s、storage 5.3s。
- 阶段 D 各切片此前已分别在 PR #5–#9 通过完整 CI 与独立审查；本次合并按 PR #10 的最终提交重新验收。
- 修正提交 `d5cce39` 的[完整 CI](https://github.com/wwxst/Atlas-Go-/actions/runs/48928933686) 全部成功；[任务日志](https://github.com/wwxst/Atlas-Go-/actions/runs/48928933686/job/150486143299) 确认 86 个用例 PASS、0 SKIP，`TestStorageIntegration` 6.1s、`TestChannelsIntegration` 23.1s、`TestUserAuthIntegration` 9.3s、`TestSystemAuthIntegration` 10.0s 均实际执行，格式、vet、构建、Docker、迁移接管、race、容器冒烟与 lint 全绿。

## 阶段 F 前后端联调（本地实测）

- 后端在 Linux 测试机以 release 模式、真实 PostgreSQL/Redis、独立上传目录启动；前端 `atlas-console` 通过 Vite 开发代理连接该实例，使用无头 Edge 走真实页面流程。
- 登录：系统管理员登录成功，`/me` 与页面会话正常，未出现前端契约不匹配。
- 系统用户：列表真实分页与状态展示正常；页面新建用户成功（`POST /sys-user/sys-users` 200）；详情、编辑、头像上传均通过真实 UI 完成，`POST /sys-user/sys-users/{id}/avatar` 返回 `/files/{id}`，页面 `<img src="/files/1">` 经代理读取为 `200 image/png`、字节一致。
- 存储配置：页面读取 `storageType: local`；未配置 OSS 凭据与默认空间时切换 `aliyun` 被后端以真实业务错误拒绝，页面显示“存储空间不存在或尚未选择默认空间”，未伪装成功。
- 普通用户：管理列表真实请求 `200`，空库显示“没有符合当前条件的用户”，无伪造数据。
- 前端 `npm test` 29/29 通过，`npm run lint` 与 `npm run build` 通过。工作台仍使用前端本地模拟数据，符合 PRD 对模拟指标的限制，后端未新增伪造接口。
- 未做真实 OSS 云端联调与生产切换演练；这两项仍需单独授权与凭据。
- 备份恢复演练（隔离库，不含真实数据）：迁移后的库写入系统用户、普通用户（含 9007199254740993 大整数 ID）、`storage.type=aliyun`、存储空间与文件记录，`pg_dump` 后恢复到新库；账号数、空间/文件数、存储配置与 `goose_db_version` 版本 0/1 全部一致，行级字段核对无差异。
