# NetSentry Architecture

**Status**: 单探针纵切可运行 + 独立 Watchdog + 因果链/ML/Uplink + NetSentry 网络智能哨兵 + NetVisor 原生集成 + Suricata IDS (TAP 镜像) + SSH/Syslog/NetBIOS 审计；已完成 capture/agent 深度优化 Phase 1–5 + TAP Mirror + **IPC 丢包优化（异步 Flow Snapshot Worker Pool + Go GC 调优）**；M2 集中管控为目标态设计
**Last updated**: 2026-07-16

> **本文同时描述「目标架构」与「当前实现」。** 下面的整体形态图是 18 个月 GA 的目标态；当前真实进度要点：
> - ✅ **已实现可运行**：`probe/capture`(Rust, **AF_XDP 默认 / AF_PACKET v3 降级** + nDPI + **TAP 镜像**) → SHM IPC → `probe/agent`(Go, L7 解析 / 告警 / 异常 / 威胁情报 / 因果链 / ML 推理 / Suricata IDS / ClickHouse 入库 / 全流量 PCAP / Uplink 上传 / NetSentry 网络智能哨兵) → `probe/dashboard`(Vue, agent 内置 `/ui/` 托管，130+ 视图组件含 80 个 NetVisor 原生页面)。同时 capture 经 TAP 镜像 → Suricata AF_PACKET workers（实时 IDS）。`probe/watchdog`(Go) 独立守护进程监控存活与自动重启。单机 `install.sh` + `start.sh` 一键起。
> - 🚧 **目标态、尚未实现**：Manager 控制面、Console 多租户前端、agent↔manager 的 gRPC、Kafka 告警总线、Redis 规则缓存。这些组件下文图中标注为「(M2+ 目标)」。
> - ✅ **深度优化已落地（Phase 1–5）**：Shared-Nothing Pipeline / Wire v5 安全字段 / eBPF Pre-Filter 占位代码 / WAL 分层存储 / 列式批量 IPC 占位。生产路径为 SHM SPSC ring，Ring 消费者已增加 capture 重启自动恢复机制。
> - ✅ **AF_XDP 已切主路径**：capture 默认 `capture_mode: af_xdp`（零拷贝 XSK/UMEM），网卡/内核不支持时由 `start.sh` 与 `worker.rs` 自动降级 AF_PACKET v3。eBPF Pre-Filter 代码就位但默认未挂载。
> - ✅ **TAP 镜像已落地**：capture 将每包 write() 到 TAP 设备 `nstap0` (MTU 9000)，Suricata 以 AF_PACKET workers 模式多线程实时检测，延迟 < 1ms，吐量 5-8 Gbps。
> - ℹ️ **ML 推理为 HTTP/JSON REST**（非 gRPC）：agent `internal/ml` 以 `POST /v1/infer` 调用可选的 netsentry-ml（Python FastAPI + ONNX Runtime），默认 `ml.enabled: false`。

---

## 一、整体形态

### 1.1 当前已实现（单探针纵切 · 单机 install.sh / start.sh 一键起）

实际跑起来的就是这条纵切：Rust 抓包+nDPI → 共享内存 → Go agent → ClickHouse，
agent 同时内置托管 dashboard 并提供全流量 PCAP 取证。
watchdog 独立进程监控 capture/agent 存活并在异常时自动重启。**无 Manager / Kafka / Redis**（ml 推理为可选旁置服务，默认关闭）。

### 1.1.1 深度优化 Phase 1–5（已落地，2026-07-08）

为追求 10Gbps+ 单核吞吐、降低跨核争抢与热路径延迟，已完成五轮 capture/agent 深度优化：

