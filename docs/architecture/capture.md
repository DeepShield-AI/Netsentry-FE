# netsentry-capture

**Rust 高性能抓包 sidecar，运行在每个探针节点。**

> 状态：截至 2026-07-08，已完成 capture/agent 深度优化 Phase 1–6：Wire v5 安全字段、eBPF Pre-Filter 占位代码、Agent-Embedded Capture FFI 接口等。当前生产路径仍为 AF_PACKET v3 → SHM SPSC ring → Go agent。

## 职责

- 通过 **AF_PACKET v3** 从内核读取数据包；AF_XDP 后端已抽象占位（默认回退到 AF_PACKET）
- L2-L4 解析（链路层 / IP / TCP / UDP / ICMP）
- 流哈希 + 一致性绑核（同一五元组永远落同一 core）
- **Wire v5 IPC**：FlowSnapshot 中直接携带 JA3/JA3S/DNS answers/HTTP method/status/TLS cert SHA1/TLS version 等安全字段
- **eBPF (aya)** 预过滤占位代码：`flow_filter.bpf.c` + `FlowFilter` controller，支持 XDP/TC 挂载；默认未启用
- **Agent-Embedded Capture FFI**：`--features embedded` 编译为静态库，`probe/agent/internal/embedded/` 提供 cgo 回调接口，保留零 IPC 终极路径
- 通过 **shared memory ring** 把结构化数据吐给 `netsentry-agent` (Go)

**不做**：完整 L7 会话重组、告警匹配、持久化——这些由 Go agent 承担（见 ADR-003）。
**新增职责（Phase 2）**：在流表 drain 阶段提取 JA3/JA3S、DNS answers、HTTP method/status、TLS cert SHA1/version，并通过 Wire v5 FlowSnapshot 直接传给 agent，使 `parse_level: 0` 仍具备安全检测能力。

## 编译

```bash
cargo build --release
# 产物：target/release/netsentry-capture
```

需要 Rust 1.75+ 和 Linux 5.10+ 内核（M2 起需要 5.15+ 的 AF_XDP 改进）。

## 当前状态：M1 production path 已实现

**AF_PACKET v3 + PACKET_FANOUT_CPU + nDPI 协议识别**，目标稳定 10Gbps。

### 实现完成

| 模块 | 文件 | 内容 |
|---|---|---|
| 抓包内核接口 | `src/afpacket/mod.rs` | TPACKET_V3 mmap ring + FANOUT + 块/帧 RAII 迭代 |
| 包源抽象 | `src/source/mod.rs` | `PacketSource` trait，预留 AF_XDP 切换点 |
| L2-L4 解析 | `src/parser/mod.rs` | 零拷贝手写解析（ETH+VLAN+v4/v6+TCP/UDP/ICMP）+ FNV 流哈希 |
| 流表 | `src/flow/mod.rs` | per-core hashbrown，惰性淘汰，drain 快照；v5 安全字段提取 |
| nDPI 协议识别 | `src/ndpi/` | nDPI 4.12 FFI 调用，300+ 应用层协议分类 + 风险检测 |
| IPC | `src/ipc/{ring,wire}.rs` | mmap SHM SPSC ring + 三种 frame（Packet/FlowSnapshot/Heartbeat）；Wire v5 + ColumnBatch 占位 |
| eBPF 预过滤 | `src/ebpf/` | XDP/TC `flow_filter.bpf.c` + `FlowFilter` controller； graceful fallback |
| 全流量 PCAP | `src/storage/` | PCAP 段文件写入 + .idx 偏移索引 + janitor 回收 |
| Worker hot loop | `src/worker.rs` | OS 线程 + 钉核 + 单线程读 ring + 写 IPC + v5 字段填充 |
| FFI（Phase 6） | `src/ffi.rs`、`include/netsentry_capture.h` | C ABI exports：`init`/`register_callbacks`/`start`/`stop` |
| 控制面 | `src/main.rs` | tokio runtime + signal + 周期日志 + Prometheus exporter |
| 配置 | `src/config.rs` | toml 加载 + 校验（运行时由 start.sh 从 config.yaml 生成） |
| 指标 | `src/metrics.rs` | 原子计数 + Prometheus exposition |

### 已就位但未默认启用

| 项 | 文件 | 说明 |
|---|---|---|
| Wire v5 安全字段 | `src/ipc/wire.rs`、`src/flow/mod.rs`、`src/worker.rs` | 已在生产路径稳定运行 |
| eBPF 预过滤 | `src/ebpf/flow_filter.bpf.c`、`src/ebpf/mod.rs` | 代码完整，默认未挂载；挂载失败自动回退 |
| Agent-Embedded FFI | `src/ffi.rs`、`include/netsentry_capture.h`、`Cargo.toml[lib]` | 编译为静态库后由 cgo 调用，单进程零 IPC |
| ColumnBatch 列式 IPC | `src/ipc/wire.rs` | frame 类型与 header 定义就位 |

### 待 M2

| 项 | 文件 |
|---|---|
| AF_XDP 后端切主路径 | `src/source/mod.rs`（已抽象）、`src/xdp/`（占位） |
| eBPF socket trace 做 PID 归属 | `src/ebpf/mod.rs`（已有预过滤，待扩展 socket trace） |
| 控制 socket（运行时 reload） | `src/main.rs::control_socket` |
| BPF filter 编译 | parser/ |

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
| ipc_drops > 0 | 增大 `ring_capacity`、加快 agent 端消费 |
| CPU > 80% | 降低 `snaplen`（agent 通常只要前 256 字节）、改用 `first_n_per_flow` 采样 |
| 内存大 | 减小 `block_count` 或 `size_per_core` |

## 路线图

| 阶段 | 工作 | 单机目标 |
|---|---|---|
| **M1** ✅ | AF_PACKET v3 + mmap + 多核 fanout + SHM IPC + nDPI | 10 Gbps 稳定 |
| **M1.5** ✅ | Wire v4（L2 字段）、全流量 PCAP 存储 + .idx 索引 | 10 Gbps + 全量取证 |
| **Deep Opt P1–P6** ✅ | Shared-Nothing / Wire v5 / eBPF Pre-Filter / WAL Store / ColumnBatch / Embedded FFI | 10–40 Gbps 演进 |
| M2 | AF_XDP 后端可选；eBPF socket trace 做 PID 归属；启用 ColumnBatch | 10 Gbps + 更少 CPU |
| M3 | SIMD 解析 + cache-line 优化 | 单机峰值 25 Gbps |

更高速率：见 `docs/ROADMAP.md` 多探针横向扩展方案。

## 参考

- Linux: [`Documentation/networking/packet_mmap.rst`](https://www.kernel.org/doc/html/latest/networking/packet_mmap.html)
- Suricata af-packet runmode（同款方案的 10 年生产验证）
- aya（M2 eBPF 后端）：https://aya-rs.dev/
- AF_XDP（M2）：https://www.kernel.org/doc/html/latest/networking/af_xdp.html
- 架构文档：`../../docs/ARCHITECTURE.md`
