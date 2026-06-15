#!/usr/bin/env bash
# SiteGuard — 系统唯一启动脚本
#
# 读取系统配置文件中的所有参数，编译并启动整套探针（capture + agent + dashboard），
# 一直运行到 Ctrl-C / SIGTERM。
#
# 参数全部来自现有系统配置（单一事实来源）：
#   - 抓包网卡 / SHM 目录       ← probe/capture/configs/capture.toml
#   - 监听地址 / ClickHouse 连接 ← probe/agent/configs/agent.yaml
#
# 命令行只用于临时覆盖：
#   sudo bash start.sh                       # 全部读配置
#   sudo bash start.sh --iface ens33         # 临时覆盖网卡
#   sudo bash start.sh --listen :8080        # 临时覆盖监听地址
#   sudo bash start.sh --no-clickhouse       # 强制不持久化（用 Noop store）
#   CAPTURE_CONF=... AGENT_CONF=... sudo -E bash start.sh   # 指定其它配置文件
#
# 前置:
#   - root（CAP_NET_RAW + CAP_NET_ADMIN）
#   - 配置里的网卡存在并 UP
#   - ClickHouse 不可用时自动降级到 Noop store

set -euo pipefail

# Ensure toolchains are in PATH (needed when running under systemd).
export HOME="${HOME:-/root}"
for _p in /usr/local/go/bin "$HOME/.cargo/bin" "$HOME/go/bin"; do
    [ -d "$_p" ] && case ":$PATH:" in *":$_p:"*) ;; *) export PATH="$_p:$PATH" ;; esac
done

SCRIPT_DIR="$(cd "$(dirname "$0")" && pwd)"
REPO_ROOT="$SCRIPT_DIR"
PROBE_DIR="$REPO_ROOT/probe"

# 配置文件位置（可用环境变量覆盖）
CAPTURE_CONF="${CAPTURE_CONF:-$PROBE_DIR/capture/configs/capture.toml}"
AGENT_CONF="${AGENT_CONF:-$PROBE_DIR/agent/configs/agent.yaml}"

# ─── 配置读取小工具 ─────────────────────────────────────────────────────
# 取 TOML 标量：key = "value" / key = value
_toml_get() {  # <file> <key>
    local v
    v="$(grep -E "^[[:space:]]*$2[[:space:]]*=" "$1" 2>/dev/null | head -1)" || true
    v="${v#*=}"
    printf '%s' "$v" | sed -E 's/^[[:space:]]*//; s/[[:space:]]*$//; s/^"//; s/"$//'
}
# 取 YAML 标量：按完整缩进正则定位，取第一个冒号后的值
_yaml_get() {  # <file> <anchored-regex>
    local v
    v="$(grep -E "$2" "$1" 2>/dev/null | head -1)" || true
    v="${v#*:}"
    printf '%s' "$v" | sed -E 's/^[[:space:]]*//; s/[[:space:]]*$//; s/^"//; s/"$//'
}

# ─── 1. 从配置文件读取所有系统参数 ──────────────────────────────────────
if [ ! -f "$CAPTURE_CONF" ]; then echo "ERR: capture 配置不存在: $CAPTURE_CONF" >&2; exit 1; fi
if [ ! -f "$AGENT_CONF" ];   then echo "ERR: agent 配置不存在: $AGENT_CONF" >&2; exit 1; fi

echo "▶ 读取系统配置:"
echo "    capture: $CAPTURE_CONF"
echo "    agent:   $AGENT_CONF"