| Phase | 优化项 | 关键文件 | 状态 |
|---|---|---|---|
| Phase 1 | Shared-Nothing Pipeline：每 pump 独立 `IsolatedHandler`，本地缓冲 flow 快照后批量 flush | `probe/agent/internal/pipeline/isolated.go` | ✅ 已运行 |
| Phase 2 | Wire v5：在 FlowSnapshot 中前置 JA3/JA3S/DNS answers/HTTP method/status/TLS cert SHA1/TLS version 等安全字段 | `probe/capture/src/ipc/wire.rs`、`probe/agent/internal/ipc/wire.go` | ✅ 已运行 |
| Phase 3 | eBPF Pre-Filter：XDP/TC 程序 + BPF map，内核态对已分类流计数（占位代码，未默认启用） | `probe/capture/src/ebpf/` | ✅ 代码就位 |
| Phase 4 | WAL Tiered Store：mmap 追加 WAL segment + 异步批量 flush 到 ClickHouse | `probe/agent/internal/store/wal.go` | ✅ 已运行 |
| Phase 5 | Column-Oriented Batch IPC：SIMD 友好的列式 batch frame 类型定义（占位） | `probe/capture/src/ipc/wire.rs` | ✅ 格式就位 |
| ~~Phase 6~~ | ~~Agent-Embedded Capture~~（10G 下不值得，已删除） | — | ❌ 已移除 |
| **IPC 丢包优化** | 异步 Flow Snapshot Worker Pool + Go GC 调优（`GOGC=400` / `GOMEMLIMIT` 动态计算） | `probe/agent/internal/pipeline/isolated.go`、`probe/agent/cmd/agent/main.go`、`start.sh` | ✅ 已运行 |

> 实际生产路径为 **SHM SPSC ring**，10G 场景下 IPC 开销可忽略不计。经 IPC 丢包优化后，丢包率从 21% 降至接近 0%。

### 1.1.2 运行期可靠性修复（2026-07-08）

- **Wire v5 兼容**：Go agent 的 `WireVersionCurrent` 从 4 修正为 5，否则 v5 帧会被 `ErrBadVersion` 丢弃。
- **低流量 flush**：`IsolatedHandler` 时间触发 flush 在缓冲 < 16 时改为每帧检查，避免低流量下数据长期滞留。
- **Capture 重启自动恢复**：Ring 消费者检测 `write_idx < read_idx`（生产者重置），自动把 `read_idx` 同步到 `write_idx`，无需重启 agent。

### 1.1.3 IPC 丢包优化（2026-07-16）

针对生产环境中偶发性 IPC 丢包（最高 5.3%）的根因分析与修复：

- **根因 1：Go GC 停顿**：纯自旋 pump（`poll_idle_us: 0`）占满 CPU 核心时，Go 运行时触发 GC mark-assist，pump 停顿 → SHM ring 堆满 → 丢包。低 `GOMEMLIMIT`（4GiB）使堆频繁触及软上限，runtime 近乎持续 GC。
  - **修复**：`start.sh` 动态设置 `GOGC=400`（GC 阈值放宽 4×）+ `GOMEMLIMIT`（物理内存 40%，下限 4GiB），让 GC 回到 `GOGC` 节奏而非被内存逼迫。SHM ring 为 off-heap mmap，不计入 `GOMEMLIMIT`。
- **根因 2：`OnFlowSnapshot` 重分配**：每 3 秒的 flow snapshot burst 中，`OnFlowSnapshot` 构建 `*model.Flow` 涉及大量字符串分配，在 pump goroutine 上同步执行时触发 GC mark-assist → pump 停顿 → ring 溢出。
  - **修复**：`IsolatedHandler` 将 flow 快照批量移交给异步 worker pool（`handlerPool.StartAsync`），pump 仅负责排空 ring。worker 数量按 `GOMAXPROCS/8`（4–16）配置，channel 深度 1024 批次。channel 满时安全阀回退同步处理（极罕见，仅持续 GC 期间）。

> **效果**：IPC 丢包率从 21% 降至接近 0%，偶发性突发丢包已消除。

