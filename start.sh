#!/usr/bin/env bash
# ═══════════════════════════════════════════════════════════════════
#  NetSentry 网络智能哨兵 — 系统唯一启动脚本
#  NetSentry Network Security Probe — Master Launch Script
# ═══════════════════════════════════════════════════════════════════
#
#  功能概述:
#    读取统一配置文件 config/config.yaml（Single Source of Truth），
#    编译并启动整套探针系统：
#
#    ┌─────────────────────────────────────────────────────────────┐
#    │ 组件         │ 语言   │ 职责                               │
#    ├─────────────────────────────────────────────────────────────┤
#    │ capture      │ Rust   │ 高性能抓包 (AF_PACKET/XDP/PCAP)    │
#    │ agent        │ Go     │ L7 解析 + 告警 + API + AI 分析     │
#    │ watchdog     │ Go     │ 进程守护 + 健康检查 + 自动重启     │
#    │ dashboard    │ Vue 3  │ Web 管理界面                       │
#    └─────────────────────────────────────────────────────────────┘
#
#    集成引擎：
#      - nDPI           深度协议识别 (300+ 协议)
#      - Suricata       IDS 签名检测 (ET Open / 自定义规则)
#      - Zeek           离线深度协议分析
#      - FlowFeat       ML 流特征提取
#
#    协议审计：DNS / HTTP / TLS / ICMP / SSH / Syslog / NetBIOS
#    智能分析：因果链推理 R1-R8 / 异常检测 / 威胁情报 / AI 对话
#
# ─── 用法 ───────────────────────────────────────────────────────
#
#   sudo bash start.sh                        # 使用默认配置启动
#   sudo bash start.sh --iface ens33          # 临时覆盖抓包网卡
#   sudo bash start.sh --listen :8080         # 临时覆盖 API 端口
#   sudo bash start.sh --no-clickhouse        # 不使用 ClickHouse 持久化
#   sudo bash start.sh --auto-tune            # 自动检测硬件并优化配置
#   sudo bash start.sh -h                     # 显示帮助信息
#
#   # 指定自定义配置文件:
#   CONFIG=/path/to/custom.yaml sudo -E bash start.sh
#
# ─── 命令行参数 ─────────────────────────────────────────────────
#
#   --iface <name>       覆盖抓包网卡（不修改配置文件）
#   --listen <addr>      覆盖 API 监听地址，格式: [IP]:端口
#   --no-clickhouse      禁用 ClickHouse，agent 降级到 Noop store
#   --auto-tune          执行硬件自动调优后重新加载配置
#   -h, --help           显示帮助信息
#
# ─── 前置条件 ───────────────────────────────────────────────────
#
#   1. root 权限（需要 CAP_NET_RAW + CAP_NET_ADMIN）
#   2. 配置文件中指定的网卡存在并处于 UP 状态
#   3. ClickHouse 不可用时自动降级到 Noop store（仅实时数据）
#   4. 工具链: Go >= 1.24, Rust (stable), Node.js >= 18
#      → 使用 install.sh 一键安装所有依赖
#
# ─── 文件结构 ───────────────────────────────────────────────────
#
#   config/config.yaml        统一配置文件（所有参数集中管理）
#   .run/agent                编译产物 — agent 二进制
#   .run/watchdog             编译产物 — watchdog 二进制
#   probe/capture/target/     编译产物 — capture 二进制
#   probe/dashboard/dist/     编译产物 — 前端静态文件
#   log/<date>/               按天归档的运行日志
#   /tmp/netsentry-capture.toml  运行时生成的 capture 配置
#   /tmp/netsentry-restart    配置变更重启哨兵文件
#
# ═══════════════════════════════════════════════════════════════════

set -euo pipefail

# Ensure toolchains are in PATH (needed when running under systemd).
export HOME="${HOME:-/root}"
for _p in /usr/local/go/bin "$HOME/.cargo/bin" "$HOME/go/bin"; do
    [ -d "$_p" ] && case ":$PATH:" in *":$_p:"*) ;; *) export PATH="$_p:$PATH" ;; esac
done

SCRIPT_DIR="$(cd "$(dirname "$0")" && pwd)"
REPO_ROOT="$SCRIPT_DIR"
PROBE_DIR="$REPO_ROOT/probe"

