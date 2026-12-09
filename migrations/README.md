# Goose 数据库迁移

本目录只保存 Atlas Go 使用的 Goose 版本迁移 SQL。

## 规则

- 新建迁移：make migrate-create name=描述性名称。
- 本地状态：make migrate-status。
- 执行迁移：make migrate-up。
- 连接串通过 ATLAS_DATABASE_URL 或 DATABASE_URL 注入。
- 已发布的迁移文件不可修改；结构变化只能新增迁移。
- 不使用 GORM AutoMigrate 管理生产 schema。
- Goose 迁移历史与旧 Java 后端的 Flyway 历史独立，不能混用。
- 生产迁移前必须完成可验证备份，并验证空库安装和上一受支持版本升级。

当前尚无 Goose 业务迁移。第一份业务迁移应在需求、数据库设计和历史 schema 核对完成后创建。