```
                       eth0（镜像 / 被监控流量）
                            │  AF_XDP（默认）/ AF_PACKET v3（降级）+ PACKET_FANOUT（多核绑核）
                            ▼
┌──────────────────────────────────────────────────────────────────┐
│ 探针节点（单机）                                                  │
│                                                                    │
│  ┌──────────────────────────────────────────────────────────┐    │
│  │ netsentry-capture (Rust)                                   │    │
│  │   - L2-L4 零拷贝解析 + FNV 流哈希（per-core 流表）         │    │
│  │   - nDPI 协议分类：master / app / category / ndpi_risk     │    │
│  │   - Wire v5 FlowSnapshot：JA3/JA3S/DNS/HTTP/TLS 字段       │    │
│  │   - eBPF Pre-Filter 占位代码（XDP/TC + BPF map）           │    │
│  │   - TAP 镜像：每包 write(nstap0) → Suricata AF_PACKET         │    │
│  │   - 全流量 PCAP 段文件 + .idx 偏移索引（[storage] 开关）   │    │
│  └───────┬───────────────────────────────────┬────────────────┘   │
│          │ SHM ring（FlowSnapshot/Packet）    │ 写盘（storage on）  │
│          ▼                                    ▼                    │
│  ┌────────────────────────────┐     ┌───────────────────────────┐ │
│  │ netsentry-agent (Go) :7080 │     │ /var/lib/netsentry/pcap/  │ │
│  │   - L7 解析 DNS/HTTP/TLS/SSH │     │   cap-w*.pcap(.idx)       │ │
│  │   - 告警引擎 (Hyperscan)    │ 读  └────────────┬──────────────┘ │
│  │   - MAZU 异常 / 威胁情报    │◄─── /pcap/* ─────┘                │
│  │   - 因果链分析 / ML 推理    │                                   │
│  │   - Shared-Nothing per-pump pipeline                          │
│  │   - NetSentry 哨兵 (16 工具)  │                                   │
│  │   - WAL Tiered Store → ClickHouse                           │
│  │   - 批量写 / 查询 ClickHouse│                                   │
│  │   - Uplink (WAL → Server)   │                                   │
│  │   - SHM ring 消费者自动恢复（capture 重启后自愈）            │
│  │   - HTTP API + 内置 /ui 托管 dashboard (130+ 组件)          │ │
│  │   - Suricata IDS (托管子进程, TAP 镜像 + AF_PACKET workers)    │ │
│  │     → nstap0 AF_PACKET → eve.json → alert_logs → API       │ │
│  └───────┬─────────────────────────────┬────────────────────────┘ │
│                                                                    │
│  ┌────────────────────────────────────────────────────────────┐  │
│  │ netsentry-watchdog (Go) :7090                               │  │
│  │   - 监控 capture/agent 进程存活（/proc 扫描 + HTTP 探测）   │  │
│  │   - 异常自动重启（退避 + 次数限制）                          │  │
│  │   - 系统资源采集（CPU/内存/磁盘/网卡）+ 告警/持久化         │  │
│  └────────────────────────────────────────────────────────────┘  │
│                                                                    │
└──────────┼─────────────────────────────┼──────────────────────────┘
           │ 批量写 / 查询                │ HTTP :7080（API + /ui/）
           ▼                              ▼
   ┌────────────────────┐        ┌────────────────────────────────┐
   │ ClickHouse :9000   │        │ 浏览器：dashboard (Vue 3)      │
   │ session_flows 等   │        │  /ui/  含 /traffic/forensics   │
   │ （元数据 / 历史）  │        │  取证检索 + 全流量存储          │
   └────────────────────┘        └────────────────────────────────┘
```

### 1.2 目标态（M2+ 集中管控 · 18 个月 GA）

下图为目标形态。标 **(M2+)** 的组件尚未实现。capture 的 AF_XDP 已实现并作为
默认路径（eBPF Pre-Filter 代码就位、默认未挂载）。每个探针仍保留 §1.1 的本地
dashboard 与全流量 PCAP 取证，Manager/Console 在其之上做跨探针的纳管与聚合。

