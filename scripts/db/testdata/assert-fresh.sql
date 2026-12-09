-- 本文件仅在临时 PostgreSQL 17 测试库执行，业务数据事务结束后回滚。
BEGIN;
SET LOCAL TIME ZONE 'UTC';

DO $$
DECLARE
    admin_id bigint;
    space_id_fixture bigint;
    template_id bigint;
    notification_id bigint;
    touched_at timestamp;
BEGIN
    IF EXISTS (SELECT 1 FROM sys_user) THEN
        RAISE EXCEPTION '空库迁移不得写入默认管理员';
    END IF;
    IF (SELECT count(*) FROM sys_config) <> 26
        OR (SELECT count(*) FROM sys_config WHERE config_key IN (
                'auth.phone.enabled', 'auth.phone.code.enabled', 'auth.email.enabled', 'auth.email.code.enabled'
            ) AND config_value = 'true') <> 4
        OR (SELECT config_value FROM sys_config WHERE config_key = 'storage.type') IS DISTINCT FROM 'local' THEN
        RAISE EXCEPTION '系统配置种子错误';
    END IF;
    IF (SELECT count(*) FROM message_notification) <> 4 OR EXISTS (
        SELECT 1 FROM message_notification WHERE site_message_enabled OR sms_enabled OR sms_template_id IS NOT NULL
    ) THEN
        RAISE EXCEPTION '通知场景种子或默认开关错误';
    END IF;

    INSERT INTO sys_user (username, password, nickname) VALUES ('FixtureAdmin', 'not-a-hash', '测试')
        RETURNING id INTO admin_id;
    IF admin_id <> 1 THEN
        RAISE EXCEPTION '初始管理员应可用数据库 identity 获得 ID 1';
    END IF;
    BEGIN
        INSERT INTO sys_user (username, password, nickname) VALUES ('fixtureadmin', 'not-a-hash', '重复');
        RAISE EXCEPTION '用户名大小写冲突未拒绝';
    EXCEPTION WHEN unique_violation THEN
        NULL; -- 预期拒绝，不让失败插入中断其余断言。
    END;

    INSERT INTO user_account (id, user_no, email) VALUES (9007199254740993, 'A', 'migration-fixture@example.invalid');
    IF NOT EXISTS (SELECT 1 FROM user_account WHERE id = 9007199254740993 AND password IS NULL AND password_version = 0) THEN
        RAISE EXCEPTION 'Snowflake ID 或验证码注册默认值错误';
    END IF;
    BEGIN
        INSERT INTO user_account (user_no, phone) VALUES ('B', '13800000001');
        RAISE EXCEPTION '普通用户主键不应由数据库生成';
    EXCEPTION WHEN not_null_violation THEN NULL;
    END;
    BEGIN
        INSERT INTO user_account (id, user_no, email) VALUES (9007199254740994, 'B', 'migration-fixture@example.invalid');
        RAISE EXCEPTION '重复邮箱未拒绝';
    EXCEPTION WHEN unique_violation THEN NULL;
    END;
    BEGIN
        UPDATE user_account SET status = 2 WHERE id = 9007199254740993;
        RAISE EXCEPTION '非法普通用户状态未拒绝';
    EXCEPTION WHEN check_violation THEN NULL;
    END;

    UPDATE sys_config SET config_value = repeat('a', 300), updated_at = timestamp '2000-01-01 00:00:00'
        WHERE config_key = 'auth.email.smtp.password' RETURNING updated_at INTO touched_at;
    IF touched_at IS DISTINCT FROM LOCALTIMESTAMP THEN
        RAISE EXCEPTION 'updated_at 触发器未按 UTC 会话时钟更新';
    END IF;

    INSERT INTO storage_space (bucket_name, region_id) VALUES ('atlas-fixture', 'oss-cn-hangzhou') RETURNING id INTO space_id_fixture;
    INSERT INTO storage_file (provider, space_id, storage_key, content_type, size_bytes)
        VALUES ('local', NULL, repeat('字', 341), 'image/png', 10), ('aliyun', space_id_fixture, 'avatar.png', 'image/png', 10);
    BEGIN
        INSERT INTO storage_file (provider, storage_key, content_type, size_bytes) VALUES ('aliyun', 'avatar.png', 'image/png', 10);
        RAISE EXCEPTION 'OSS 文件缺少空间未拒绝';
    EXCEPTION WHEN check_violation THEN NULL;
    END;
    BEGIN
        INSERT INTO storage_file (provider, storage_key, content_type, size_bytes) VALUES ('local', repeat('字', 342), 'image/png', 10);
        RAISE EXCEPTION '超出 1023 字节的 UTF-8 存储键未拒绝';
    EXCEPTION WHEN check_violation THEN NULL;
    END;

    INSERT INTO sms_template (provider, name, template_code, kind, content)
        VALUES ('aliyun', '测试模板', 'fixture-template', 'notification', '通知') RETURNING id INTO template_id;
    BEGIN
        INSERT INTO sms_template (provider, name, template_code, kind, content)
            VALUES ('aliyun', '重复模板', 'fixture-template', 'verification', '验证码');
        RAISE EXCEPTION '同服务商模板编号重复未拒绝';
    EXCEPTION WHEN unique_violation THEN NULL;
    END;
    INSERT INTO message_notification (category, code, name, description, sms_template_id)
        VALUES ('custom', 'fixture', '测试场景', '测试', template_id) RETURNING id INTO notification_id;
    DELETE FROM sms_template WHERE id = template_id;
    IF NOT EXISTS (SELECT 1 FROM message_notification WHERE id = notification_id AND sms_template_id IS NULL) THEN
        RAISE EXCEPTION '删除短信模板后应保留通知场景，仅清除模板关联';
    END IF;
END;
$$;

ROLLBACK;
