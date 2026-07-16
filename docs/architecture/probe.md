# probe/

**NetSentry 探针节点**——部署在被监控的网段。当前为可运行的**单探针自包含**形态，已完成 capture/agent 深度优化 Phase 1–5（Phase 6 已移除）+ **IPC 丢包优化**。

## 组件

| 进程 | 语言 | 路径 | 端口 | 状态 |
|---|---|---|---|---|
| `netsentry-capture` | Rust | `capture/` | SHM IPC；Prometheus :9201 | ✅ 可运行（**AF_XDP 默认** / AF_PACKET v3 降级 + nDPI + Wire v5 + **TAP 镜像** + eBPF 占位） |
| `netsentry-agent` | Go | `agent/` | :7080（HTTP + `/ui/`） | ✅ 可运行（Shared-Nothing Pipeline + WAL Store + SHM 自动恢复 + 130+ 视图组件） |
| `netsentry-watchdog` | Go | `watchdog/` | :7090（HTTP `/status`） | ✅ 可运行（进程监控 + 健康持久化 + 自动重启） |
| shared | Go | `shared/` | — | 公共库：统一配置加载 + 日志轮转 |
| dashboard | Vue 3 | `dashboard/` | 由 agent 在 `/ui/` 托管 | ✅ 可运行 |
| flowfeat | C++ | `flowfeat/` | CLI 工具 | ✅ 可运行 |
| suricata | C/Rust | `tool/suricata/` | 子进程 (TAP + AF_PACKET workers) | ✅ 可运行 (实时 IDS，5-8 Gbps) |

## 配置

所有组件共享 **`../config/config.yaml`**（统一配置文件）。启动时自动检测格式并解析。

## 数据流

```
NIC → capture (AF_XDP 默认 / AF_PACKET v3 降级 + nDPI 4.12, L2-L4 + Wire v5 安全字段)
  ├─→ SHM ring → agent
  │     → L7 解析 / 告警 / 异常检测 / 威胁情报 / 因果链 / ML 推理 → WAL Store → ClickHouse
  │     → 全流量 PCAP 落盘（段轮转 + .idx 偏移索引）
  │     → NetSentry 网络智能哨兵（16 工具）→ DeepShield 大模型（统一推理）
  │     → Uplink（WAL 断线重传 + 配置同步 + Token 定价心跳）
  │     → HTTP API (:7080) → dashboard (/ui/, 130+ 组件含 80 NetVisor 原生页面)
  │
  └─→ TAP 镜像 (write → nstap0, MTU 9000)
        → Suricata 7.0.8 AF_PACKET workers (多线程实时 IDS, 5-8 Gbps)
        → eve.json 告警 → Go Agent eve ingestor → ClickHouse alert_logs 表
        → 规则自动更新 (suricata-update, 每 24h) + SIGUSR2 热重载
        → API: /suricata/status

封存 PCAP 段 → flowfeat（数值特征向量）→ ClickHouse flow_features 表
            → Zeek 7.0.3（结构化协议日志）→ ClickHouse zeek_* 表 → Dashboard /traffic/zeek/

watchdog（独立进程）→ 监控 capture/agent 存活
        → 自动重启 + 告警
        → 刮取 agent /stats 数据 → 写入 ClickHouse probe_health 表
        → 系统资源采集（CPU/内存/磁盘/网卡）
```

## 深度优化 Phase 1–5

