# netsentry-capture

**Rust 高性能抓包 sidecar，运行在每个探针节点。**

> 状态：截至 2026-07-13，已完成 capture/agent 深度优化 Phase 1–5 + **TAP 镜像**：Wire v5 安全字段、eBPF Pre-Filter、AF_XDP 零拷贝后端、TAP mirror 实时 Suricata 喂包。**默认抓包模式为 AF_XDP（零拷贝），不支持时自动降级到 AF_PACKET v3**，数据经 SHM SPSC ring → Go agent，同时经 TAP 镜像 → Suricata AF_PACKET workers。

## 职责

- 从内核读取数据包，双后端可切换：**AF_XDP（默认，零拷贝 XSK/UMEM）** 与 **AF_PACKET v3（TPACKET_V3 mmap，降级路径）**
- L2-L4 解析（链路层 / IP / TCP / UDP / ICMP）
- 流哈希 + 一致性绑核（同一五元组永远落同一 core）
- **Wire v5 IPC**：FlowSnapshot 中直接携带 JA3/JA3S/DNS answers/HTTP method/status/TLS cert SHA1/TLS version 等安全字段
- **eBPF (aya)** 预过滤占位代码：`flow_filter.bpf.c` + `FlowFilter` controller，支持 XDP/TC 挂载；默认未启用
- 通过 **shared memory ring** 把结构化数据吐给 `netsentry-agent` (Go)
- **TAP 镜像**：将原始以太网帧 write() 到 TAP 设备 (`nstap0`)，供 Suricata AF_PACKET workers 实时检测
- 全流量 **PCAP 段文件 + `.idx` 偏移索引**落盘（`pcap.enabled` 开关）

**不做**：完整 L7 会话重组、告警匹配、持久化——这些由 Go agent 承担（见 ADR-003）。
**新增职责（Phase 2）**：在流表 drain 阶段提取 JA3/JA3S、DNS answers、HTTP method/status、TLS cert SHA1/version，并通过 Wire v5 FlowSnapshot 直接传给 agent，使 `parse_level: 0` 仍具备安全检测能力。

## 编译

```bash
cargo build --release
# 产物：target/release/netsentry-capture
```

需要 Rust 1.75+ 和 Linux 5.10+ 内核（AF_XDP 零拷贝建议 5.15+）。

## 当前状态：双后端已实现（AF_XDP 默认 / AF_PACKET 降级）

**AF_XDP（零拷贝 XSK/UMEM）为默认抓包路径**，网卡驱动或内核不支持时 worker 自动降级到 **AF_PACKET v3 + PACKET_FANOUT_CPU**；两条路径均输出到 nDPI 协议识别。目标稳定 10Gbps。

> 抓包模式由 `config.yaml` 的 `capture.capture_mode` 控制（默认 `af_xdp`）。`start.sh` 启动时探测 AF_XDP 支持，不支持则回退写入 `af_packet`。Rust 侧 `worker.rs` 也做运行时兜底：`open_xdp_source` 失败即改用 `open_af_packet_source`。

### 实现完成

| 模块 | 文件 | 内容 |
|---|---|---|
| AF_XDP 抓包 | `src/xdp/{mod,loader}.rs`、`src/xdp/xsk_redirect.bpf.c` | XSK socket + UMEM 零拷贝 RX；XDP 程序把非白名单流量 REDIRECT 到 XSKMAP；zero-copy 失败降级 copy 模式 |
| AF_PACKET 抓包 | `src/afpacket/mod.rs`、`src/afpacket_source.rs` | TPACKET_V3 mmap ring + FANOUT + arena + bounded drain（降级路径）|
| 包源抽象 | `src/source.rs` | `PacketSource` trait，AF_XDP / AF_PACKET 统一接口 |
| L2-L4 解析 | `src/parser/` | 零拷贝手写解析（ETH+VLAN+v4/v6+TCP/UDP/ICMP）+ FNV 流哈希 |
| 流表 | `src/flow/` | per-core hashbrown，惰性淘汰，drain 快照；v5 安全字段提取 |
| nDPI 协议识别 | `src/ndpi/` | nDPI 4.12 FFI 调用，300+ 应用层协议分类 + 风险检测 |
| IPC | `src/ipc/` | mmap SHM SPSC ring + frame（Packet/FlowSnapshot/Heartbeat/ColumnBatch）；Wire v5 |
| eBPF 预过滤 | `src/ebpf/` | XDP/TC `flow_filter.bpf.c` + `FlowFilter` controller；graceful fallback |
| TAP 镜像 | `src/tap.rs` | TAP 设备创建（ioctl TUNSETIFF）+ MTU 9000 + O_NONBLOCK write + dup() clone per-worker ||
| 全流量 PCAP | `src/pcap.rs`、`src/index.rs` | PCAP 段文件写入 + `.idx` 偏移索引 + janitor 回收 |
| Worker hot loop | `src/worker.rs` | OS 线程 + 钉核 + 单线程读 source + 写 IPC + v5 字段填充 + AF_XDP/AF_PACKET 兜底 |
| 控制面 | `src/main.rs` | tokio runtime + signal + 周期日志 + Prometheus exporter |
| 配置 | `src/config.rs` | toml 加载 + 校验（运行时由 start.sh 从 config.yaml 生成） |
| 指标 | `src/metrics.rs` | 原子计数 + Prometheus exposition |

