#!/usr/bin/env bash
# ═══════════════════════════════════════════════════════════════════════════════
# NetSentry 硬件自动调优脚本
# ═══════════════════════════════════════════════════════════════════════════════
# 用法: sudo bash auto-tune.sh [--iface <NIC>] [--config <path>]
#
# 检测硬件参数并计算最优配置, 回写到 config.yaml:
#   1. workers       = NIC combined 队列数
#   2. block_count   = 基于内存和队列数计算 UMEM
#   3. sample_*      = 基于当前 PPS 选择采样策略
#   4. flow_snapshot = 基于 workers 数计算合理间隔
#   5. pcap.enabled  = 基于磁盘类型决定是否启用
#   6. ring_capacity = 基于可用内存计算
# ═══════════════════════════════════════════════════════════════════════════════

set -euo pipefail

SCRIPT_DIR="$(cd "$(dirname "$0")" && pwd)"
CONFIG="${CONFIG:-$SCRIPT_DIR/config/config.yaml}"

# ─── 参数解析 ─────────────────────────────────────────────────────────────────
while [ $# -gt 0 ]; do
    case "$1" in
        --iface)  FORCE_IFACE="$2"; shift 2 ;;
        --config) CONFIG="$2"; shift 2 ;;
        *)        shift ;;
    esac
done

if [ ! -f "$CONFIG" ]; then
    echo "ERR: 配置文件不存在: $CONFIG" >&2
    exit 1
fi

# ─── YAML 读取 ────────────────────────────────────────────────────────────────
_yaml_get() {
    local v
    v="$(grep -E "$2" "$1" 2>/dev/null | head -1)" || true
    v="${v#*:}"
    printf '%s' "$v" | sed -E "s/^[[:space:]]*//; s/[[:space:]]*$//; s/^[\"']//; s/[\"']$//"
}

# ─── 检测网卡 ─────────────────────────────────────────────────────────────────
IFACE="${FORCE_IFACE:-$(_yaml_get "$CONFIG" '^    iface:')}"
IFACE="${IFACE:-eth0}"

if ! ip link show "$IFACE" >/dev/null 2>&1; then
    echo "ERR: 网卡 $IFACE 不存在" >&2
    echo "可用网卡:"
    ip -o link show | awk -F': ' '{print "  " $2}' | grep -v lo
    exit 1
fi

echo "═══════════════════════════════════════════════════════════════════"
echo "  NetSentry 硬件自动调优"
echo "═══════════════════════════════════════════════════════════════════"
echo

# ─── 硬件检测 ─────────────────────────────────────────────────────────────────
CPU_CORES=$(nproc)
MEM_TOTAL_GB=$(free -g | awk '/^Mem:/{print $2}')
NIC_SPEED=$(ethtool "$IFACE" 2>/dev/null | grep -i speed | awk '{print $2}' | sed 's/Mb\/s//' | tr -dc '0-9')
NIC_SPEED=${NIC_SPEED:-1000}
[[ "$NIC_SPEED" =~ ^[0-9]+$ ]] || NIC_SPEED=1000
NIC_QUEUES=$(ethtool -l "$IFACE" 2>/dev/null | awk '/Current/,0' | grep Combined | awk '{print $2}')
NIC_QUEUES=${NIC_QUEUES:-1}

# 检测磁盘类型 (PCAP 目录所在)
PCAP_DIR="$(_yaml_get "$CONFIG" '^    dir:')"
PCAP_DIR="${PCAP_DIR:-/var/lib/netsentry/pcap}"
PCAP_DEV=$(df "$PCAP_DIR" 2>/dev/null | tail -1 | awk '{print $1}')
PCAP_DISK=""
if [ -n "$PCAP_DEV" ]; then
    PCAP_DISK=$(lsblk -ndo NAME "$PCAP_DEV" 2>/dev/null || basename "$PCAP_DEV")
    # 去掉分区号
    PCAP_DISK=$(echo "$PCAP_DISK" | sed 's/[0-9]*$//' | sed 's/p$//')
fi
IS_SSD=0
if [ -n "$PCAP_DISK" ]; then
    ROTATIONAL=$(cat "/sys/block/$PCAP_DISK/queue/rotational" 2>/dev/null || echo "1")
    [ "$ROTATIONAL" = "0" ] && IS_SSD=1
fi

# 测量当前 PPS (3秒采样)
echo "  检测当前流量 (3s)..."
RX1=$(cat "/sys/class/net/$IFACE/statistics/rx_packets")
sleep 3
RX2=$(cat "/sys/class/net/$IFACE/statistics/rx_packets")
CURRENT_PPS=$(( (RX2 - RX1) / 3 ))