IFACE="$(_toml_get "$CAPTURE_CONF" iface)"
SHM_DIR="$(_toml_get "$CAPTURE_CONF" shm_dir)"
# 全流量存储（capture.toml [storage]）：落盘目录与开关。agent 读取该目录
# 提供 /pcap/* 状态与按 IP 提取下载。
PCAP_DIR="$(_toml_get "$CAPTURE_CONF" dir)"
STORAGE_ENABLED="$(_toml_get "$CAPTURE_CONF" enabled)"
LISTEN="$(_yaml_get "$AGENT_CONF" '^  listen:')"
CH_ENDPOINT="$(_yaml_get "$AGENT_CONF" '^    endpoint:')"
CH_DB="$(_yaml_get "$AGENT_CONF" '^    database:')"
CH_USER="$(_yaml_get "$AGENT_CONF" '^    username:')"
CH_PASS="$(_yaml_get "$AGENT_CONF" '^    password:')"
L2_FRAMES="$(_yaml_get "$AGENT_CONF" '^  l2_frames:')"   # store.l2_frames

# 兜底默认值（配置缺失时）
IFACE="${IFACE:-eth0}"
SHM_DIR="${SHM_DIR:-/dev/shm/siteguard}"
PCAP_DIR="${PCAP_DIR:-/var/lib/siteguard/pcap}"
STORAGE_ENABLED="${STORAGE_ENABLED:-false}"
LISTEN="${LISTEN:-:7080}"
CH_DB="${CH_DB:-siteguard}"
CH_USER="${CH_USER:-default}"
L2_FRAMES="${L2_FRAMES:-true}"   # 默认持久化链路层帧

# 由 agent.yaml 的 store.clickhouse.* 组装 DSN（tcp://host:port → clickhouse://user:pass@host:port/db）
USE_CH=1
if [ -n "$CH_ENDPOINT" ]; then
    CH_HOSTPORT="${CH_ENDPOINT#*://}"
    CH_DSN="clickhouse://${CH_USER}:${CH_PASS}@${CH_HOSTPORT}/${CH_DB}"
else
    USE_CH=0
    CH_DSN=""
fi

# ─── 2. 命令行临时覆盖 ──────────────────────────────────────────────────
while [ $# -gt 0 ]; do
    case "$1" in
        --listen)        LISTEN="$2"; shift 2 ;;
        --listen=*)      LISTEN="${1#*=}"; shift ;;
        --iface)         IFACE="$2"; shift 2 ;;
        --iface=*)       IFACE="${1#*=}"; shift ;;
        --no-clickhouse) USE_CH=0; shift ;;
        -h|--help)       sed -n '2,27p' "$0"; exit 0 ;;
        *)               echo "unknown arg: $1" >&2; exit 2 ;;
    esac
done

echo "▶ 生效参数: IFACE=$IFACE LISTEN=$LISTEN USE_CH=$USE_CH SHM_DIR=$SHM_DIR"
[ "$USE_CH" = "1" ] && echo "    CH_DSN=$CH_DSN"

if [ "$EUID" -ne 0 ]; then
    echo "ERR: 需要 root（或 CAP_NET_RAW + CAP_NET_ADMIN）" >&2
    exit 1
fi

CAP_CFG="/tmp/siteguard-capture.toml"
# 运维日志统一放到仓库内的 log/ 文件夹（capture.log / agent.log 等）。
# 可用 LOG_DIR=... 覆盖（如指向 /var/log/siteguard）。
LOG_DIR="${LOG_DIR:-$REPO_ROOT/log}"
# 运行期产物（编译出的 agent 二进制）单独放 .run/，不污染 log/。
RUN_DIR="${RUN_DIR:-$REPO_ROOT/.run}"
DIST_DIR="$PROBE_DIR/dashboard/dist"

mkdir -p "$LOG_DIR" "$RUN_DIR" "$SHM_DIR"

# 全流量存储目录（持久磁盘）。仅在 capture.toml 开启时预创建。
if [ "$STORAGE_ENABLED" = "true" ]; then
    mkdir -p "$PCAP_DIR" || echo "WARN: 无法创建全流量存储目录 $PCAP_DIR"
    echo "▶ 全流量存储已开启 → $PCAP_DIR"
fi