| Phase | 名称 | 关键改动 | 状态 |
|---|---|---|---|
| Phase 1 | Shared-Nothing Pipeline | 每 SHM pump 一个 `IsolatedHandler`，本地缓冲 flow 快照，批量 flush 到共享 Dispatcher | ✅ 已运行 |
| Phase 2 | Wire v5 结构化提取 | FlowSnapshot 携带 JA3/JA3S/DNS answers/HTTP method/status/TLS cert/version | ✅ 已运行 |
| Phase 3 | eBPF Pre-Filter | XDP/TC + BPF map 内核态对已分类流计数，默认未启用 | ✅ 代码就位 |
| Phase 4 | WAL Tiered Store | mmap 追加 WAL segment，异步批量 flush 到 ClickHouse | ✅ 已运行 |
| Phase 5 | Column-Oriented Batch IPC | 列式 batch frame 类型定义，SIMD 友好 | ✅ 格式就位 |
| **TAP Mirror** | Suricata TAP 高速检测 | 每包 write(TAP fd)，Suricata AF_PACKET workers 实时 IDS | ✅ 已运行 |
| **IPC 丢包优化** | 异步 Flow Snapshot Worker Pool + Go GC 调优 | pump 将 flow 快照移交给独立 worker goroutine；`GOGC=400` + `GOMEMLIMIT` 动态计算 | ✅ 已运行 |
| ~~Phase 6~~ | ~~Agent-Embedded Capture~~ | 10G 下不值得，已删除 | ❌ 已移除 |

## 运行期可靠性

- **Wire v5 兼容**：Go agent 已支持最高 v5，自动向后兼容 v1–v4。
- **低流量 flush**：`IsolatedHandler` 在缓冲 < 16 条时逐帧检查 2 ms 超时，保证低流量实时性。
- **Capture 重启自愈**：SHM ring 消费者在检测到 capture 重置 `write_idx` 后，自动把 `read_idx` 同步到当前写位置，无需重启 agent。
- **异步 Flow Snapshot 处理**：pump 将 flow 快照批量移交给独立 worker goroutine（`handlerPool.StartAsync`），避免 `OnFlowSnapshot` 中的重分配在 pump 上触发 GC mark-assist 停顿 → ring 溢出。worker 数量按 `GOMAXPROCS/8`（4–16）配置，channel 深度 1024 批次，满时安全阀回退同步处理。
- **Go GC 调优**：`start.sh` 动态设置 `GOGC=400` + `GOMEMLIMIT`（物理内存 40%，下限 4GiB），减少 GC 频率，避免纯自旋 pump 占满核心时触发周期性 GC-assist 停顿 → ring 堆满丢包。SHM ring 为 off-heap mmap，不计入 `GOMEMLIMIT`。

> **IPC 丢包优化效果**：经异步 worker pool + GC 调优后，IPC 丢包率从 21% 降至接近 0%，偶发性突发丢包（原最高 5.3%）已消除。

## 性能

| 维度 | 指标 | 来源 |
|---|---|---|
| Capture 单核（无 nDPI） | ~7–8 Mpps | AF_PACKET v3 + 手写 L2-L4 解析 |
| Capture 单核（含 nDPI 均摊） | ~6 Mpps | 流表 upsert ~30 ns + nDPI 前 N 包 ~200 ns |
| Agent 单 pump 混合流量 | ~25–40 Mpps / 60–96 Gbps（300B 均包） | Shared-Nothing + IsolatedHandler |
| Agent 5 pump 并行混合流量 | ~25–40 Mpps（当前），~50–80 Mpps（Phase 1 目标） | `docs/architecture/TODO-capture.md` |
| IPC 开销 | ~30 ns/pkt | mmap SHM SPSC ring（不成为 10G 瓶颈） |
| 10G 小包线速 | 14.88 Mpps | 约 2–3 capture 核即可扛住 |
| 端到端告警延迟 | < 1s（M1 目标） | 告警引擎内存索引 + 限流 |

> 注：以上为设计目标与理论预算，具体实测值依赖网卡、混合流量比例、parse_level 配置。

## 日志

日志统一写入 `../log/YYYY-MM-DD/component-HHMMSS.log`（按天分文件夹，文件名带时间戳）。

## 相关文档

- 一键起整套：`sudo bash start.sh`（详见 [安装指南](../getting-started/installation.md)）
- 抓包引擎：[netsentry-capture](capture.md)
- 数据代理：[netsentry-agent](agent.md)
- ML 推理服务：netsentry-ml（Python FastAPI + ONNX Runtime，现阶段为可选旁置服务，默认 `ml.enabled: false`）
- Suricata IDS 集成：`tool/suricata/`（源码 + 构建脚本），运行时由 agent `internal/suricata/` 托管
- 架构设计：[整体架构](overview.md)