echo "  ┌─────────────────────────────────────────────"
echo "  │ CPU:        $CPU_CORES 核"
echo "  │ 内存:       ${MEM_TOTAL_GB}GB"
echo "  │ 网卡:       $IFACE (${NIC_SPEED}Mbps)"
echo "  │ NIC队列:    $NIC_QUEUES combined"
echo "  │ 当前PPS:    $CURRENT_PPS pps"
echo "  │ 磁盘类型:   $([ $IS_SSD -eq 1 ] && echo 'SSD/NVMe' || echo 'HDD')"
echo "  └─────────────────────────────────────────────"
echo

# ─── 计算最优参数 ─────────────────────────────────────────────────────────────
# 1. Workers = NIC 队列数 (af_xdp) 或 min(CPU, 32) (af_packet)
CAPTURE_MODE="$(_yaml_get "$CONFIG" '^    capture_mode:')"
CAPTURE_MODE="${CAPTURE_MODE:-af_xdp}"
if [[ "$CAPTURE_MODE" == "af_xdp" ]]; then
    OPT_WORKERS=$NIC_QUEUES
else
    OPT_WORKERS=$(( CPU_CORES < 32 ? CPU_CORES : 32 ))
fi

# 2. Block count: 目标每worker 64MB UMEM, 但总量不超过内存的 5%
#    UMEM per worker = block_count × 1MB
MAX_UMEM_TOTAL_MB=$(( MEM_TOTAL_GB * 1024 * 5 / 100 ))  # 5% of RAM
OPT_BLOCK_COUNT=$(( MAX_UMEM_TOTAL_MB / OPT_WORKERS ))
# 限制在 [16, 128] 范围, 向下取2的幂 (UMEM对齐友好)
(( OPT_BLOCK_COUNT < 16 )) && OPT_BLOCK_COUNT=16
(( OPT_BLOCK_COUNT > 128 )) && OPT_BLOCK_COUNT=128
POW2=16; while (( POW2 * 2 <= OPT_BLOCK_COUNT )); do POW2=$((POW2 * 2)); done
OPT_BLOCK_COUNT=$POW2

# 3. 采样策略: 默认全量, 仅极高PPS(>1M)时降级采样
if (( CURRENT_PPS < 1000000 )); then
    OPT_SAMPLE="all"
    OPT_FIRST_N=3
    OPT_PERIODIC=100
else
    OPT_SAMPLE="first_n_per_flow"
    OPT_FIRST_N=2
    OPT_PERIODIC=200
fi

# 4. Flow snapshot interval: workers多时加大间隔降低IPC突发
if (( OPT_WORKERS > 48 )); then
    OPT_SNAP_INTERVAL=5000
elif (( OPT_WORKERS > 16 )); then
    OPT_SNAP_INTERVAL=3000
else
    OPT_SNAP_INTERVAL=1000
fi

# 5. Ring capacity: 目标缓冲 5 秒的 IPC 推送量, 最小 32768
if [[ "$OPT_SAMPLE" == "all" ]]; then
    IPC_RATE_EST=$CURRENT_PPS
else
    # first_n_per_flow 大约推送 3-5% 的包
    IPC_RATE_EST=$(( CURRENT_PPS * 4 / 100 ))
fi
IPC_PER_WORKER=$(( IPC_RATE_EST / OPT_WORKERS + 1 ))
OPT_RING_CAP=$(( IPC_PER_WORKER * 5 ))  # 5 秒缓冲
# 向上取 2 的幂
POW=1; while (( POW < OPT_RING_CAP )); do POW=$((POW * 2)); done
OPT_RING_CAP=$POW
(( OPT_RING_CAP < 131072 )) && OPT_RING_CAP=131072
(( OPT_RING_CAP > 262144 )) && OPT_RING_CAP=262144

# Ring slot size: 2048 bytes fits all frame types (max packet=1632, max flow=808)
OPT_SLOT_SIZE=2048
# Poll idle: 0 = agent uses 3-tier adaptive backoff (spin→yield→sleep)
OPT_POLL_IDLE=0