### 已就位但未默认启用

| 项 | 文件 | 说明 |
|---|---|---|
| eBPF 预过滤 | `src/ebpf/flow_filter.bpf.c`、`src/ebpf/mod.rs` | 代码完整，默认未挂载；挂载失败自动回退 |
| ColumnBatch 列式 IPC | `src/ipc/wire.rs` | frame 类型与 header 定义就位，生产路径仍走单帧 SPSC ring |

### 待后续演进

| 项 | 文件 |
|---|---|
| eBPF socket trace 做 PID 归属 | `src/ebpf/mod.rs`（已有预过滤，待扩展 socket trace） |
| 控制 socket（运行时 reload） | `src/main.rs::control_socket` |
| BPF filter 编译下推 | `src/parser/` |

## 编译与运行

```bash
# 编译
cargo build --release

# 准备目录与权限
sudo mkdir -p /dev/shm/netsentry /var/run/netsentry

# 跑（需要 CAP_NET_RAW + CAP_NET_ADMIN）
# capture.toml 由 start.sh 从统一配置 config/config.yaml 自动生成到 /tmp/netsentry-capture.toml
sudo ./target/release/netsentry-capture --config /tmp/netsentry-capture.toml

# 或者赋 capability 后免 root
sudo setcap cap_net_raw,cap_net_admin+ep ./target/release/netsentry-capture
./target/release/netsentry-capture --config /tmp/netsentry-capture.toml
```

> **注意**：不再维护独立的 `configs/capture.toml`。所有参数统一配置在仓库根
> `config/config.yaml` 的 `capture:` / `ipc:` / `pcap:` section，`start.sh`
> 启动时自动生成 TOML 并传给 capture 进程。

capture 写出的 PCAP 段文件（`pcap.dir`）会被两个下游引擎消费：
- **flowfeat** — 提取数值流特征向量（ML 模型输入）
- **Zeek** — 离线深度协议分析（conn/dns/http/ssl/files 结构化日志）

同时，当 `[tap_mirror].enabled` 时，capture 在 hot loop 中将原始以太网帧写入 TAP 设备：
- **Suricata** — 实时 IDS 签名检测（AF_PACKET workers 多线程读取 TAP 接口）

## TAP 镜像架构

AF_XDP 模式下内核不再走 AF_PACKET 路径，Suricata 无法直接从网卡抓包。
采用 **TAP 镜像**方案：capture 将每包写入 Linux TAP 虚拟设备，Suricata 在 TAP 上以 AF_PACKET workers 模式运行。

```
NIC (eth0) → AF_XDP XSK/UMEM → capture worker hot loop
  ├─→ nDPI 协议识别 → FlowSnapshot → SHM ring → agent
  ├─→ PcapWriter → 段文件 + .idx
  └─→ TapWriter::write_frame(raw_ethernet) → /dev/net/tun fd → nstap0
                                                                  ↓
                                            Suricata AF_PACKET workers (多线程)
                                              → eve.json → agent → alert_logs
```

### 实现要点

| 项 | 实现 |
|---|---|
| TAP 设备创建 | `ioctl(TUNSETIFF, IFF_TAP \| IFF_NO_PI)` → 返回 fd |
| MTU | 9000 (jumbo frames)，避免大包截断 |
| 接口激活 | `ioctl(SIOCSIFFLAGS, IFF_UP \| IFF_RUNNING)` |
| 写入方式 | `O_NONBLOCK write()`，队列满时 `EAGAIN` 丢弃（不阻塞 hot loop） |
| 多 worker | `dup(fd)` 克隆 fd 给每个 worker，各持有独立 OwnedFd |
| worker 重启 | supervisor 持有 master fd，重启时 `dup()` 新 fd 传给新 worker |
| 配置 | `[tap_mirror]` section in capture TOML，由 `start.sh` 根据 `config.yaml` 生成 |

### 性能特征

| 项 | 值 |
|---|---|
| 单次 write 开销 | ~50-100 ns (内核 TAP 队列拷贝) |
| 吞吐上限 (8核) | 5-8 Gbps (受 TAP 内核队列限制) |
| 丢包处理 | O_NONBLOCK，EAGAIN 时静默丢弃 |
| Suricata 模式 | AF_PACKET workers (cluster_type: cluster_flow) |
| 延迟 | < 1ms (vs PCAP 模式 15-30s) |

## 验证

```bash
# 1. 进程日志：每 10 秒一行 metrics
#    INFO metrics rx_packets=12345678 rx_bytes=8.5GB ipc_pushed=12345670 ipc_drops=0 ...

# 2. Prometheus exporter
curl -s http://localhost:9201/metrics | grep netsentry_capture
#    netsentry_capture_rx_packets_total 12345678
#    netsentry_capture_ipc_drops_total 0
#    ...

# 3. SHM ring 文件存在
ls -l /dev/shm/netsentry/
#    cap-w0.ring  cap-w1.ring  cap-w2.ring  cap-w3.ring  （每 worker 一个）

# 4. Go agent 端读 ring（M1 端实现见 probe/agent/internal/ipc/）
```

