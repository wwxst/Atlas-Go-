#!/usr/bin/env bash
set -euo pipefail

# 本脚本创建和清理两个随机命名的数据库；只允许显式指向一次性测试实例。
: "${PGHOST:?请设置独立 PostgreSQL 17 测试实例地址}"
: "${PGUSER:?请设置独立测试实例的可建库角色}"
: "${PGDATABASE:?请设置独立测试实例的维护库名称}"
for tool in psql pg_dump goose make; do
    if ! command -v "$tool" >/dev/null; then
        printf '缺少迁移测试工具：%s\n' "$tool" >&2
        exit 1
    fi
done
export PGCLIENTENCODING=UTF8
cd -- "$(dirname -- "${BASH_SOURCE[0]}")/../.."

prefix="atlas_migration_${BASHPID}_${RANDOM}"
fresh="${prefix}_fresh"
legacy="${prefix}_legacy"
workdir=$(mktemp -d)
created=()

test_psql() {
    psql -X -w -v ON_ERROR_STOP=1 "$@"
}

cleanup() {
    local status=$? database
    for database in "${created[@]}"; do
        test_psql -c "DROP DATABASE \"$database\"" || status=1
    done
    rm -f -- "$workdir/before.sql" "$workdir/after.sql" || status=1
    rmdir -- "$workdir" || status=1
    exit "$status"
}
trap cleanup EXIT

for database in "$fresh" "$legacy"; do
    test_psql -c "CREATE DATABASE \"$database\" WITH TEMPLATE template0 ENCODING 'UTF8'"
    created+=("$database")
done

fresh_dsn="dbname=$fresh options='-c TimeZone=UTC -c search_path=public'"
legacy_dsn="dbname=$legacy options='-c TimeZone=UTC -c search_path=public'"

migrate() {
    local dsn=$1
    shift
    GOOSE_DRIVER=postgres GOOSE_DBSTRING="$dsn" goose -env=none -dir migrations -table public.goose_db_version "$@"
}

adopt() {
    ATLAS_DATABASE_URL="$legacy_dsn" ATLAS_BASELINE_REFERENCE_URL="$fresh_dsn" bash scripts/db/adopt-flyway-v3.sh
}

expect_failure() {
    local expected=$1 output
    shift
    if output=$("$@" 2>&1); then
        printf '本应失败却成功：%s\n' "$expected" >&2
        return 1
    fi
    if [[ "$output" != *"$expected"* ]]; then
        printf '失败原因与预期不符：%s\n%s\n' "$expected" "$output" >&2
        return 1
    fi
}

assert_goose_history() {
    local observed
    observed=$(test_psql --dbname="$1" -At -c 'SELECT string_agg(version_id::text, chr(44) ORDER BY id) FROM public.goose_db_version WHERE is_applied')
    if [[ "$observed" != "$2" ]]; then
        printf 'Goose 历史应为 [%s]，实际为 [%s]\n' "$2" "$observed" >&2
        return 1
    fi
}

printf '验证空库初始化、重复执行和拒绝回退\n'
migrate "$fresh_dsn" up-to 1
migrate "$fresh_dsn" up-to 1
# 文档使用服务同一变量；兼容变量误指向别处时不得覆盖该目标。
ATLAS_DATABASE_URL="$fresh_dsn" DATABASE_URL="dbname=${prefix}_missing" make SHELL=bash migrate-status
expect_failure 'Atlas 初始基线不可回退' migrate "$fresh_dsn" down
assert_goose_history "$fresh_dsn" '0,1'
test_psql --dbname="$fresh_dsn" < scripts/db/testdata/assert-fresh.sql

printf '验证其他 schema 中存在用户关系时拒绝空库初始化\n'
test_psql --dbname="$legacy_dsn" -c 'CREATE SCHEMA fixture_ops; CREATE TABLE fixture_ops.invoice (id bigint PRIMARY KEY)'
expect_failure '目标不是空的 Atlas 数据库' migrate "$legacy_dsn" up-to 1
assert_goose_history "$legacy_dsn" '0'
test_psql --dbname="$legacy_dsn" -c 'DROP TABLE fixture_ops.invoice; DROP SCHEMA fixture_ops'

