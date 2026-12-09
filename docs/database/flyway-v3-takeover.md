# Flyway V3 接管运行手册

此流程仅适用于 Atlas 专用的 PostgreSQL 17 库：业务表位于 `public`，原始 Flyway V1–V3 均成功，且全库结构与 [Goose 00001](../../migrations/00001_atlas_initial_schema.sql) 对齐的 PostgreSQL 17 库。不是从 V1/V2 或 MySQL 升级的脚本。仍处于 V1/V2 的库需先在备份副本验证由原 Flyway 正常升级到 V3；曾以 `BASELINE` 跳过 V1 或存在其他历史、额外业务对象、结构漂移的库需要单独核实，不得改迁移历史以通过检查。

## 前置条件

1. 固定待发布 Git 提交与 Goose 版本（见根目录 `Makefile`），准备同一 PostgreSQL 17 大版本的 `psql`、`pg_dump` 与 Bash。确认目标库、数据库角色和备份标识；连接角色需能读取 `public` 结构与 Flyway 历史、锁定历史表，以及维护 Goose 版本表。连接串从受控配置注入，使用不带密码的连接串配合受控 `PGPASSFILE`，避免密码出现在 `psql`/`pg_dump` 进程参数。终端不得开启命令回显或把连接串粘贴到日志。
2. 停止 Java 后端及所有写入、定时任务和数据库迁移，保持停写到验证结束；同一窗口仅一名操作者执行接管。结构比对与版本登记使用不同连接，不得在其间修改任何 schema。迁移锁等待、耗时及部署窗口在演练中测量后再批准。
3. 创建并验证可恢复的备份。先在隔离 PostgreSQL 17 实例恢复脱敏备份并完整演练。另建一次性参考库，使用同提交 Goose `up-to 1` 生成 `00001`；参考与目标应使用相同数据库编码、locale/排序规则；应用和迁移连接均须使用 UTC。不要在目标库运行初始化 DDL。
4. 检查角色、所有者和权限是否适合 Go 后端。脚本比较整个数据库的表、列、类型、索引、约束、触发器、序列定义及函数等，避免漏掉跨 schema 的约束，并忽略表对象注释、所有者与授权；这三项故意不被改写，也不能用结构比对代替权限验收。Flyway 与 Goose 元数据分别校验。

## 执行

以下命令从仓库根目录运行。两个变量指向不同数据库，先注入一次性参考库连接串，完成参考库初始化后按环境注入目标库连接串。使用 `SHOW TimeZone` 和 `SELECT current_schema()` 核对两个连接，结果须分别为 `UTC` 与 `public`。

```bash
GOOSE_DRIVER=postgres GOOSE_DBSTRING="$ATLAS_BASELINE_REFERENCE_URL" \
  goose -env=none -dir migrations -table public.goose_db_version up-to 1
bash scripts/db/adopt-flyway-v3.sh
make migrate-status
```

脚本通过对比 `pg_dump --schema-only` 结果拒绝结构漂移，由 Goose 自己建立 `public.goose_db_version`，然后在事务内锁定并核对历史（版本、文件名、原始 Flyway CRC32 和成功状态），并从 PostgreSQL 系统目录拒绝无效或未就绪的索引（`pg_dump` 可能省略它们），通过后仅登记 Goose 版本 `1`。Goose 版本 `0` 是工具元数据，不代表业务迁移；如果后续核对失败，可能只留下这条记录。相同历史与结构下重复接管不会增加记录；已有其他 Goose 版本时拒绝登记。不要单独执行脚本内部的登记 SQL，也不要手工篡改历史。

基线确认后，只有后续新增的 Goose 迁移才需要按发布流程执行；保留 `flyway_schema_history`，Go 服务启动不会执行任何迁移。若 V1–V3 校验值不同，逐环境追溯实际已发布脚本与变更记录，不允许用 `flyway repair` 或直接改历史绕过接管检查。

## 证据与失败处理

执行前后保存相同的数据校验结果（仅在受控环境存放原始快照）：

- 记录七张业务表行数、各 BIGINT 主键的最小/最大值与 identity 序列状态。保留系统用户 ID `1`、已有密码哈希和版本字段、普通用户 Snowflake ID；不导出密码哈希或联系方式到发布记录。
- 对比现有系统配置键和配置值、文件元数据与头像/OSS 空间引用、通知模板引用。检查 `sys_user.avatar_file_id`、`storage_file.space_id` 的非空引用是否可解析，以及 `sys_config` 中默认空间指向是否有效；这些历史关系不由接管补加外键。核对已存在的 `message_notification` 自定义配置和模板关联。关键数据异常时停止切换，不在接管脚本中修数据。
- 用备份副本或受控校验工具比较业务内容与 Flyway 记录；日志仅记录检查结果、行数和不敏感的标识。文件字节、OSS 权限、Redis Session 的兼容性在后续切换阶段独立验收，不能用本步骤的结构或行数证明。
- 失败时保留现场与日志，确认是否已经登记 `1`，继续暂停写入并决定向前修复或按演练方案恢复。禁止使用 `goose down`、删除历史、重设序列或重建已有业务库。应用回滚独立于数据库恢复，始终保持只有一个后端拥有写入权。

本仓库测试使用历史参考 SQL 和合成的历史/数据记录，不等于验证了任何实际环境。生产接管及发布仍须人工审批。