```
┌──────────────────────────────────────────────────────────────────┐
│              NetSentry Console (浏览器, M2+)                      │
│           Vue 3 + TS + ECharts，多租户、RBAC、审计               │
└────────────────────────┬─────────────────────────────────────────┘
                         │ HTTPS + WebSocket (REST/JSON)
                         ▼
┌──────────────────────────────────────────────────────────────────┐
│           NetSentry Manager (集中控制面, M2+)                    │
│   Go + gRPC + PostgreSQL                                         │
│   - 探针纳管、配置下发、健康监控                                 │
│   - 规则中心、威胁情报、ML 模型分发                              │
│   - 用户/角色/审计                                               │
└─────┬───────────────────┬────────────────────────┬───────────────┘
      │                   │ (M2+)                   │ (M2+)
      ▼                   ▼                        ▼
┌──────────┐      ┌──────────────┐       ┌──────────────────┐
│ClickHouse│      │ Kafka (M2+)  │       │ Redis (M2+)      │
│ Cluster  │      │ (告警/事件)  │       │ (规则缓存)       │
└─────┬────┘      └──────┬───────┘       └──────────────────┘
      │ 批量写/查询        │ 告警流
      ▼                  │
┌─────┴──────────────────┴──────────────────────────────────────┐
│         NetSentry Probe（10G 探针，每节点）                   │
│                                                                │
│  ┌────────────────────────────────────────────────────────┐  │
│  │ netsentry-capture (Rust)                               │  │
│  │   - 抓包：AF_XDP（默认）/AF_PACKET（降级）             │  │
│  │   - L2-L4 解析 + 流哈希 + nDPI 分类                    │  │
│  │   - 全流量 PCAP 段文件 + .idx 偏移索引                 │  │
│  └─────────────────────┬──────────────────────────────────┘  │
│                        │ shared memory ring                  │
│  ┌─────────────────────┴──────────────────────────────────┐  │
│  │ netsentry-agent (Go)                                   │  │
│  │   - L7 解析 (DNS/HTTP/TLS/HTTP2/QUIC) + 告警引擎      │  │
│  │   - 因果链分析 + ML 推理                              │  │
│  │   - NetSentry 哨兵 (16 工具) → DeepShield 大模型          │  │
│  │   - 批量写 ClickHouse / /pcap/* 取证 / 内置 dashboard  │  │
│  │   - Uplink: WAL 断线重传 + 配置/定价心跳              │  │
│  │   - 特征聚合 → ml (M2+)；与 Manager 心跳/配置 (M2+)    │  │
│  │   - Suricata IDS (托管子进程, TAP 镜像 + AF_PACKET workers) │  │
│  │     → nstap0 → eve.json 告警 → alert_logs → /suricata/  │  │
│  └─────────────────────┬──────────────────────────────────┘  │
│                        │ HTTP (M2+)                           │
│  ┌─────────────────────┴──────────────────────────────────┐  │
│  │ netsentry-ml (Python + ONNX Runtime, M2+)              │  │
│  │   - 应用分类、异常检测；模型版本由 Manager 推送        │  │
│  └────────────────────────────────────────────────────────┘  │
└────────────────────────────────────────────────────────────────┘
```

---

## 二、组件职责矩阵

| 组件 | 语言 | 职责 | 部署形态 |
|---|---|---|---|
| **probe/capture** | Rust | **AF_XDP（默认，零拷贝）/ AF_PACKET v3（降级）** 抓包、流哈希、L2-L4 解析、nDPI 4.12 协议识别（300+ 协议）、**TAP 镜像**→ Suricata、全流量 PCAP+`.idx` 落盘 | 探针节点单进程，绑核 |
| **probe/agent** | Go | L7 解析（DNS/HTTP/TLS/SSH/Syslog/NetBIOS）、告警引擎、因果链分析（R1-R8）、ML 推理、Suricata IDS 托管（TAP 模式）、批量入库、`/pcap/*` 取证提取、`/history/*` 检索、Uplink 上传、NetSentry 网络智能哨兵（16 工具 + Token 审计）、（M2）与 Manager 通信 | 探针节点单进程 |
| **probe/watchdog** | Go | 进程存活监控、自动重启、系统资源采集、告警通知、健康持久化 | 探针节点单进程 (:7090) |
| **probe/ml** | Python | 应用分类、异常检测推理（FastAPI + ONNX Runtime，`POST /v1/infer`） | 探针节点旁置 HTTP/JSON 服务（可选，默认关闭） |
| **manager** | Go | 多探针纳管、配置中心、规则中心、用户体系、审计 | 控制节点（HA 双活） |
| **console** | Vue 3 | 浏览器 UI | manager 内置静态文件托管 |
| **ml-train** | Python | 离线训练、模型评估、ONNX 导出 | 不上线，研发态用 |

---

## 三、关键架构决策

### ADR-001：Probe = Rust + Go + Python 三进程，不强求单二进制

**决定**：探针节点上 3 类进程（capture / agent / 可选 ml），IPC 用共享内存（capture↔agent）+ HTTP/JSON REST（agent↔ml）。