# ─── 统一配置文件 ─────────────────────────────────────────────────────────
# 配置文件路径优先级:
#   1. 环境变量 CONFIG=<path>  (最高优先级)
#   2. 默认路径 config/config.yaml
# 所有参数含义详见 config/config.yaml 中的注释
CONFIG="${CONFIG:-$REPO_ROOT/config/config.yaml}"
if [ ! -f "$CONFIG" ]; then
    echo "ERR: 配置文件不存在: $CONFIG" >&2
    exit 1
fi

echo "▶ 读取统一配置: $CONFIG"

# ─── YAML 读取工具 ────────────────────────────────────────────────────────
# 纯 bash/awk 实现的 YAML 解析器，无需安装 yq 等外部工具
# _yaml_get:         通过正则匹配取值（简单场景）
# _yaml_section_get: 指定 section + key 精确取值（避免跨 section 重名冲突）
_yaml_get() {  # <file> <anchored-regex>
    local v
    v="$(grep -E "$2" "$1" 2>/dev/null | head -1)" || true
    v="${v#*:}"
    printf '%s' "$v" | sed -E "s/^[[:space:]]*//; s/[[:space:]]*$//; s/^[\"']//; s/[\"']$//"
}

# 读取指定 section 下的 key (避免 enabled/dir 等重名 key 跨 section 误匹配)
_yaml_section_get() {  # <file> <section> <key>
    local file="$1" section="$2" key="$3"
    awk -v sec="$section" -v k="$key" '
        /^[a-zA-Z]/ { in_sec = ($0 ~ "^"sec":")} 
        in_sec && $0 ~ "^[[:space:]]+"k":" {
            sub(/^[^:]*:/, ""); gsub(/^[[:space:]]+|[[:space:]]+$/, ""); gsub(/^["'"'"']/,""); gsub(/["'"'"']$/,""); print; exit
        }
    ' "$file"
}

# ─── 1. 从统一配置读取所有参数 ────────────────────────────────────────────
# 以下变量名与 config.yaml 中的字段一一对应
# 参数含义及可选值详见 config/config.yaml 中的注释
IFACE="$(_yaml_section_get "$CONFIG" network iface)"
LISTEN="$(_yaml_section_get "$CONFIG" network agent_listen)"
WATCHDOG_LISTEN="$(_yaml_section_get "$CONFIG" network watchdog_listen)"
SHM_DIR="$(_yaml_section_get "$CONFIG" ipc shm_dir)"
PCAP_DIR="$(_yaml_section_get "$CONFIG" pcap dir)"
PCAP_ENABLED="$(_yaml_section_get "$CONFIG" pcap enabled)"
CH_ENDPOINT="$(_yaml_section_get "$CONFIG" clickhouse endpoint)"
CH_DB="$(_yaml_section_get "$CONFIG" clickhouse database)"
CH_USER="$(_yaml_section_get "$CONFIG" clickhouse username)"
CH_PASS="$(_yaml_section_get "$CONFIG" clickhouse password)"
LOG_DIR="$(_yaml_section_get "$CONFIG" global log_dir)"
LOG_LEVEL="$(_yaml_section_get "$CONFIG" global log_level)"
TENANT_ID="$(_yaml_section_get "$CONFIG" global tenant_id)"
CAPTURE_BIN="$(_yaml_section_get "$CONFIG" capture bin_path)"

# 兜底默认值
IFACE="${IFACE:-eth0}"
LISTEN="${LISTEN:-:7080}"
WATCHDOG_LISTEN="${WATCHDOG_LISTEN:-:7090}"
SHM_DIR="${SHM_DIR:-/dev/shm/netsentry}"
PCAP_DIR="${PCAP_DIR:-/var/lib/netsentry/pcap}"
PCAP_ENABLED="${PCAP_ENABLED:-true}"
CH_DB="${CH_DB:-netsentry}"
CH_USER="${CH_USER:-default}"
LOG_DIR="${LOG_DIR:-$REPO_ROOT/log}"