# ─── 进程清理 ──────────────────────────────────────────────────────────
CAPTURE_PID=""
AGENT_PID=""
WATCHDOG_PID=""
cleanup() {
    echo
    echo "▶ 停止 ..."
    [ -n "$CAPTURE_PID"  ] && kill -TERM "$CAPTURE_PID"  2>/dev/null || true
    [ -n "$AGENT_PID"    ] && kill -TERM "$AGENT_PID"    2>/dev/null || true
    [ -n "$WATCHDOG_PID" ] && kill -TERM "$WATCHDOG_PID" 2>/dev/null || true
    sleep 0.5
    [ -n "$CAPTURE_PID"  ] && kill -KILL "$CAPTURE_PID"  2>/dev/null || true
    [ -n "$AGENT_PID"    ] && kill -KILL "$AGENT_PID"    2>/dev/null || true
    [ -n "$WATCHDOG_PID" ] && kill -KILL "$WATCHDOG_PID" 2>/dev/null || true
    echo "✓ 已退出。日志：$LOG_DIR/{capture,agent,watchdog}.log"
}
trap cleanup EXIT INT TERM

# 入场前清掉残留，避免端口/SHM 占用
pkill -f 'siteguard-capture' 2>/dev/null || true
pkill -f 'siteguard-agent'   2>/dev/null || true   # 进程名形式
pkill -f 'siteguard/agent'   2>/dev/null || true   # 路径形式（本脚本构建产物）
pkill -f 'siteguard/watchdog' 2>/dev/null || true
sleep 0.3

# 强制释放监听端口（防止旧实例仍占用 → bind: address already in use）
_PORT="${LISTEN##*:}"
if [ -n "$_PORT" ]; then
    if command -v fuser >/dev/null 2>&1; then
        fuser -k "${_PORT}/tcp" 2>/dev/null || true
    else
        _hold="$(ss -ltnpH "sport = :${_PORT}" 2>/dev/null | grep -oE 'pid=[0-9]+' | head -1 | cut -d= -f2)"
        [ -n "$_hold" ] && kill -KILL "$_hold" 2>/dev/null || true
    fi
    sleep 0.3
fi

# ─── 构建 ──────────────────────────────────────────────────────────────
echo "▶ 构建 capture (Rust release, ndpi)..."
( cd "$PROBE_DIR/capture" && cargo build --release --features ndpi --quiet )

# 解析 Go 工具链：sudo 的 secure_path 常指向过旧的 /usr/bin/go，
# 这里优先用标准安装位置 /usr/local/go/bin/go，再回退到 PATH。
GO_BIN=""
for _cand in /usr/local/go/bin/go "$(command -v go 2>/dev/null || true)" /snap/bin/go; do
    [ -n "$_cand" ] && [ -x "$_cand" ] || continue
    GO_BIN="$_cand"; break
done
if [ -z "$GO_BIN" ]; then
    echo "ERR: 未找到 go 工具链（go.work 需要 go >= 1.24.1）" >&2
    exit 1
fi
echo "▶ 构建 agent (Go) — 使用 $GO_BIN ($("$GO_BIN" version 2>/dev/null | awk '{print $3}'))..."
( cd "$PROBE_DIR/agent" && "$GO_BIN" build -o "$RUN_DIR/agent" ./cmd/agent )

echo "▶ 构建 watchdog (Go)..."
( cd "$PROBE_DIR/watchdog" && "$GO_BIN" build -o "$RUN_DIR/watchdog" ./cmd/watchdog )

# ─── dashboard ─────────────────────────────────────────────────────────
if [ ! -d "$DIST_DIR" ] || [ -z "$(ls "$DIST_DIR" 2>/dev/null)" ]; then
    echo "▶ 构建 dashboard (npm run build)..."
    if ! command -v npm >/dev/null 2>&1; then
        echo "WARN: npm 未安装，dashboard 无法构建；agent 仍可启动但 /ui/ 会 404"
        DIST_DIR=""
    else
        ( cd "$PROBE_DIR/dashboard" && \
          { [ -d node_modules ] || npm install --no-audit --no-fund --loglevel=error; } && \
          npm run build )
    fi
