-- 使用仓库 V1–V3 SQL 后构造旧库样本；这些都是测试记录，不是生产数据或实际 Flyway 执行证明。
CREATE TABLE flyway_schema_history (
    installed_rank integer PRIMARY KEY,
    version varchar(50),
    description varchar(200) NOT NULL,
    type varchar(20) NOT NULL,
    script varchar(1000) NOT NULL,
    checksum integer,
    installed_by varchar(100) NOT NULL DEFAULT current_user,
    installed_on timestamp NOT NULL DEFAULT LOCALTIMESTAMP,
    execution_time integer NOT NULL DEFAULT 0,
    success boolean NOT NULL
);
INSERT INTO flyway_schema_history (installed_rank, version, description, type, script, checksum, success)
VALUES (1, '1', 'initial schema', 'SQL', 'V1__initial_schema.sql', 1284741821, true),
       (2, '2', 'email sms provider settings', 'SQL', 'V2__email_sms_provider_settings.sql', 1072424797, true),
       (3, '3', 'message notification settings', 'SQL', 'V3__message_notification_settings.sql', 880261320, true);

INSERT INTO storage_space (bucket_name, region_id, access_domain)
VALUES ('atlas-fixture-bucket', 'oss-cn-hangzhou', 'https://atlas-fixture.example.invalid');
INSERT INTO storage_file (provider, space_id, storage_key, content_type, size_bytes)
VALUES ('aliyun', 1, 'fixture/avatar.png', 'image/png', 123);
INSERT INTO sys_user (username, password, nickname, avatar_file_id, auth_version)
VALUES ('legacy-fixture', 'opaque-fixture-hash', '已有管理员', 1, 7);
INSERT INTO user_account (id, user_no, email, nickname, password_version, status)
VALUES (9007199254740993, 'LEGACY', 'legacy-fixture@example.invalid', '已有用户', 3, 0);
UPDATE sys_config SET config_value = 'tencent' WHERE config_key = 'auth.sms.provider';
UPDATE sys_config SET config_value = 'opaque-fixture-ciphertext' WHERE config_key = 'auth.email.smtp.password';
INSERT INTO sms_template (provider, name, template_code, kind, content, variables_json, review_status)
VALUES ('tencent', '已有模板', 'fixture-template', 'notification', '已有内容', '["code"]', 'approved');
UPDATE message_notification SET sms_enabled = TRUE, sms_template_id = 1, sms_variable_mappings = '{"code":"eventCode"}'
WHERE code = 'member.registered';
INSERT INTO message_notification (category, code, name, description) VALUES ('custom', 'fixture', '自定义', '已有配置');
