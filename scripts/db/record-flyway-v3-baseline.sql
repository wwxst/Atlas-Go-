-- 仅由 adopt-flyway-v3.sh 在结构比对通过后调用；不执行任何业务 DDL 或 DML。
SET LOCAL search_path TO pg_catalog;
SET LOCAL lock_timeout TO '5s';
LOCK TABLE public.flyway_schema_history IN SHARE MODE;
LOCK TABLE public.goose_db_version IN SHARE ROW EXCLUSIVE MODE;

DO $$
DECLARE
    flyway_history jsonb;
    goose_versions bigint[];
    all_applied boolean;
BEGIN
    -- 校验原始上游脚本的 CRC32（Flyway 按 UTF-8 逐行计算，不包含换行）。
    -- V1 的值来自未删减的上游文件，不是本仓库省略默认管理员种子的副本。
    SELECT jsonb_agg(jsonb_build_array(version, type, script, checksum, success) ORDER BY installed_rank)
    INTO flyway_history
    FROM public.flyway_schema_history;
    IF flyway_history IS DISTINCT FROM '[
        ["1", "SQL", "V1__initial_schema.sql", 1284741821, true],
        ["2", "SQL", "V2__email_sms_provider_settings.sql", 1072424797, true],
        ["3", "SQL", "V3__message_notification_settings.sql", 880261320, true]
    ]'::jsonb THEN
        RAISE EXCEPTION '仅支持原始 Flyway V1–V3 均按顺序成功执行的库；未登记 Goose 基线';
    END IF;

    -- pg_dump 会省略部分无效索引；失败的并发唯一索引仍可能影响业务写入。
    IF EXISTS (
        SELECT 1 FROM pg_index i
        JOIN pg_class c ON c.oid = i.indexrelid
        JOIN pg_namespace n ON n.oid = c.relnamespace
        WHERE n.nspname NOT IN ('pg_catalog', 'information_schema') AND n.nspname !~ '^pg_'
          AND NOT (i.indisvalid AND i.indisready AND i.indislive)
    ) THEN
        RAISE EXCEPTION '目标数据库包含无效或未就绪的索引；未登记 Goose 基线';
    END IF;

    SELECT array_agg(version_id ORDER BY id), bool_and(is_applied)
    INTO goose_versions, all_applied
    FROM public.goose_db_version;
    IF all_applied AND goose_versions = ARRAY[0, 1]::bigint[] THEN
        RAISE NOTICE 'Goose 版本 1 已登记，无需重复写入';
    ELSIF all_applied AND goose_versions = ARRAY[0]::bigint[] THEN
        INSERT INTO public.goose_db_version (version_id, is_applied) VALUES (1, TRUE);
    ELSE
        RAISE EXCEPTION 'Goose 历史非空白基线或已登记的版本 1；请先核对环境';
    END IF;
END;
$$;
