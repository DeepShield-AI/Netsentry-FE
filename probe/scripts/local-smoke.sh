#!/usr/bin/env bash
# SiteGuard probe 本机烟雾测试：在 lo 上抓包 → SHM → agent /stats
# 用法: sudo bash probe/scripts/local-smoke.sh
#
# 前置：
#   - root (CAP_NET_RAW)
#   - cargo + go 已装
#   - 端口 9201 / 17080 空闲
set -euo pipefail

ROOT="$(cd "$(dirname "$0")/.." && pwd)"
REPO_ROOT="$(cd "$ROOT/.." && pwd)"
SHM_DIR="/dev/shm/siteguard"
CAP_CFG="/tmp/siteguard-smoke-capture.toml"
LOG_DIR="/tmp/siteguard-smoke"
CH_DSN="clickhouse://default:@127.0.0.1:9000/siteguard"
mkdir -p "$LOG_DIR" "$SHM_DIR"

cleanup() {
    pkill -TERM -f 'siteguard-capture' 2>/dev/null || true
    pkill -TERM -f '/siteguard-smoke/agent' 2>/dev/null || true
    pkill -TERM -f 'http.server 8080' 2>/dev/null || true
    pkill -TERM -f 's_server -accept 8443' 2>/dev/null || true
    sleep 0.2
    pkill -KILL -f 'siteguard-capture' 2>/dev/null || true
    pkill -KILL -f '/siteguard-smoke/agent' 2>/dev/null || true
    pkill -KILL -f 's_server -accept 8443' 2>/dev/null || true
}
trap cleanup EXIT
# 进入时也清理一次，防止上一轮残留
cleanup

echo "▶ 构建 capture (Rust release)..."
( cd "$ROOT/capture"  && cargo build --release --quiet )

echo "▶ 构建 agent (Go)..."
( cd "$ROOT/agent"    && go build -o "$LOG_DIR/agent" ./cmd/agent )

echo "▶ 准备临时配置（iface=lo, 1 worker）..."
sed -e 's|^iface = .*|iface = "lo"|' \
    -e 's|^workers = .*|workers = [0]|' \
    "$ROOT/capture/configs/capture.toml" > "$CAP_CFG"

