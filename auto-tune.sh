#!/usr/bin/env bash
# ═══════════════════════════════════════════════════════════════════
#  NetSentry 硬件自动调优脚本
#  NetSentry Hardware Auto-Tuning Script
# ═══════════════════════════════════════════════════════════════════
#
#  功能概述:
#    检测当前服务器的硬件参数 (CPU/内存/网卡/磁盘)，
#    自动计算最优配置并回写到 config.yaml。
#    运行前会自动备份配置文件。
#
# ─── 用法 ───────────────────────────────────────────────────────
#
#   sudo bash auto-tune.sh                           # 使用默认配置
#   sudo bash auto-tune.sh --iface ens33             # 指定网卡
#   sudo bash auto-tune.sh --config /path/to/cfg     # 指定配置文件
#   sudo bash start.sh --auto-tune                   # 在启动时自动调优
#
# ─── 命令行参数 ─────────────────────────────────────────────────
#
#   --iface <name>       指定要检测的网卡 (默认读取 config.yaml)
#   --config <path>      指定配置文件路径 (默认: config/config.yaml)
#
# ─── 调优项目 ───────────────────────────────────────────────────
#
#   参数                     │ 计算依据              │ 影响
#   ─────────────────────────┼───────────────────────┼──────────────────
#   workers                  │ NIC 队列数 / CPU 核心 │ 抓包并发度
#   block_count              │ 内存 × 5% / workers   │ UMEM 环形缓冲区大小
#   sample_strategy          │ 当前 PPS              │ 采样策略 (全量/首包)
#   sample_first_n           │ PPS 级别              │ 每流前 N 包
#   sample_periodic_every    │ PPS 级别              │ 周期采样间隔
#   flow_snapshot_interval   │ workers 数量          │ 流统计推送频率
#   ring_capacity            │ IPC 速率 × 5s 缓冲    │ SHM 环形缓冲容量
#   ring_slot_size           │ 固定 2048             │ 环形缓冲槽大小
#   ipc_backpressure         │ ring_capacity × 5%    │ 背压阈值
#   pcap.enabled             │ 磁盘类型 (SSD/HDD)   │ 是否启用全流量存储
#   pcap.snaplen             │ 网卡带宽              │ PCAP 抓包长度
#
# ─── 安全说明 ───────────────────────────────────────────────────
#
#   - 运行前自动创建 config.yaml.bak.<timestamp> 备份
#   - 仅修改上述列出的参数，其余配置保持不变
#   - 可反复运行，每次基于最新硬件状态重新计算
#
# ═══════════════════════════════════════════════════════════════════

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
# 轻量级 YAML 解析，无需 yq 等外部工具
_yaml_get() {
    local v
    v="$(grep -E "$2" "$1" 2>/dev/null | head -1)" || true
    v="${v#*:}"
    printf '%s' "$v" | sed -E "s/^[[:space:]]*//; s/[[:space:]]*$//; s/^[\"']//; s/[\"']$//"
}

# ─── 检测网卡 ─────────────────────────────────────────────────────────────────
# 优先使用 --iface 参数，其次读取 config.yaml，最后回退到 eth0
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
# 收集: CPU 核心数 / 物理内存 / 网卡速率 / NIC 队列数 / 磁盘类型 / 当前 PPS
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
#
# 算法说明:
#   - AF_XDP 模式: workers = NIC 硬件队列数 (一个 worker 绑定一个队列)
#   - AF_PACKET 模式: workers = min(CPU核心, 32) (FANOUT 分发)
#   - UMEM 总量控制在物理内存 5% 以内
#   - 采样策略在 PPS < 1M 时全量采集，超高 PPS 时自动降级
#   - Ring buffer 容量按 5 秒缓冲计算，保证突发不丢包
#   - PCAP 仅在 SSD/NVMe 上启用 (HDD 写入速度不足)
#
# 1. Workers = NIC 队列数 (af_xdp) 或 min(CPU, 32) (af_packet)
CAPTURE_MODE="$(_yaml_get "$CONFIG" '^    capture_mode:')"
CAPTURE_MODE="${CAPTURE_MODE:-af_xdp}"
if [[ "$CAPTURE_MODE" == "af_xdp" ]]; then
    OPT_WORKERS=$NIC_QUEUES
else
    OPT_WORKERS=$(( CPU_CORES < 32 ? CPU_CORES : 32 ))
fi

# 2. Block count: 每 worker 分配的 UMEM 块数
#    目标: 每 worker 64MB UMEM，总量不超过物理内存 5%
#    UMEM per worker = block_count × 1MB
MAX_UMEM_TOTAL_MB=$(( MEM_TOTAL_GB * 1024 * 5 / 100 ))  # 5% of RAM
OPT_BLOCK_COUNT=$(( MAX_UMEM_TOTAL_MB / OPT_WORKERS ))
# 限制在 [16, 128] 范围, 向下取2的幂 (UMEM对齐友好)
(( OPT_BLOCK_COUNT < 16 )) && OPT_BLOCK_COUNT=16
(( OPT_BLOCK_COUNT > 128 )) && OPT_BLOCK_COUNT=128
POW2=16; while (( POW2 * 2 <= OPT_BLOCK_COUNT )); do POW2=$((POW2 * 2)); done
OPT_BLOCK_COUNT=$POW2

# 3. 采样策略:
#    PPS < 1M  → all (全量采集，不丢包)
#    PPS >= 1M → first_n_per_flow (仅采每流前 N 包，降低 IPC 压力)
if (( CURRENT_PPS < 1000000 )); then
    OPT_SAMPLE="all"
    OPT_FIRST_N=3
    OPT_PERIODIC=100
else
    OPT_SAMPLE="first_n_per_flow"
    OPT_FIRST_N=2
    OPT_PERIODIC=200
fi

# 4. Flow snapshot interval: 流统计推送间隔
#    workers 多时加大间隔，避免多 worker 同时推送导致 IPC 突发
if (( OPT_WORKERS > 48 )); then
    OPT_SNAP_INTERVAL=5000
elif (( OPT_WORKERS > 16 )); then
    OPT_SNAP_INTERVAL=3000
else
    OPT_SNAP_INTERVAL=1000
fi

# 5. Ring capacity: SHM 环形缓冲区大小
#    目标: 缓冲 5 秒的 IPC 推送量，保证突发流量不丢包
#    范围: [131072, 262144]，必须是 2 的幂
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

# 6. PCAP 全流量存储:
#    HDD → 不启用 (写入速度不足以承载高速流量)
#    SSD → 启用，snaplen 按带宽调整:
#          ≤10Gbps: 1500 (全包)  |  10-40Gbps: 512  |  >40Gbps: 256 (仅包头)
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

# 7. IPC 背压阈值: ring 剩余容量低于此值时切换到轻量模式
#    设为 ring_capacity × 5%，快速响应避免深度丢包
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
# 使用 sed/awk 精确替换字段值，保留所有注释和格式
# 自动创建带时间戳的备份文件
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