# ─── 相对路径解析: 非 / 开头的路径自动拼接项目根目录 ───────────────────
[[ "$LOG_DIR" != /* ]] && LOG_DIR="$REPO_ROOT/$LOG_DIR"
[[ -n "$CAPTURE_BIN" && "$CAPTURE_BIN" != /* ]] && CAPTURE_BIN="$REPO_ROOT/$CAPTURE_BIN"
LOG_LEVEL="${LOG_LEVEL:-info}"
TENANT_ID="${TENANT_ID:-default}"

# 组装 DSN
USE_CH=1
if [ -n "$CH_ENDPOINT" ]; then
    CH_HOSTPORT="${CH_ENDPOINT#*://}"
    CH_DSN="clickhouse://${CH_USER}:${CH_PASS}@${CH_HOSTPORT}/${CH_DB}"
else
    USE_CH=0
    CH_DSN=""
fi

# ─── 2. 命令行临时覆盖 ──────────────────────────────────────────────────
# 命令行参数仅影响本次运行，不修改配置文件
# 优先级: 命令行 > config.yaml > 内置默认值
while [ $# -gt 0 ]; do
    case "$1" in
        --listen)        LISTEN="$2"; shift 2 ;;
        --listen=*)      LISTEN="${1#*=}"; shift ;;
        --iface)         IFACE="$2"; shift 2 ;;
        --iface=*)       IFACE="${1#*=}"; shift ;;
        --no-clickhouse) USE_CH=0; shift ;;
        --auto-tune)
            echo "▶ 执行硬件自动调优..."
            bash "$SCRIPT_DIR/auto-tune.sh" --config "$CONFIG"
            # auto-tune 修改了配置文件, 需要重新加载 — 去掉 --auto-tune 重新执行自身
            REMAINING_ARGS=()
            shift
            while [ $# -gt 0 ]; do
                [[ "$1" != "--auto-tune" ]] && REMAINING_ARGS+=("$1")
                shift
            done
            echo "▶ 重新加载配置..."
            exec bash "$0" "${REMAINING_ARGS[@]}"
            ;;
        yaml-config-change|llm-config-change) shift ;;  # sentinel restart — no-op arg
        -h|--help)       sed -n '2,27p' "$0"; exit 0 ;;
        *)               echo "unknown arg: $1" >&2; exit 2 ;;
    esac
done

echo "▶ 生效参数: IFACE=$IFACE  LISTEN=$LISTEN  USE_CH=$USE_CH  SHM=$SHM_DIR"
[ "$USE_CH" = "1" ] && echo "  CH_DSN=$CH_DSN"

if [ "$EUID" -ne 0 ]; then
    echo "ERR: 需要 root（或 CAP_NET_RAW + CAP_NET_ADMIN）" >&2
    exit 1
fi

CAP_CFG="/tmp/netsentry-capture.toml"
# 运行期产物（编译出的 agent 二进制）单独放 .run/，不污染 log/。
RUN_DIR="${RUN_DIR:-$REPO_ROOT/.run}"
DIST_DIR="$PROBE_DIR/dashboard/dist"

# ─── 日志目录：按天建文件夹 ───────────────────────────────────────────────
TODAY="$(date +%Y-%m-%d)"
LOG_TODAY="$LOG_DIR/$TODAY"
mkdir -p "$LOG_TODAY" "$RUN_DIR" "$SHM_DIR"
# 日志文件名带时间戳
LOG_TS="$(date +%H%M%S)"

# 全流量存储目录
if [ "$PCAP_ENABLED" = "true" ]; then
    mkdir -p "$PCAP_DIR" || echo "WARN: 无法创建全流量存储目录 $PCAP_DIR"
    echo "▶ 全流量存储已开启 → $PCAP_DIR"
fi

# ─── 进程清理 ──────────────────────────────────────────────────────────
# 确保同一时刻只有一个 NetSentry 实例运行
# 退出时自动清理: 停止子进程 + 摘除 XDP 程序 + 释放网卡资源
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
    # 安全网: 若 capture 被 SIGKILL, 其 Rust Drop 未执行, 这里兜底摘除 XDP 程序
    # 需要同时尝试 native(xdpdrv) 和 generic(xdpgeneric) 模式
    ip link set dev "$IFACE" xdpdrv off 2>/dev/null || true
    ip link set dev "$IFACE" xdpgeneric off 2>/dev/null || true
    ip link set dev "$IFACE" xdp off 2>/dev/null || true
    echo "✓ 已退出。日志：$LOG_TODAY/"
}
trap cleanup EXIT INT TERM

# 如果 systemd 服务正在运行且我们不是被 systemd 调用，先停掉它，
# 否则 systemd 会在 5s 后重启并杀死我们的进程。
if [ -z "${INVOCATION_ID:-}" ] && systemctl is-active netsentry.service >/dev/null 2>&1; then
    echo "▶ 检测到 netsentry.service 正在运行，先停止..."
    systemctl stop netsentry.service 2>/dev/null || true
    sleep 1
fi

# 入场前清掉残留，避免端口/SHM 占用
pkill -f 'netsentry-capture'     2>/dev/null || true
pkill -f 'NetSentry/.run/agent'  2>/dev/null || true
pkill -f 'NetSentry/.run/watchdog' 2>/dev/null || true
sleep 0.5
# SIGKILL 残留（防止 graceful shutdown 超时）
pkill -9 -f 'netsentry-capture'     2>/dev/null || true
pkill -9 -f 'NetSentry/.run/agent'  2>/dev/null || true
pkill -9 -f 'NetSentry/.run/watchdog' 2>/dev/null || true
sleep 0.2

# 摘除上一实例可能残留的 XDP 程序 (若上次被 SIGKILL, Rust Drop 未执行)。
# 残留 XDP + 空 XSKMAP 会 fallback XDP_PASS 不会断网, 但清理后可干净重挂。
ip link set dev "$IFACE" xdpdrv off 2>/dev/null || true
ip link set dev "$IFACE" xdpgeneric off 2>/dev/null || true
ip link set dev "$IFACE" xdp off 2>/dev/null || true

# 清除 SHM ring 残留文件：旧 ring 的 magic/indices 可能导致 agent 误判满环 → 100% 丢包
rm -rf "${SHM_DIR:?}"/* 2>/dev/null || true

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
# 增量构建策略:
#   - capture: 已存在二进制则跳过 Rust 编译 (耗时最长)
#   - agent/watchdog: 每次重新编译 (Go 编译很快)
#   - dashboard: 已有 dist/ 则跳过 (npm build 耗时)
echo "▶ 构建 capture (Rust release, ndpi)..."
if [ -x "$CAPTURE_BIN" ]; then
    echo "  ↳ capture binary already exists at $CAPTURE_BIN — skipping Rust build"
else
    ( cd "$PROBE_DIR/capture" && cargo build --release --features ndpi --quiet )
fi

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

# ─── Documentation (MkDocs) ──────────────────────────────────────────────
if command -v mkdocs >/dev/null 2>&1; then
    if [ ! -d "$REPO_ROOT/site" ] || [ "$REPO_ROOT/mkdocs.yml" -nt "$REPO_ROOT/site/index.html" ]; then
        echo "▶ 构建文档站 (mkdocs)..."
        ( cd "$REPO_ROOT" && mkdocs build -q 2>/dev/null ) || true
    else
        echo "▶ 复用已有文档站: $REPO_ROOT/site/"
    fi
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

# ─── capture 配置（从统一配置生成 TOML）──────────────────────────────────
# Capture 引擎使用 TOML 格式配置文件
# 此处从统一 config.yaml 中提取参数，动态生成 /tmp/netsentry-capture.toml
# 所有参数含义详见 config/config.yaml 中 capture: 段的注释
echo "▶ 生成 capture 配置 (iface=$IFACE)..."
RING_CAP="$(_yaml_section_get "$CONFIG" ipc ring_capacity)"
RING_SLOT="$(_yaml_section_get "$CONFIG" ipc ring_slot_size)"
BLOCK_SIZE="$(_yaml_section_get "$CONFIG" capture block_size)"
BLOCK_COUNT="$(_yaml_section_get "$CONFIG" capture block_count)"
FRAME_SIZE="$(_yaml_section_get "$CONFIG" capture frame_size)"
BLOCK_TIMEOUT="$(_yaml_section_get "$CONFIG" capture block_timeout_ms)"
CAP_SNAPLEN="$(_yaml_section_get "$CONFIG" capture snaplen)"
WORKERS="$(_yaml_section_get "$CONFIG" capture workers)"
FLOW_SIZE="$(_yaml_section_get "$CONFIG" capture flow_table_size_per_core)"
FLOW_EXPIRE="$(_yaml_section_get "$CONFIG" capture flow_expire_seconds)"
FLOW_SNAP_INT="$(_yaml_section_get "$CONFIG" capture flow_snapshot_interval_ms)"
SAMPLE_STRAT="$(_yaml_section_get "$CONFIG" capture sample_strategy)"
SAMPLE_FIRST="$(_yaml_section_get "$CONFIG" capture sample_first_n)"
SAMPLE_PERIOD="$(_yaml_section_get "$CONFIG" capture sample_periodic_every)"
CTL_SOCK="$(_yaml_section_get "$CONFIG" capture control_socket)"
PROM_PORT="$(_yaml_section_get "$CONFIG" capture prometheus_port)"
PCAP_MAX_DISK="$(_yaml_section_get "$CONFIG" pcap max_disk_mb)"
PCAP_SEG_MB="$(_yaml_section_get "$CONFIG" pcap segment_mb)"
PCAP_SEG_SEC="$(_yaml_section_get "$CONFIG" pcap segment_seconds)"
PCAP_SNAPLEN="$(_yaml_section_get "$CONFIG" pcap snaplen)"
PCAP_SNAPLEN="${PCAP_SNAPLEN:-65535}"
BACKPRESSURE="$(_yaml_section_get "$CONFIG" capture ipc_backpressure_threshold)"
MAX_RESTARTS="$(_yaml_section_get "$CONFIG" capture max_worker_restarts)"
CAPTURE_MODE="$(_yaml_section_get "$CONFIG" capture capture_mode)"
XDP_ZERO_COPY="$(_yaml_section_get "$CONFIG" capture xdp_zero_copy)"
XDP_PASS_PORTS="$(_yaml_get "$CONFIG" '^[[:space:]]+xdp_pass_ports:')"
CAPTURE_MODE="${CAPTURE_MODE:-af_packet}"
SURICATA_MODE="$(_yaml_section_get "$CONFIG" suricata mode)"
TAP_DEVICE="$(_yaml_section_get "$CONFIG" suricata tap_device)"
TAP_DEVICE="${TAP_DEVICE:-nstap0}"
# Enable TAP mirror in capture when suricata mode is 'tap'
TAP_MIRROR_ENABLED="false"
if [[ "$SURICATA_MODE" == "tap" ]] || { [[ -z "$SURICATA_MODE" ]] && [[ "$CAPTURE_MODE" == "af_xdp" ]]; }; then
    TAP_MIRROR_ENABLED="true"
fi

# AF_XDP 白名单端口: 这些端口走内核协议栈保证主机可达 (代价: 不被抓取)
# 默认覆盖 SSH/DNS/DHCP/HTTP/NTP/HTTPS + dashboard + watchdog 管理端口
UI_PORT="${LISTEN##*:}"
WD_PORT="${WATCHDOG_LISTEN##*:}"
# 从 config.yaml 读取 deepshield 端口，加入 XDP 放行白名单
DS_PORT="$(_yaml_section_get "$CONFIG" deepshield port)"
DS_PORT="${DS_PORT:-30034}"
if [[ -z "$XDP_PASS_PORTS" ]]; then
    XDP_PASS_PORTS="[22, 53, 68, ${UI_PORT:-7080}, ${WD_PORT:-7090}, ${DS_PORT}]"
elif [[ "$XDP_PASS_PORTS" != \[* ]]; then
    XDP_PASS_PORTS="[${XDP_PASS_PORTS}]"
fi

# ─── 检测高速模式 (AF_XDP) 环境支持 ─────────────────────────────────────
if [[ "$CAPTURE_MODE" == "af_xdp" ]]; then
    XDP_OK=true

    # 0) 提示: AF_XDP 重定向会把数据包从内核协议栈"劫走"。
    #    BPF 程序内置管理流量白名单 (ARP/ICMP/SSH/DNS/... 走 XDP_PASS) 保证主机可达,
    #    白名单端口的流量不会被抓取 (盲区)。专用抓包网卡(镜像口)无此顾虑。
    DEFAULT_IFACE="$(ip route show default 2>/dev/null | grep -oP 'dev \K\S+' | head -1)"
    if [[ -n "$DEFAULT_IFACE" && "$IFACE" == "$DEFAULT_IFACE" ]]; then
        echo "ℹ  抓包网卡 $IFACE 是管理网卡：白名单端口 (SSH/DNS/HTTP...) 走内核协议栈，不参与抓包"
    fi

    # 1) 检查内核是否编译了 CONFIG_XDP_SOCKETS
    if $XDP_OK; then
        if grep -qs '^CONFIG_XDP_SOCKETS=y' "/boot/config-$(uname -r)" 2>/dev/null; then
            : # OK
        elif zcat /proc/config.gz 2>/dev/null | grep -qs '^CONFIG_XDP_SOCKETS=y'; then
            : # OK
        else
            echo "⚠  内核未启用 CONFIG_XDP_SOCKETS，降级为普通模式 (AF_PACKET)"
            XDP_OK=false
        fi
    fi

    # 2) 检查内核版本 >= 5.4 (AF_XDP mmap offsets v2)
    if $XDP_OK; then
        KVER=$(uname -r | grep -oP '^\d+\.\d+')
        KMAJOR=${KVER%%.*}
        KMINOR=${KVER##*.}
        if (( KMAJOR < 5 || (KMAJOR == 5 && KMINOR < 4) )); then
            echo "⚠  内核版本 $(uname -r) < 5.4，AF_XDP 不可用，降级为普通模式"
            XDP_OK=false
        fi
    fi

    # 3) 尝试创建 AF_XDP socket (快速探测)
    if $XDP_OK; then
        if ! python3 -c "import socket; s=socket.socket(44, socket.SOCK_RAW, 0); s.close()" 2>/dev/null; then
            echo "⚠  无法创建 AF_XDP socket (权限不足或内核不支持)，降级为普通模式"
            XDP_OK=false
        fi
    fi

    if ! $XDP_OK; then
        CAPTURE_MODE="af_packet"
        echo "▶ 已降级: capture_mode=af_packet"
    else
        echo "▶ 高速模式就绪: capture_mode=af_xdp"
    fi
fi

# 普通模式下清理可能残留的 XDP 程序 (防止其继续劫持数据包)
if [[ "$CAPTURE_MODE" == "af_packet" ]]; then
    ip link set dev "$IFACE" xdpgeneric off 2>/dev/null || true
    ip link set dev "$IFACE" xdp off 2>/dev/null || true
fi

cat > "$CAP_CFG" <<EOF
[capture]
iface = "$IFACE"
fanout_id = 0xC0DE
block_size = ${BLOCK_SIZE:-2097152}
block_count = ${BLOCK_COUNT:-128}
frame_size = ${FRAME_SIZE:-2048}
block_timeout_ms = ${BLOCK_TIMEOUT:-10}
snaplen = ${CAP_SNAPLEN:-256}
workers = $(W="${WORKERS:-auto}"; if [[ "$W" == \[* ]]; then echo "$W"; elif [[ "$W" =~ ^[0-9]+$ ]]; then python3 -c "print(list(range($W)))"; else echo "\"$W\""; fi)
mode = "${CAPTURE_MODE}"
xdp_zero_copy = ${XDP_ZERO_COPY:-true}
xdp_pass_ports = ${XDP_PASS_PORTS}
ipc_backpressure_threshold = ${BACKPRESSURE:-10000}
max_worker_restarts = ${MAX_RESTARTS:-5}

[flow_table]
size_per_core = ${FLOW_SIZE:-32768}
expire_seconds = ${FLOW_EXPIRE:-60}
snapshot_interval_ms = ${FLOW_SNAP_INT:-5000}

[ipc]
shm_dir = "$SHM_DIR"
ring_capacity = ${RING_CAP:-65536}
ring_slot_size = ${RING_SLOT:-2048}

[sample]
strategy = "${SAMPLE_STRAT:-first_n_per_flow}"
first_n = ${SAMPLE_FIRST:-6}
periodic_every = ${SAMPLE_PERIOD:-1000}

[control]
listen = "${CTL_SOCK:-/var/run/netsentry/capture-ctl.sock}"
prometheus_port = ${PROM_PORT:-9201}

[storage]
enabled = ${PCAP_ENABLED}
dir = "$PCAP_DIR"
max_disk_mb = ${PCAP_MAX_DISK:-4096}
retention_seconds = 0
segment_mb = ${PCAP_SEG_MB:-256}
segment_seconds = ${PCAP_SEG_SEC:-300}
snaplen = ${PCAP_SNAPLEN}

[tap_mirror]
enabled = ${TAP_MIRROR_ENABLED}
device = "${TAP_DEVICE}"
EOF

# 清空旧 SHM
rm -f "$SHM_DIR"/*.ring

# ─── 启动 capture ──────────────────────────────────────────────────────
echo "▶ 启动 capture on $IFACE ..."
CAPTURE_LOG="$LOG_TODAY/capture-${LOG_TS}.log"
setsid "$PROBE_DIR/capture/target/release/netsentry-capture" --config "$CAP_CFG" \
    >"$CAPTURE_LOG" 2>&1 < /dev/null &
CAPTURE_PID=$!
sleep 1
if ! kill -0 "$CAPTURE_PID" 2>/dev/null; then
    echo "ERR: capture 启动失败 — 看日志：$CAPTURE_LOG"
    tail -20 "$CAPTURE_LOG"
    exit 1
fi

# ─── 启动 agent ────────────────────────────────────────────────────────
# Agent 是核心组件，负责:
#   - 从 IPC 共享内存消费 capture 推送的数据包
#   - L7 协议解析 (DNS/HTTP/TLS/SSH/...)
#   - 安全告警生成与去重
#   - ClickHouse 持久化写入
#   - HTTP API 服务 (Dashboard/AI Chat/告警查询)
#   - AI Bit 智能分析助手 (工具调用 + 流式回答)
# agent 读取统一配置文件获取全部超参数。
AGENT_ARGS=(--config "$CONFIG" --listen "$LISTEN" --shm-dir "$SHM_DIR" --iface "$IFACE" --pcap-dir "$PCAP_DIR" --capture-mode "$CAPTURE_MODE")
if [ "$CH_AVAILABLE" != "1" ]; then
    AGENT_ARGS+=(--no-clickhouse)
fi
if [ -n "$DIST_DIR" ]; then
    AGENT_ARGS+=(--ui-dir "$DIST_DIR")
fi

AGENT_LOG="$LOG_TODAY/agent-${LOG_TS}.log"
echo "▶ 启动 agent ${AGENT_ARGS[*]}"
# 降低 GC 频率避免 GC-assist 暂停导致 IPC ring 堆满 → IPC 丢包。
# GOGC=400: GC 阈值放宽到 4×(默认100=1×), 减少 GC 次数。
# GOMEMLIMIT: 软上限。设得过低(如 4GiB)会强制 runtime 近乎持续 GC 以压住堆,
#   在纯自旋 pump 占满核心时触发周期性 GC-assist, pump 停顿 → ring 堆满丢包。
#   这里按物理内存 40% 动态计算(下限 4GiB), 让 GC 回到 GOGC 节奏而非被内存逼迫。
#   注意: SHM ring 是 off-heap mmap, 不计入 GOMEMLIMIT。
_MEM_TOTAL_KB="$(awk '/^MemTotal:/{print $2}' /proc/meminfo 2>/dev/null)"
if [ -n "$_MEM_TOTAL_KB" ] && [ "$_MEM_TOTAL_KB" -gt 0 ] 2>/dev/null; then
    _GOMEMLIMIT_MIB=$(( _MEM_TOTAL_KB * 40 / 100 / 1024 ))
    [ "$_GOMEMLIMIT_MIB" -lt 4096 ] && _GOMEMLIMIT_MIB=4096
    export GOMEMLIMIT="${_GOMEMLIMIT_MIB}MiB"
else
    export GOMEMLIMIT=4GiB
fi
export GOGC=400
echo "▶ Go GC: GOGC=$GOGC GOMEMLIMIT=$GOMEMLIMIT (物理内存 40%, off-heap SHM 不计入)"
"$RUN_DIR/agent" "${AGENT_ARGS[@]}" >"$AGENT_LOG" 2>&1 &
AGENT_PID=$!
sleep 1
if ! kill -0 "$AGENT_PID" 2>/dev/null; then
    echo "ERR: agent 启动失败 — 看日志：$AGENT_LOG"
    tail -20 "$AGENT_LOG"
    exit 1
fi

# ─── 启动 watchdog ─────────────────────────────────────────────────────
# Watchdog 守护进程，监控 agent/capture/clickhouse 的健康状态
# 异常退出时自动重启，并可通过 Webhook 发送告警通知
# 配置详见 config.yaml 中 watchdog: 段
WATCHDOG_LOG="$LOG_TODAY/watchdog-${LOG_TS}.log"
echo "▶ 启动 watchdog --config $CONFIG --listen $WATCHDOG_LISTEN"
"$RUN_DIR/watchdog" --config "$CONFIG" --listen "$WATCHDOG_LISTEN" >"$WATCHDOG_LOG" 2>&1 &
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
echo "  ✓ NetSentry 网络智能哨兵 RUNNING"
echo "═══════════════════════════════════════════════════════════════════"
echo
echo "  探针:       $IFACE"
[ -n "$LAN_IP" ] && echo "  LAN IP:     $LAN_IP"
echo
echo "  Dashboard:  http://127.0.0.1:$PORT/ui/"
[ -n "$LAN_IP" ] && echo "              http://$LAN_IP:$PORT/ui/"
echo
echo "  API (节选):  /stats          实时流量统计"
echo "              /recent/dns     DNS 解析"
echo "              /recent/http    HTTP 请求"
echo "              /recent/tls     TLS 握手"
echo "              /recent/ssh     SSH 会话"
echo "              /recent/syslog  Syslog 事件"
echo "              /recent/netbios NetBIOS 活动"
echo "              /recent/alerts  告警"
echo "              /ndpi/named     nDPI 协议分布"
echo "              /ops/health     探针健康"
echo "              /api/causal/chains  因果链分析"
echo
echo "  Watchdog:   http://127.0.0.1:${WATCHDOG_LISTEN##*:}/status"
echo
echo "  引擎状态:"
echo "    Zeek:       $([ -x /opt/zeek/bin/zeek ] && echo '✓ 已安装 (离线深度分析)' || echo '✗ 未安装')"
if [ -x /opt/suricata/bin/suricata ]; then
    _suri_mode="af_packet"
    if [[ "$TAP_MIRROR_ENABLED" == "true" ]]; then
        _suri_mode="tap → AF_PACKET workers on $TAP_DEVICE"
    elif [[ "$CAPTURE_MODE" == "af_xdp" ]]; then
        _suri_mode="pcap"
    fi
    echo "    Suricata:   ✓ 已安装 (IDS 签名检测, mode=$_suri_mode)"
else
    echo "    Suricata:   ✗ 未安装"
fi
echo "    FlowFeat:   $([ -x "$SCRIPT_DIR/probe/flowfeat/netsentry-flowfeat" ] && echo '✓ 已编译 (流特征提取)' || echo '✗ 未编译')"
echo "    nDPI:       $(v=$(pkg-config --modversion libndpi 2>/dev/null) && echo "✓ $v" || echo '✗ 未安装')"
echo "    ClickHouse: $([ "$CH_AVAILABLE" = "1" ] && echo '✓ 已连接' || echo '✗ 未连接 (Noop store)')"
echo
echo "  Docs:       file://$REPO_ROOT/site/index.html"
echo
echo "  Logs:       $LOG_TODAY/"
echo "  PIDs:       capture=$CAPTURE_PID  agent=$AGENT_PID  watchdog=${WATCHDOG_PID:-N/A}"
echo
echo "  Ctrl-C 停止全部进程。"
echo "═══════════════════════════════════════════════════════════════════"

# ─── 监督主循环 ─────────────────────────────────────────────────────────
# start.sh 本身也作为顶层 supervisor 运行:
#   - 每 2 秒检查 capture / agent 进程是否存活
#   - 发现哨兵文件 /tmp/netsentry-restart → 配置变更重启（exec 自身）
#   - 进程异常退出 → 打印错误日志并退出（由 systemd 或手动处理）
RESTART_SENTINEL="/tmp/netsentry-restart"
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
            tail -20 "$CAPTURE_LOG"
        fi
        if [[ "$DEAD" == *agent* ]]; then
            echo "ERR: agent 退出！看日志："
            tail -20 "$AGENT_LOG"
        fi
        exit 1
    fi
    sleep 2
done