# 6. PCAP: HDD 不启用; SSD 启用但 snaplen 按带宽调整
OPT_PCAP_ENABLED="false"
OPT_PCAP_SNAPLEN=256
if [ $IS_SSD -eq 1 ]; then
    OPT_PCAP_ENABLED="true"
    if (( NIC_SPEED <= 10000 )); then
        OPT_PCAP_SNAPLEN=1500   # <=10G 可全包
    elif (( NIC_SPEED <= 40000 )); then
        OPT_PCAP_SNAPLEN=512    # 10-40G 抓大头
    else
        OPT_PCAP_SNAPLEN=256    # >40G 仅包头
    fi
fi

# 7. ipc_backpressure_threshold: ring_capacity 的 5% (快速切换避免深度丢包)
OPT_BACKPRESSURE=$(( OPT_RING_CAP * 5 / 100 ))
(( OPT_BACKPRESSURE < 2048 )) && OPT_BACKPRESSURE=2048

# ─── 输出计算结果 ─────────────────────────────────────────────────────────────
echo "  ┌─ 计算结果 ─────────────────────────────────────"
echo "  │ workers:                $OPT_WORKERS (= NIC队列数)"
echo "  │ block_count:            $OPT_BLOCK_COUNT (UMEM ${OPT_BLOCK_COUNT}MB/worker, 总 $((OPT_BLOCK_COUNT * OPT_WORKERS))MB)"
echo "  │ sample_strategy:        $OPT_SAMPLE"
echo "  │ sample_first_n:         $OPT_FIRST_N"
echo "  │ sample_periodic_every:  $OPT_PERIODIC"
echo "  │ flow_snapshot_interval: ${OPT_SNAP_INTERVAL}ms"
echo "  │ ring_capacity:          $OPT_RING_CAP (缓冲 ~5s)"
echo "  │ ring_slot_size:         $OPT_SLOT_SIZE"
echo "  │ poll_idle_us:           $OPT_POLL_IDLE"
echo "  │ backpressure_threshold: $OPT_BACKPRESSURE"
echo "  │ pcap.enabled:           $OPT_PCAP_ENABLED ($([ $IS_SSD -eq 1 ] && echo 'SSD' || echo 'HDD不可用'))"
echo "  │ pcap.snaplen:           $OPT_PCAP_SNAPLEN"
echo "  └─────────────────────────────────────────────────"
echo

# ─── 回写 config.yaml ─────────────────────────────────────────────────────────
echo "  写入 $CONFIG ..."
cp "$CONFIG" "${CONFIG}.bak.$(date +%Y%m%d%H%M%S)"

# 使用 sed 精确替换 (4空格缩进格式)
sed -i "s/^    workers: .*/    workers: $OPT_WORKERS/" "$CONFIG"
sed -i "s/^    block_count: .*/    block_count: $OPT_BLOCK_COUNT/" "$CONFIG"
sed -i "s/^    sample_strategy: .*/    sample_strategy: $OPT_SAMPLE/" "$CONFIG"
sed -i "s/^    sample_first_n: .*/    sample_first_n: $OPT_FIRST_N/" "$CONFIG"
sed -i "s/^    sample_periodic_every: .*/    sample_periodic_every: $OPT_PERIODIC/" "$CONFIG"
sed -i "s/^    flow_snapshot_interval_ms: .*/    flow_snapshot_interval_ms: $OPT_SNAP_INTERVAL/" "$CONFIG"
sed -i "s/^    ring_capacity: .*/    ring_capacity: $OPT_RING_CAP/" "$CONFIG"
sed -i "s/^    ring_slot_size: .*/    ring_slot_size: $OPT_SLOT_SIZE/" "$CONFIG"
sed -i "s/^    poll_idle_us: .*/    poll_idle_us: $OPT_POLL_IDLE/" "$CONFIG"
sed -i "s/^    ipc_backpressure_threshold: .*/    ipc_backpressure_threshold: $OPT_BACKPRESSURE/" "$CONFIG"

# pcap section: 第一个 enabled 在 pcap 段下面
# 用 awk 精确定位 pcap 段的 enabled 和 snaplen
awk -v en="$OPT_PCAP_ENABLED" -v sn="$OPT_PCAP_SNAPLEN" '
    /^pcap:/ { in_pcap=1 }
    /^[a-z]/ && !/^pcap:/ { in_pcap=0 }
    in_pcap && /^    enabled:/ { $0="    enabled: " en }
    in_pcap && /^    snaplen:/ { $0="    snaplen: " sn }
    { print }
' "$CONFIG" > "${CONFIG}.tmp" && mv "${CONFIG}.tmp" "$CONFIG"

echo
echo "  ✓ 自动调优完成。使用 'sudo bash start.sh' 启动。"
echo
