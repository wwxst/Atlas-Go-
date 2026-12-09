# Goose 数据库迁移

本目录只保存 Atlas Go 使用的 Goose 版本迁移 SQL。

## 规则

- 新建迁移：make migrate-create name=描述性名称。
- 本地状态：make migrate-status。
- 执行迁移：make migrate-up。
- 连接串优先使用服务相同的 `ATLAS_DATABASE_URL`；未设置时才回退到 `DATABASE_URL`。
- 已发布的迁移文件不可修改；结构变化只能新增迁移。
- 不使用 GORM AutoMigrate 管理生产 schema。
- Goose 迁移历史与旧 Java 后端的 Flyway 历史独立，不能混用。
- 生产迁移前必须完成可验证备份，并验证空库安装和上一受支持版本升级。

## 版本 00001

- [00001_atlas_initial_schema.sql](00001_atlas_initial_schema.sql) 将 V1–V3 合并为一次事务性的空库初始化。使用 PostgreSQL 17、UTF-8、`public` schema；部署连接须采用 UTC。
- 新库由 `make migrate-up` 初始化；迁移保留配置和通知种子，但**不**预置管理员。ID `1` 由后续受控管理员初始化使用，不在已有库重置序列。
- `make migrate-status` 在首次运行时可能创建 `public.goose_db_version`。迁移不随应用启动执行；初始版本没有安全的 Down，因此显式拒绝回退。
- 已有 Flyway 库严禁执行初始迁移；按 [Flyway V3 接管运行手册](../docs/database/flyway-v3-takeover.md) 验证并登记版本 `1`。

## 真实集成测试

使用安装了同版本 Goose、PostgreSQL 17 客户端和 GNU Make 的 Bash 环境，通过 `PGHOST`、`PGPORT`、`PGUSER`、`PGDATABASE` 及受控凭据连接**独立的可丢弃 PostgreSQL 17 测试实例**。测试角色需能创建数据库；脚本只清理自己成功创建的随机命名数据库，不要连接共享环境。

```bash
bash scripts/db/test-migrations.sh
```

CI 使用实际构建镜像中的 Goose 和 PostgreSQL 17 服务运行同一脚本。测试包含空库安装、重复执行、主要约束和触发器、拒绝 Down、非空库（含其他 schema）初始化拒绝、参考库不可用或结构/历史漂移及无效索引时拒绝接管、接管幂等，以及接管前后业务结构（含主键、索引和约束）、已有记录和 identity 序列一致。
