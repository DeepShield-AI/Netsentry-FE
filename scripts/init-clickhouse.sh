#!/usr/bin/env bash
# init-clickhouse.sh
#
# 应用 schema/clickhouse.sql 到目标 ClickHouse 实例。
# 默认连本机 docker-compose 起的 ClickHouse；可通过环境变量覆盖。
#
# 用法：
#   bash scripts/init-clickhouse.sh
#   CH_HOST=ch.prod.local CH_PORT=9000 CH_USER=admin CH_PASS=xxx bash scripts/init-clickhouse.sh

set -euo pipefail

CH_HOST="${CH_HOST:-127.0.0.1}"
CH_PORT="${CH_PORT:-9000}"
CH_USER="${CH_USER:-default}"
CH_PASS="${CH_PASS:-}"
SCHEMA_FILE="${SCHEMA_FILE:-$(dirname "$0")/../schema/clickhouse.sql}"

if [[ ! -f "$SCHEMA_FILE" ]]; then
    echo "[ERROR] schema file not found: $SCHEMA_FILE" >&2
    exit 1
fi

echo "=== Applying ClickHouse schema ==="
echo "  Host:     $CH_HOST:$CH_PORT"
echo "  User:     $CH_USER"
echo "  Schema:   $SCHEMA_FILE"

# 优先用容器内的 clickhouse-client（避免本机装 client）
if command -v docker >/dev/null 2>&1 && docker ps --format '{{.Names}}' | grep -q siteguard-clickhouse; then
    echo "  Method:   docker exec (siteguard-clickhouse)"
    docker exec -i siteguard-clickhouse \
        clickhouse-client \
        --host "$CH_HOST" --port "$CH_PORT" \
        --user "$CH_USER" ${CH_PASS:+--password "$CH_PASS"} \
        --multiquery \
        < "$SCHEMA_FILE"
elif command -v clickhouse-client >/dev/null 2>&1; then
    echo "  Method:   local clickhouse-client"
    clickhouse-client \
        --host "$CH_HOST" --port "$CH_PORT" \
        --user "$CH_USER" ${CH_PASS:+--password "$CH_PASS"} \
        --multiquery \
        < "$SCHEMA_FILE"
else
    echo "[ERROR] neither docker container 'siteguard-clickhouse' nor local clickhouse-client found" >&2
    echo "  Hint: docker compose -f deploy/compose/docker-compose.yml up -d clickhouse" >&2
    exit 1
fi

echo ""
echo "✅ Schema applied. Listing tables in database 'siteguard':"
if docker ps --format '{{.Names}}' | grep -q siteguard-clickhouse; then
    docker exec siteguard-clickhouse clickhouse-client \
        --host "$CH_HOST" --port "$CH_PORT" \
        --user "$CH_USER" ${CH_PASS:+--password "$CH_PASS"} \
        --query "SHOW TABLES FROM siteguard"
fi
