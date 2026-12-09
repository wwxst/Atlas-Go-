#!/usr/bin/env bash
set -euo pipefail

# 接管须在备份副本演练、且目标库停写停迁移后由单一操作者执行。
: "${ATLAS_DATABASE_URL:?请设置已确认的 Flyway V3 目标库连接串}"
: "${ATLAS_BASELINE_REFERENCE_URL:?请设置由同版本 Goose 00001 初始化的独立参考库连接串}"

script_dir=$(cd -- "$(dirname -- "${BASH_SOURCE[0]}")" && pwd)
export PGCLIENTENCODING=UTF8

reject() {
    printf '%s\n' "$1" >&2
    exit 1
}

# 检查两个连接实际指向支持的服务，且不会把基线写进错误的 schema。
check_database() {
    local compatible
    compatible=$(psql -X -At -w -v ON_ERROR_STOP=1 --dbname="$1" <<'SQL'
SELECT current_setting('server_version_num')::integer / 10000 = 17
   AND current_setting('server_encoding') = 'UTF8'
   AND current_schema() = 'public'
   AND current_setting('TimeZone') = 'UTC'
   AND NOT pg_is_in_recovery();
SQL
) || return 1
    [[ "$compatible" == t ]]
}

check_database "$ATLAS_DATABASE_URL" || reject '目标必须是 PostgreSQL 17 可写主库，使用 UTF8、public 和 UTC。'
check_database "$ATLAS_BASELINE_REFERENCE_URL" || reject '参考库必须是 PostgreSQL 17 可写主库，使用 UTF8、public 和 UTC。'

reference_ready=$(psql -X -At -w -v ON_ERROR_STOP=1 --dbname="$ATLAS_BASELINE_REFERENCE_URL" <<'SQL'
SELECT to_regclass('public.flyway_schema_history') IS NULL
   AND array_agg(version_id ORDER BY id) = ARRAY[0, 1]::bigint[]
   AND bool_and(is_applied)
FROM public.goose_db_version;
SQL
)
[[ "$reference_ready" == t ]] || reject '参考库必须由当前版本的 Goose 00001 初始化，且不能含有 Flyway 历史。'

workdir=$(mktemp -d)
trap 'rm -f -- "$workdir/target.sql" "$workdir/reference.sql"; rmdir -- "$workdir"' EXIT

# 比较整个 Atlas 专用数据库，避免遗漏其他 schema 指向业务表的约束。
# 所有者、授权和注释不作为结构签名；只移除客户端随机令牌和版本头。
dump_schema() {
    pg_dump --no-password --dbname="$1" --schema-only --lock-wait-timeout=5s \
        --encoding=UTF8 --no-owner --no-privileges --no-comments \
        --exclude-table=public.flyway_schema_history \
        --exclude-table=public.goose_db_version \
        --exclude-table=public.goose_db_version_id_seq |
        sed -e '/^\\restrict [a-zA-Z0-9]*$/d' -e '/^\\unrestrict [a-zA-Z0-9]*$/d' \
            -e '/^-- Dumped from database version /d' -e '/^-- Dumped by pg_dump version /d'
}

dump_schema "$ATLAS_BASELINE_REFERENCE_URL" > "$workdir/reference.sql"
dump_schema "$ATLAS_DATABASE_URL" > "$workdir/target.sql"
cmp -s "$workdir/reference.sql" "$workdir/target.sql" ||
    reject '目标数据库结构与 Goose 00001 不一致；停止接管，请在受控环境定位差异。'

# 由锁定版本的 Goose 初始化自己的版本表（只写版本 0，不执行业务迁移）。
(
    cd -- "$script_dir/../.."
    GOOSE_DRIVER=postgres GOOSE_DBSTRING="$ATLAS_DATABASE_URL" \
        goose -env=none -dir migrations -table public.goose_db_version status
)
psql -X -w -v ON_ERROR_STOP=1 --dbname="$ATLAS_DATABASE_URL" --single-transaction --file=- \
    < "$script_dir/record-flyway-v3-baseline.sql"
printf 'Goose 版本 1 已登记；本流程不改写业务表。\n'