## 单元测试

```bash
cargo test
# 包含：parser 解析 IPv4 TCP/UDP/截断；flow 表 upsert 聚合 + 过期清理
```

## 性能预算

| 阶段 | 单核预算 |
|---|---|
| AF_PACKET RX | ~30 ns（poll + 块/帧 walk） |
| L2-L4 解析 | ~40 ns |
| 流表 upsert | ~30 ns |
| nDPI 协议识别（per-flow 前 N 包） | ~200 ns（仅命中时） |
| IPC 写 | ~30 ns |
| **合计（无 nDPI）** | **~130 ns/包 → ~7-8 Mpps/核** |
| **合计（含 nDPI 均摊）** | **~160 ns/包 → ~6 Mpps/核** |

10G 64B 小包 = 14.88 Mpps，**2-3 个核能扛**；标准混合流量 1-2 个核足够。

### IPC Wire 格式 v5

| Frame 类型 | 用途 |
|---|---|
| Packet | 原始帧（snaplen 截断）+ L2/L3/L4 元数据（MAC/IP/port/proto/flags）|
| FlowSnapshot | 流终结快照：五元组 + nDPI 分类 + risk bits + L2 字段 + Host + **JA3/JA3S/DNS answers/HTTP method/status/TLS cert SHA1/TLS version** |
| Heartbeat | 每秒心跳：per-worker rx/ipc/drops 计数 + 进程健康 |
| ColumnBatch | 列式批量帧（占位）：SIMD 友好布局，单 header 多行 |

#### v5 FlowSnapshot 安全字段

```rust
FlowSnapshotV5 {
    // ... v4 字段 ...
    ja3_hash: [u8; 16],        // MD5 of JA3 client fingerprint
    ja3s_hash: [u8; 16],       // MD5 of JA3S server fingerprint
    dns_answers: [u8; 64],     // 最多 4 个 IPv4/IPv6 answer IPs
    dns_answer_count: u8,
    http_method: u8,           // 0=unknown, 1=GET, 2=POST, ...
    http_status: u16,          // HTTP response status code
    tls_cert_sha1: [u8; 20],   // first cert SHA1 (TLS 1.2)
    tls_version: u16,          // 0x0303=TLS1.2, 0x0304=TLS1.3
}
```

Agent 端 `DecodeFlowSnapshot` 按 `FrameHeader.Version` 兼容解析 v1–v5。

## 调优

| 现象 | 调整 |
|---|---|
| kernel_drops > 0 | 增大 `block_count`、降低 `block_timeout_ms`、增加 worker 数 |
| ipc_drops > 0 | 增大 `ring_capacity`；确认 agent 已启用异步 flow snapshot worker pool（`handlerPool.StartAsync`）；检查 `GOGC=400` + `GOMEMLIMIT` 是否生效（`start.sh` 自动设置）；设置 `sample_strategy: all` + `poll_idle_us: 0` 确保全量纯自旋消费 |
| CPU > 80% | 降低 `snaplen`（agent 通常只要前 256 字节）、改用 `first_n_per_flow` 采样 |
| 内存大 | 减小 `block_count` 或 `size_per_core` |

## 路线图

| 阶段 | 工作 | 单机目标 |
|---|---|---|
| **M1** ✅ | AF_PACKET v3 + mmap + 多核 fanout + SHM IPC + nDPI | 10 Gbps 稳定 |
| **M1.5** ✅ | Wire v4（L2 字段）、全流量 PCAP 存储 + .idx 索引 | 10 Gbps + 全量取证 |
| **Deep Opt P1–P5** ✅ | Shared-Nothing / Wire v5 / eBPF Pre-Filter / WAL Store / ColumnBatch | 10 Gbps 优化 |
| **AF_XDP** ✅ | AF_XDP 零拷贝后端切主路径（默认），AF_PACKET 自动降级 | 10 Gbps + 更少 CPU |
| **TAP Mirror** ✅ | 每包 write(TAP fd)，Suricata AF_PACKET workers 实时 IDS 检测 | 5-8 Gbps (8核) |
| 后续 | eBPF socket trace 做 PID 归属；启用 ColumnBatch；SIMD 解析 + cache-line 优化 | 单机峰值 25 Gbps |

更高速率：见 [路线图](../roadmap.md) 多探针横向扩展方案。

## 参考

- Linux: [`Documentation/networking/packet_mmap.rst`](https://www.kernel.org/doc/html/latest/networking/packet_mmap.html)
- Suricata af-packet runmode（同款方案的 10 年生产验证）
- aya（eBPF 后端）：https://aya-rs.dev/
- AF_XDP：https://www.kernel.org/doc/html/latest/networking/af_xdp.html
- 架构文档：[整体架构](overview.md)