**理由**：
- Rust 是 AF_XDP / eBPF / aya 的最佳生态选择，但 GUI/HTTP/SQL 生态远弱于 Go
- Python 训练生态不可替代，推理用 ONNX Runtime 性能与 Rust 同档
- 3 进程的运维成本被 systemd unit 与 Helm 模板抹平

### ADR-002：存储 ClickHouse + PostgreSQL 双栈

**决定**：流量数据 ClickHouse（列存），配置/规则/用户/审计 PostgreSQL（事务）。

**理由**：
- SQLite 在 NetVisor 10G 场景实测崩溃，必须列存
- 配置中心需要强一致性 + 关系外键，PostgreSQL 是工业标准

### ADR-003：抓包与解析解耦，capture 只做 L2-L4

**决定**：Rust capture 不做 L7（HTTP/DNS/TLS），全部 L7 交给 Go agent。

**理由**：
- L7 解析变化频繁（新协议、新字段），Go 改起来比 Rust 快
- L2-L4 才是 10G 线速的 hot path，必须 Rust + SIMD
- 边界清晰：Rust 输出 `RawPacket{five_tuple, payload, ts, pid}`，Go 消费

**例外（已实现）**：协议分类（nDPI）跑在 capture 侧——nDPI 需要看到它分类的同一批包，
跨 IPC 边界共享 per-flow 状态很脆弱，且 nDPI 是 C 库；放在特权 capture 进程里能让 Go agent
免于 native 依赖。capture 把 `master_proto/app_proto/category/ndpi_risk` 随 `FlowSnapshot`
经 IPC 送给 agent 入库。详见 [存储设计](storage.md) §4。

### ADR-004：fork-style 重建而非 fork-then-evolve NetVisor

**决定**：NetSentry 是新仓库，从 NetVisor 选择性继承资产，不直接 fork。

**理由**：
- NetVisor 当前架构 bug 太多（每包 spawn goroutine、每包 sqlite 查告警）
- 单机假设深入骨髓，多租户/HA/集群无法平滑演化
- NetVisor v1.5 作为开源版独立维护，商业版改动不污染开源版

### ADR-005：全流量存储自研，不引入 Arkime / OpenSearch（已实现）

**决定**：PCAP 全量落盘复用 Rust capture 的 zero-copy 热路径写本地段文件 + 旁挂
`.idx` 偏移索引；检索/提取由 Go agent 的 `/pcap/*` 端点完成；元数据检索走 ClickHouse。
**不**部署 Arkime + OpenSearch（[M2 全流量实现方案](../design/m2-design.md) 路径 A 评估后放弃）。

**理由**：
- 复用已有抓包热路径，避免第二个抓包进程争网卡、避免 OpenSearch 的内存/运维负担
- Arkime 风格的「每包定长 32B 索引记录（`flow_hash`+offset+ts+caplen）」即可实现按五元组
  seek 提取，无需全文检索引擎
- 元数据检索已有 ClickHouse `session_flows`（nDPI 字段），与 `.idx` 用 `flow_hash` 串联
- 零新增外部组件：只在已有 capture/agent/ClickHouse 上加功能

**取舍**：放弃 Arkime Viewer 现成的丰富 SPI 检索 UI，改为自建 dashboard「取证检索」页
（`/traffic/forensics`）；换来部署极简与栈统一。开关 `config.yaml` 的 `pcap.enabled`。

---

## 四、数据流

### 4.1 抓包到落盘

```
NIC RX queue (RSS)
  → Rust capture per-core worker
  → 流哈希 + L4 解析 + nDPI 分类
  → shared memory ring → Go agent consumer pool
  → TAP mirror (write → nstap0) → Suricata AF_PACKET workers → eve.json → agent
  → L7 解析 (DNS/HTTP/TLS/HTTP2/QUIC 元数据)
  → 告警引擎 (内存索引 + Hyperscan)
  → 因果链分析 (攻击链路关联)
  → ML 推理 (流特征异常检测)
  → ClickHouse 批量 INSERT (每 100ms / 10k 行)
  → Uplink WAL (断线重传 → Server)
  → NetSentry 网络智能哨兵可查询以上所有数据 (通过 16 个工具函数)
```