else
    echo "▶ 复用已有 dashboard build: $DIST_DIR"
fi

# ─── ClickHouse schema ─────────────────────────────────────────────────
CH_AVAILABLE=0
if [ "$USE_CH" = "1" ] && command -v clickhouse-client >/dev/null 2>&1 && \
   clickhouse-client --query "SELECT 1" >/dev/null 2>&1; then
    echo "▶ 应用 ClickHouse schema..."
    clickhouse-client --multiquery < "$REPO_ROOT/schema/clickhouse.sql" 2>&1 | head -5 || true
    CH_AVAILABLE=1
else
    echo "▶ ClickHouse 不可用或被禁用 — agent 用 Noop store 跑（仍能看实时数据）"
fi

# ─── capture 配置（用生效的 iface 覆盖配置副本） ────────────────────────
echo "▶ 准备 capture 配置 (iface=$IFACE)..."
sed -e "s|^iface = .*|iface = \"$IFACE\"|" "$CAPTURE_CONF" > "$CAP_CFG"

# 清空旧 SHM
rm -f "$SHM_DIR"/*.ring

# ─── 启动 capture ──────────────────────────────────────────────────────
echo "▶ 启动 capture on $IFACE ..."
setsid "$PROBE_DIR/capture/target/release/siteguard-capture" --config "$CAP_CFG" \
    >"$LOG_DIR/capture.log" 2>&1 < /dev/null &
CAPTURE_PID=$!
sleep 1
if ! kill -0 "$CAPTURE_PID" 2>/dev/null; then
    echo "ERR: capture 启动失败 — 看日志：$LOG_DIR/capture.log"
    tail -20 "$LOG_DIR/capture.log"
    exit 1
fi

# ─── 启动 agent ────────────────────────────────────────────────────────
# agent 直接读取 agent.yaml 获取全部超参数（缓存大小 / 批量写入 / 行数保留 /
# tenant / probe / clickhouse 端点等）。这里仅传少量运行期覆盖项：
#   --config   配置文件路径（超参数单一来源）
#   --listen   监听地址（与下方打印的访问地址保持一致，可被命令行覆盖）
#   --shm-dir  capture 实际写出的 SHM 目录（以 capture.toml 为准）
#   --iface    抓包网卡名（用于判定链路介质：以太网/Wi-Fi/蜂窝）
#   --pcap-dir 全流量存储目录（capture.toml [storage].dir，用于 /pcap/* 提取下载）
#   --no-clickhouse  当本机 ClickHouse 不可用时强制走 Noop（仅实时视图）
AGENT_ARGS=(--config "$AGENT_CONF" --listen "$LISTEN" --shm-dir "$SHM_DIR" --iface "$IFACE" --pcap-dir "$PCAP_DIR")
if [ "$CH_AVAILABLE" != "1" ]; then
    AGENT_ARGS+=(--no-clickhouse)
fi
if [ -n "$DIST_DIR" ]; then
    AGENT_ARGS+=(--ui-dir "$DIST_DIR")
fi

echo "▶ 启动 agent ${AGENT_ARGS[*]}"
"$RUN_DIR/agent" "${AGENT_ARGS[@]}" >"$LOG_DIR/agent.log" 2>&1 &
AGENT_PID=$!
sleep 1
if ! kill -0 "$AGENT_PID" 2>/dev/null; then
    echo "ERR: agent 启动失败 — 看日志：$LOG_DIR/agent.log"
    tail -20 "$LOG_DIR/agent.log"
    exit 1
fi

# ─── 启动 watchdog ─────────────────────────────────────────────────────
WATCHDOG_CONF="${PROBE_DIR}/watchdog/configs/watchdog.yaml"
echo "▶ 启动 watchdog --config $WATCHDOG_CONF --listen :7090"
"$RUN_DIR/watchdog" --config "$WATCHDOG_CONF" --listen :7090 >"$LOG_DIR/watchdog.log" 2>&1 &
WATCHDOG_PID=$!
sleep 1
if ! kill -0 "$WATCHDOG_PID" 2>/dev/null; then
    echo "WARN: watchdog 启动失败（非致命），agent/capture 仍正常运行"
    WATCHDOG_PID=""
fi

# ─── 打印访问地址 ──────────────────────────────────────────────────────
PORT="${LISTEN##*:}"
LAN_IP="$(ip -4 -o addr show dev "$IFACE" 2>/dev/null | awk '{print $4}' | cut -d/ -f1 | head -1)"
echo
echo "═══════════════════════════════════════════════════════════════════"
echo "  ✓ SiteGuard RUNNING on $IFACE"
echo "═══════════════════════════════════════════════════════════════════"
echo
echo "  Dashboard:  http://127.0.0.1:$PORT/ui/"
[ -n "$LAN_IP" ] && echo "              http://$LAN_IP:$PORT/ui/"
echo
echo "  API:        http://127.0.0.1:$PORT/stats"
echo "              http://127.0.0.1:$PORT/recent/dns?n=20"
echo "              http://127.0.0.1:$PORT/recent/alerts?n=50"
echo "              http://127.0.0.1:$PORT/ndpi/named"
echo "              http://127.0.0.1:$PORT/alert/limiter"
echo
echo "  Watchdog:   http://127.0.0.1:7090/status"
echo
echo "  Logs:       tail -f $LOG_DIR/{capture,agent,watchdog}.log"
echo
echo "  PIDs:       capture=$CAPTURE_PID  agent=$AGENT_PID  watchdog=${WATCHDOG_PID:-N/A}"
echo
echo "  Press Ctrl-C to stop."
echo "═══════════════════════════════════════════════════════════════════"

# ─── 监督主循环 ─────────────────────────────────────────────────────────
RESTART_SENTINEL="/tmp/siteguard-restart"
while true; do
    DEAD=""
    if ! kill -0 "$CAPTURE_PID" 2>/dev/null; then DEAD="capture"; fi
    if ! kill -0 "$AGENT_PID"   2>/dev/null; then DEAD="${DEAD:+$DEAD+}agent"; fi

    if [ -n "$DEAD" ]; then
        # ── 检查是否为配置下发触发的正常重启 ──
        if [ -f "$RESTART_SENTINEL" ]; then
            RESTART_ARGS="$(cat "$RESTART_SENTINEL" 2>/dev/null)"
            rm -f "$RESTART_SENTINEL"
            echo
            echo "▶ 配置变更触发重启 ($DEAD exited; args: $RESTART_ARGS)"
            # 确保两个子进程都停掉
            kill -TERM "$CAPTURE_PID" 2>/dev/null || true
            kill -TERM "$AGENT_PID"   2>/dev/null || true
            [ -n "$WATCHDOG_PID" ] && kill -TERM "$WATCHDOG_PID" 2>/dev/null || true
            sleep 0.5
            kill -KILL "$CAPTURE_PID" 2>/dev/null || true
            kill -KILL "$AGENT_PID"   2>/dev/null || true
            [ -n "$WATCHDOG_PID" ] && kill -KILL "$WATCHDOG_PID" 2>/dev/null || true
            # 清理 trap 防止 EXIT 再跑 cleanup
            trap - EXIT
            # 用新参数重新执行自身（in-place 重启，单实例）
            echo "▶ 重新启动: $0 $RESTART_ARGS"
            exec bash "$0" $RESTART_ARGS
        fi

        # ── 非预期退出 → 报错 ──
        if [[ "$DEAD" == *capture* ]]; then
            echo "ERR: capture 退出！看日志："
            tail -20 "$LOG_DIR/capture.log"
        fi
        if [[ "$DEAD" == *agent* ]]; then
            echo "ERR: agent 退出！看日志："
            tail -20 "$LOG_DIR/agent.log"
        fi
        exit 1
    fi
    sleep 2
done
