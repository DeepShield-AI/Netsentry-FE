#!/usr/bin/env bash
# init-postgres.sh
#
# 应用 schema/postgres.sql 到目标 PostgreSQL 实例。
# 默认连本机 docker-compose 起的 Postgres；可通过环境变量覆盖。
#
# 用法：
#   bash scripts/init-postgres.sh
#   PG_HOST=pg.prod.local PG_PORT=5432 PG_USER=siteguard PG_PASS=xxx bash scripts/init-postgres.sh

set -euo pipefail

PG_HOST="${PG_HOST:-127.0.0.1}"
PG_PORT="${PG_PORT:-5432}"
PG_USER="${PG_USER:-siteguard}"
PG_PASS="${PG_PASS:-siteguard}"
PG_DB="${PG_DB:-siteguard}"
SCHEMA_FILE="${SCHEMA_FILE:-$(dirname "$0")/../schema/postgres.sql}"

if [[ ! -f "$SCHEMA_FILE" ]]; then
    echo "[ERROR] schema file not found: $SCHEMA_FILE" >&2
    exit 1
fi

echo "=== Applying PostgreSQL schema ==="
echo "  Host:     $PG_HOST:$PG_PORT"
echo "  User:     $PG_USER"
echo "  Database: $PG_DB"
echo "  Schema:   $SCHEMA_FILE"

export PGPASSWORD="$PG_PASS"

if docker ps --format '{{.Names}}' 2>/dev/null | grep -q siteguard-postgres; then
    echo "  Method:   docker exec (siteguard-postgres)"
    docker exec -i siteguard-postgres \
        psql -h "$PG_HOST" -p "$PG_PORT" -U "$PG_USER" -d "$PG_DB" \
        -v ON_ERROR_STOP=1 \
        < "$SCHEMA_FILE"
elif command -v psql >/dev/null 2>&1; then
    echo "  Method:   local psql"
    psql -h "$PG_HOST" -p "$PG_PORT" -U "$PG_USER" -d "$PG_DB" \
         -v ON_ERROR_STOP=1 \
         -f "$SCHEMA_FILE"
else
    echo "[ERROR] neither docker container 'siteguard-postgres' nor local psql found" >&2
    echo "  Hint: docker compose -f deploy/compose/docker-compose.yml up -d postgres" >&2
    exit 1
fi

echo ""
echo "✅ Schema applied. Listing tables in schema 'siteguard':"
if docker ps --format '{{.Names}}' 2>/dev/null | grep -q siteguard-postgres; then
    docker exec siteguard-postgres \
        psql -h "$PG_HOST" -p "$PG_PORT" -U "$PG_USER" -d "$PG_DB" \
        -c "\dt siteguard.*"
fi