并行地，当 `[storage].enabled` 时，capture worker 在热路径上**多写一份全流量**
（与 IPC 解耦，互不阻塞）：

```
Rust capture per-core worker（同一批包）
  → PcapWriter：写 cap-w{id}-{ms}.pcap 段文件（libpcap, LINKTYPE_ETHERNET）
  → 旁挂 cap-w{id}-{ms}.pcap.idx：每包一条定长 32B 记录
        {flow_hash:u64, offset:u64, ts_ns:u64, caplen:u32, _pad:u32}
  → 段达到 segment_bytes / segment_seconds 即轮转（.active → 封口）
  → janitor 按容量/时间回收旧段（段与 .idx 同生命周期）
```

### 4.2 告警到 Console

```
agent 告警引擎命中
  → Kafka topic: netsentry.alerts
  → Manager 告警关联引擎
  → ClickHouse alerts 表 + PostgreSQL alert_state 表
  → WebSocket 推送 Console 实时刷新
```

### 4.3 配置下发

```
Console 改规则
  → Manager API (gRPC)
  → PostgreSQL rules 表
  → 增量 diff 推送到所有 probe agent
  → agent 原子热更新内存规则索引
```

### 4.4 取证检索与全流量提取（已实现）

元数据「找会话」与磁盘「取原始包」两层，靠 `flow_hash` 串联：

```
分析师在 dashboard /traffic/forensics「取证检索」按字段查
  → agent /history/hunt 在 ClickHouse session_flows 上做
        ip/port/proto/app_proto/category/process/risk 字段过滤
  → 命中行带五元组 + flow_hash
  → 行内/批量「下载 PCAP」→ agent /pcap/session(s)
  → 对每个会话算正/反向 flow_hash，扫各段 .idx 命中记录
  → 按 offset seek .pcap、按时间合并 → 流式回传单个 .pcap
```

agent 全流量端点：`/pcap/stats`（容量/段数）、`/pcap/files`（段列表）、
`/pcap/extract`（按 IP，不依赖 ClickHouse 的兜底）、`/pcap/session`（单会话五元组双向）、
`/pcap/sessions`（多会话合并下载）。详见 [存储设计](storage.md) §7。

---

## 五、性能目标

| 维度 | M1 (1G) | M2 (5G) | M3 (10G GA) |
|---|---|---|---|
| 单探针 pps | 100k | 500k | 1.5M |
| 单探针 bps | 1 Gbps | 5 Gbps | 10 Gbps |
| 端到端告警延迟 | < 1s | < 500ms | < 200ms |
| ClickHouse 写入 | 50k/s | 200k/s | 500k/s |
| 探针节点 CPU | < 4 核 | < 8 核 | < 16 核 |
| 探针节点 RAM | < 4 GB | < 16 GB | < 32 GB |

---

## 六、参考实现

- **抓包层**：Suricata（C，eBPF/AF_PACKET v3）、Zeek（C++）
- **存储层**：ClickHouse（流量审计行业标准）、StarRocks（国产备选）
- **eBPF 库**：aya (Rust)、cilium/ebpf (Go)
- **告警匹配**：Hyperscan（Intel SIMD 多模式匹配）
- **ML 推理**：ONNX Runtime、NVIDIA Triton

---

## 七、相关文档

- [AI 能力与计费](../AI.md) — NetSentry 网络智能哨兵能力、工具集、Token 计费、API 接口
- [路线图](../roadmap.md) — 详细路线图
- [存储设计](storage.md) — nDPI 元数据存储 + 全流量 PCAP 存储/取证检索（§7）
- [M2 全流量实现方案](../design/m2-design.md) — 自研 PCAP + .idx；路径 A Arkime 已放弃
- [智能层设计](../design/intelligence-layer.md) — 实体画像/基线/IOC/LLM/RAG
- [Server 集成](../design/server-integration.md) — DeepShield 大模型对接（Uplink/配置同步/LLM 推理）
- [Transaction 因果链](../design/transaction-causal-chain.md) — 事务因果链设计
- [仪表盘架构](dashboard.md) — Dashboard 架构（含 NetVisor 80 原生页面）
- [开发指南](../development/guide.md) — 开发者指南
- [安装部署](../getting-started/installation.md) — 部署手册
