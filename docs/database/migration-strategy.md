# PostgreSQL 数据库与迁移策略

## 1. 数据库基线

- 唯一支持的主数据库为 PostgreSQL 17。
- 数据库服务器和应用时间统一使用 UTC。
- 现有表使用小写 snake_case。
- 现有时间字段为 TIMESTAMP WITHOUT TIME ZONE，应用读写时必须按 UTC 解释。
- Go 使用 int64 承载 BIGINT 主键；普通用户 ID 对外 JSON 使用十进制字符串。

## 2. Goose 迁移规则

Go 版本使用 Goose 管理 SQL schema：

- 迁移目录统一为根目录 migrations/。
- 文件采用有序版本号和描述性名称，说明变更目的及数据影响。表和重要字段的数据库注释随 Goose 迁移维护。
- 每个迁移明确 Up；只有确实可逆且安全时才提供 Down。
- 已发布迁移不可编辑；后续变更新增版本。
- 不在应用启动时调用 GORM AutoMigrate。
- 不通过应用启动自动删除表、清空数据或重建 schema。
- 新迁移必须在空 PostgreSQL 17 数据库和升级路径上分别验证。
- 生产迁移前备份并评估 DDL 锁、耗时和磁盘空间。

## 3. 长期数据库维护铁律

1. **迁移文件不可修改**：已经发布或在任何共享环境执行过的迁移文件永远不修改。
2. **只能增加版本**：新需求通过新增版本迁移实现，不重写历史迁移。
3. **禁止随意删除数据**：删除表、字段或数据必须经过专门迁移设计，说明数据影响、保留期限和恢复办法。
4. **升级前备份**：生产迁移前必须有可验证的备份，不能只确认“备份任务已启动”。
5. **升级必须测试**：同时测试全新空库安装和从上一受支持版本升级；涉及真实历史数据时，在脱敏备份副本上验证。

### Expand / Contract 复杂升级

对于不能一次完成且可能影响旧版本的结构变更，按以下顺序执行：

1. **Expand**：先新增字段、表或索引，不删除旧结构。
2. 新代码在过渡期兼容新旧字段，必要时短期双写并监控一致性。
3. 回填历史数据，校验行数、空值、唯一性和关键关联。
4. 确认所有运行实例和任务均不再读取旧字段。
5. 在后续独立迁移中执行 **Contract**，删除旧字段或旧结构。

每一步都必须有明确的迁移目的、数据影响、验证方式和失败恢复方案。禁止在同一发布中贸然完成破坏性删除。

## 4. 现有 schema 参考

现有 Java 后端的 Flyway V1–V3 脚本见 [legacy-flyway](legacy-flyway/)，仅供核对和移植，不属于 Goose 执行目录。

当前 schema 的主要表：

| 表 | 用途 | 来源 |
| --- | --- | --- |
| sys_user | 系统管理员账号 | V1 |
| user_account | 普通用户账号 | V1 |
| sys_config | 登录、服务商和存储配置 | V1、V2 |
| storage_space | OSS Bucket 绑定 | V1 |
| storage_file | 文件元数据和真实存储位置 | V1 |
| sms_template | 短信模板登记 | V2 |
| message_notification | 消息通知场景配置数据 | V3 |

message_notification 表目前只代表已有 schema 配置记录；对应业务通知 API 和消息投递不属于第一阶段已实现能力。

## 5. 关键数据约束

- sys_user、storage_space、storage_file 使用 BIGINT identity 主键。
- user_account.id 由服务端生成 Snowflake ID，不依赖数据库自增。
- 普通用户 ID 在 JSON 中必须返回十进制字符串，不能转为 JavaScript Number。
- 用户名、手机号、邮箱、user_no 和短信模板 provider/template_code 等唯一性由数据库唯一约束保证。
- storage_file 必须能确定文件真实 provider；aliyun 文件必须关联空间，本地文件不关联 OSS 空间。
- sys_config 保存敏感配置密文，不保存加密主密钥。
- 表名、列名使用小写 snake_case；索引来自真实查询、排序、关联和唯一性需求。

## 6. 从 Flyway 切换到 Goose

不能把旧 Flyway 脚本直接放进 Goose 目录执行，也不能在已有生产库上直接执行一份会重建现有表的 Goose 初始迁移。

切换前必须逐环境检查：

1. 数据库版本、表结构、索引、约束、触发器和初始数据。
2. flyway_schema_history 的实际版本和成功状态。
3. 是否有线上数据、上传文件和 Redis 会话需要保留。
4. 目标 Goose baseline 如何与已有 schema 对齐。

全新空数据库使用 [Goose 00001](../../migrations/00001_atlas_initial_schema.sql)。已有 Flyway V3 库按 [接管运行手册](flyway-v3-takeover.md) 在备份副本上验证结构和历史后登记版本 `1`，不运行初始 DDL。禁止通过删除 `flyway_schema_history`、删除 volume 或重建数据库绕过问题。

## 7. 数据迁移与发布

- 迁移前制作数据库备份，并实际验证可恢复。
- 若存在 MySQL 历史数据，不能把 Flyway baseline 当成跨数据库迁移；必须单独转换类型、主键、时间、唯一约束和序列。
- Go 与 Java 切换时避免两个后端同时写同一业务库。
- 切换前对关键表行数、主键范围、唯一键、空值和关键关联做校验。
- 应用回滚不会自动回滚数据库迁移；迁移失败时保留现场并按已验证的恢复方案处理。