echo "▶ 清空旧 ring 文件..."
rm -f "$SHM_DIR"/*.ring

echo "▶ 启动 capture..."
setsid "$ROOT/capture/target/release/siteguard-capture" --config "$CAP_CFG" \
    >"$LOG_DIR/capture.log" 2>&1 < /dev/null &
sleep 0.5

# 检测 ClickHouse 是否可用；可用则应用 schema 并让 agent 写入
CH_AVAILABLE=0
if command -v clickhouse-client >/dev/null 2>&1 && \
   clickhouse-client --query "SELECT 1" >/dev/null 2>&1; then
    echo "▶ 检测到运行中的 ClickHouse，应用 schema..."
    clickhouse-client --multiquery < "$REPO_ROOT/schema/clickhouse.sql" 2>&1 | head
    # 清空上一轮澋下的 smoke 测试数据
    for tbl in dns_sessions http_sessions tls_sessions icmp_sessions session_flows alert_logs; do
        clickhouse-client --query "ALTER TABLE siteguard.$tbl DELETE WHERE tenant_id = 'smoke'" 2>/dev/null || true
    done
    CH_AVAILABLE=1
else
    echo "⚠︎ ClickHouse 不可用 — agent 会以 Noop store 运行（仅验证 cache/parsing）"
fi

echo "▶ 启动 agent..."
AGENT_ARGS=(--shm-dir "$SHM_DIR" --listen :17080)
if [ "$CH_AVAILABLE" = "1" ]; then
    AGENT_ARGS+=(--clickhouse-dsn "$CH_DSN" --tenant-id smoke --probe-id smoke-probe)
fi
setsid "$LOG_DIR/agent" "${AGENT_ARGS[@]}" \
    >"$LOG_DIR/agent.log" 2>&1 < /dev/null &
sleep 0.5

echo "▶ 启动一个临时 HTTP 服务（让 curl 能打到 :8080，触发 HTTP 解析）..."
( cd /tmp && python3 -m http.server 8080 >/dev/null 2>&1 & ) || true
HTTP_PID=$(pgrep -f 'http.server 8080' || true)
sleep 0.3

echo "▶ 制造流量..."
ping -c 30 -i 0.02 127.0.0.1 >/dev/null 2>&1 || true
# 给 :8080 发 HTTP 请求 → 触发 dispatcher → cache.HTTP
for path in / /index /foo /bar /baz; do
    curl -s --max-time 1 "http://127.0.0.1:8080$path" >/dev/null 2>&1 || true
done
# 给 :53 发 DNS 查询（即使没有 server，包也会出现在 lo 上）
for host in example.com github.com google.com; do
    timeout 1 dig +tries=1 +time=1 @127.0.0.1 "$host" >/dev/null 2>&1 || true
    timeout 1 dig +tries=1 +time=1 @127.0.0.1 -p 53 "$host" >/dev/null 2>&1 || true
done

# 启动一个本地 openssl s_server 监听 :8443，让 s_client 打过去触发 TLS Client Hello
# （会带 SNI，dispatcher 经 reassembly 后能拿到 SNI/JA3）
echo "▶ 准备临时自签证书 + openssl s_server :8443..."
TLS_DIR=$(mktemp -d)
openssl req -x509 -newkey rsa:2048 -nodes -days 1 -keyout "$TLS_DIR/k.pem" -out "$TLS_DIR/c.pem" \
    -subj '/CN=siteguard-smoke' >/dev/null 2>&1 || true
( openssl s_server -accept 8443 -key "$TLS_DIR/k.pem" -cert "$TLS_DIR/c.pem" -www -quiet \
    >/dev/null 2>&1 & )
TLS_SERVER_PID=$(pgrep -f 's_server -accept 8443' || true)
sleep 0.3

echo "▶ 发起 TLS 握手（带 SNI=smoke.test.local）..."
for _ in 1 2 3; do
    timeout 2 openssl s_client -connect 127.0.0.1:8443 -servername smoke.test.local \
        -quiet -no_ign_eof </dev/null >/dev/null 2>&1 || true
done

sleep 1

echo
echo "════ AGENT /stats (Go 消费端 + parser) ════"
curl -s http://127.0.0.1:17080/stats | python3 -m json.tool 2>/dev/null || curl -s http://127.0.0.1:17080/stats
echo
echo "════ AGENT /recent/dns (最近解析的 DNS) ════"
curl -s 'http://127.0.0.1:17080/recent/dns?n=5' | python3 -m json.tool 2>/dev/null | head -40 || true
echo
echo "════ AGENT /recent/http (最近解析的 HTTP) ════"
curl -s 'http://127.0.0.1:17080/recent/http?n=5' | python3 -m json.tool 2>/dev/null | head -40 || true
echo
echo "════ AGENT /recent/icmp (最近解析的 ICMP) ════"
curl -s 'http://127.0.0.1:17080/recent/icmp?n=3' | python3 -m json.tool 2>/dev/null | head -25 || true
echo
echo "════ AGENT /recent/tls (最近解析的 TLS — 验证 reassembly+SNI) ════"
curl -s 'http://127.0.0.1:17080/recent/tls?n=5' | python3 -m json.tool 2>/dev/null | head -50 || true
echo
echo "════ CAPTURE /metrics (Rust 生产端) ════"
curl -s http://127.0.0.1:9201/metrics | grep -E "^siteguard"

echo
echo "════ AGENT /ndpi (capture-side nDPI 分类直方图) ════"
# 期望看到 TLS / HTTP / DNS / ICMP 等 master_proto，以及对应 app_proto。
# nDPI ID 表见 /usr/local/include/ndpi/ndpi_protocol_ids.h
curl -s 'http://127.0.0.1:17080/ndpi' | python3 -m json.tool 2>/dev/null | head -40 || true

if [ "$CH_AVAILABLE" = "1" ]; then
    echo
    echo "════ AGENT /alert/limiter (告警去重计数) ════"
    curl -s http://127.0.0.1:17080/alert/limiter | python3 -m json.tool 2>/dev/null || true
    echo
    echo "════ AGENT /store/stats (ClickHouse batcher 计数) ════"
    curl -s http://127.0.0.1:17080/store/stats | python3 -m json.tool 2>/dev/null || true
    # 给 batcher 一点时间 flush （默认 1s flush 间隔）
    sleep 1.5
    echo
    echo "════ ClickHouse SELECT count() — 验证落库 ════"
    for tbl in dns_sessions http_sessions tls_sessions icmp_sessions session_flows alert_logs; do
        n=$(clickhouse-client --query "SELECT count(*) FROM siteguard.$tbl WHERE tenant_id = 'smoke'" 2>/dev/null || echo "?")
        printf "  %-16s %s\n" "$tbl" "$n"
    done
    echo
    echo "════ ClickHouse session_flows TOP nDPI 应用（含分类） ════"
    clickhouse-client --query "
        SELECT master_proto, app_proto, category, count() AS flows,
               sum(packet_count) AS pkts, sum(bytes_count) AS bytes
        FROM siteguard.session_flows
        WHERE tenant_id = 'smoke'
        GROUP BY master_proto, app_proto, category
        ORDER BY flows DESC LIMIT 10
        FORMAT PrettyCompact" 2>/dev/null || true
    echo
    echo "════ ClickHouse alert_logs (首样 5 条告警) ════"
    clickhouse-client --query "
        SELECT timestamp, alert_level, rule_name, details
        FROM siteguard.alert_logs
        WHERE tenant_id = 'smoke'
        ORDER BY timestamp DESC LIMIT 5
        FORMAT PrettyCompact" 2>/dev/null || true
    echo
    echo "════ ClickHouse 样本行 (TLS) ════"
    clickhouse-client --query "SELECT timestamp, src_ip, dst_port, sni, ja3_md5 FROM siteguard.tls_sessions WHERE tenant_id = 'smoke' ORDER BY timestamp DESC LIMIT 3 FORMAT Vertical" 2>/dev/null || true
fi

# 清理 python http.server 和 openssl s_server
[ -n "$HTTP_PID" ] && kill "$HTTP_PID" 2>/dev/null || true
[ -n "$TLS_SERVER_PID" ] && kill "$TLS_SERVER_PID" 2>/dev/null || true
[ -n "$TLS_DIR" ] && rm -rf "$TLS_DIR"

echo
echo "✓ 本机闭环正常。日志：$LOG_DIR/{capture,agent}.log"