printf '验证已有 Flyway 库不会执行 Goose 初始化 DDL\n'
for sql in docs/database/legacy-flyway/V[123]__*.sql; do
    test_psql --dbname="$legacy_dsn" --single-transaction --file=- < "$sql"
done
test_psql --dbname="$legacy_dsn" < scripts/db/testdata/legacy-v3-fixture.sql
expect_failure '目标不是空的 Atlas 数据库' migrate "$legacy_dsn" up-to 1
assert_goose_history "$legacy_dsn" '0'

printf '验证参考库不可用时不会登记 Goose 版本\n'
expect_failure '参考库必须是 PostgreSQL 17' env ATLAS_DATABASE_URL="$legacy_dsn" \
    ATLAS_BASELINE_REFERENCE_URL="dbname=${prefix}_missing" bash scripts/db/adopt-flyway-v3.sh
assert_goose_history "$legacy_dsn" '0'

printf '验证 schema 漂移和历史校验不一致均被拒绝\n'
test_psql --dbname="$legacy_dsn" -c 'ALTER TABLE public.sys_user ADD COLUMN unexpected text'
expect_failure '目标数据库结构与 Goose 00001 不一致' adopt
assert_goose_history "$legacy_dsn" '0'
test_psql --dbname="$legacy_dsn" -c 'ALTER TABLE public.sys_user DROP COLUMN unexpected'
test_psql --dbname="$legacy_dsn" -c 'CREATE SCHEMA fixture_ops; CREATE TABLE fixture_ops.template_audit (template_id bigint REFERENCES public.sms_template(id) ON DELETE RESTRICT)'
expect_failure '目标数据库结构与 Goose 00001 不一致' adopt
assert_goose_history "$legacy_dsn" '0'
test_psql --dbname="$legacy_dsn" -c 'DROP TABLE fixture_ops.template_audit; DROP SCHEMA fixture_ops'
test_psql --dbname="$legacy_dsn" -c "UPDATE public.flyway_schema_history SET checksum = 0 WHERE version = '3'"
expect_failure '仅支持原始 Flyway V1–V3' adopt
assert_goose_history "$legacy_dsn" '0'
test_psql --dbname="$legacy_dsn" -c "UPDATE public.flyway_schema_history SET checksum = 880261320 WHERE version = '3'"

printf '验证失败的并发唯一索引阻止接管\n'
# 现有配置包含重复值；并发建唯一索引失败后仍留下无效索引，普通结构 dump 可能忽略它。
expect_failure '23505' test_psql --dbname="$legacy_dsn" -v VERBOSITY=verbose \
    -c 'CREATE UNIQUE INDEX CONCURRENTLY fixture_invalid_config_value ON public.sys_config(config_value)'
expect_failure '目标数据库包含无效或未就绪的索引' adopt
assert_goose_history "$legacy_dsn" '0'
test_psql --dbname="$legacy_dsn" -c 'DROP INDEX public.fixture_invalid_config_value'

# 对照整个业务 schema、数据和 identity 序列；仅排除由 Goose 管理的元数据。
dump_legacy() {
    pg_dump --no-password --dbname="$legacy_dsn" --schema=public --no-owner --no-privileges \
        --exclude-table=public.goose_db_version --exclude-table=public.goose_db_version_id_seq |
        sed -e '/^\\restrict [a-zA-Z0-9]*$/d' -e '/^\\unrestrict [a-zA-Z0-9]*$/d'
}

printf '验证接管、重复接管及 Goose 正常识别版本，结构、数据和序列保持不变\n'
dump_legacy > "$workdir/before.sql"
adopt
adopt
migrate "$legacy_dsn" up-to 1
assert_goose_history "$legacy_dsn" '0,1'
dump_legacy > "$workdir/after.sql"
cmp -- "$workdir/before.sql" "$workdir/after.sql"
