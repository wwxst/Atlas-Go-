# 当前数据库结构摘要

本文件是对旧 Java 后端 V1–V3 PostgreSQL 迁移脚本的结构摘要。完整历史 SQL 见 [legacy-flyway](legacy-flyway/)。Go 版本落地时以经过审核的 Goose 迁移和真实 PostgreSQL schema 为准。

## sys_user

系统用户表。

- id：BIGINT identity 主键。
- username：登录名，唯一性按 LOWER(username) 保证。
- password：bcrypt 哈希。
- nickname：昵称。
- avatar_file_id：头像文件 ID，可空。
- status：账号状态。
- auth_version：认证版本，密码重置或状态变化时递增。
- created_at、updated_at：UTC 语义时间戳。

## user_account

普通用户表。

- id：BIGINT 主键，由服务端生成 Snowflake ID。
- user_no：对外展示编号，唯一。
- phone、email：可空且分别唯一。
- password：bcrypt 哈希，可空（允许验证码注册账号）。
- password_version：密码版本。
- nickname、avatar：用户资料。
- status：账号状态。
- created_at、updated_at：UTC 语义时间戳。

## sys_config

系统配置表，以 config_key 为主键，保存登录渠道、短信/SMTP 服务商和存储配置。V2 将 config_value 扩展为 TEXT。敏感值保存加密密文，密钥只由部署环境提供。

## storage_space

OSS 空间绑定表，保存 Bucket 名称、真实 Region ID、访问域名和时间。只表示 Atlas 的绑定关系，不创建或删除云端 Bucket。

## storage_file

文件元数据表，保存 provider、space_id、storage_key、content_type、size_bytes 和时间。读取与删除根据记录中的实际存储位置，不根据当前全局存储开关推断。

## sms_template

短信模板本地登记表，保存 provider、模板名称、服务商 template_code、用途、内容、变量、审核状态和启用状态。登记不等于向服务商提交模板审核。

## message_notification

消息通知场景配置表，保存 category、code、name、description、站内信内容配置、短信模板关联和变量映射。现有 schema 含该表，但对应业务通知 API/投递能力不属于 Go 第一阶段已确认范围。

## 时间与更新时间

旧 schema 和 [Goose 空库基线](../../migrations/00001_atlas_initial_schema.sql) 均使用 `TIMESTAMP WITHOUT TIME ZONE`。默认值和 `updated_at` 触发器沿用 `LOCALTIMESTAMP`，业务连接须使用 UTC。空库基线保留 V1–V3 的配置及通知场景种子，但不写入历史默认管理员；已有库接管保留所有业务记录和 identity 序列。若改用 `timestamptz` 或移除触发器，必须作为单独 schema 决策并完成迁移验证。
