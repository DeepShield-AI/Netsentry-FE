# 研究课题与 TODO

> **状态**：开放研究项，尚未进入开发排期。记录讨论过的技术方向和待验证方案，
> 供后续迭代参考。最后更新：2026-06-16。

---

## 1. Store 批量写入优化（已实施 v1）

**问题**：高流量时 ClickHouse 写入跟不上，batcher 队列满溢导致大量 row 被丢弃（Dropped 计数居高不下）。

**已实施方案（2026-06-16）**：

| 优化项 | 实现 | 效果 |
|--------|------|------|
| **优先级分层队列** | High（alert/dns=65536）、Normal（http/tls/flow=16384）、Low（l2/feat=4096） | 关键数据（告警、DNS）几乎不丢 |
| **背压机制** | push 满时等待 pushTimeout（High=200ms, Normal=100ms, Low=0）再丢弃 | 吸收 CH 短暂抖动，减少无谓丢弃 |
| **并行 flush** | 每个 batcher 绑定独立 CH 连接（默认 3 连接轮转） | 消除单连接瓶颈，flush 吞吐翻倍 |
| **可观测性** | per-table drop 日志、BackpressureHits 计数、drop_rate_pct | 运维可定位哪张表在丢 |

**待研究**：

- [ ] ClickHouse async_insert 模式评估 — 服务端攒批可能进一步降低 RTT 抖动影响
- [ ] 自适应 pushTimeout — 根据近 N 秒 flush 延迟动态调节背压时长
- [ ] Ring buffer 替代 channel — 固定内存、无 GC 压力的环形缓冲区

---

## 2. DPU / 智能网卡卸载

**背景**：10 Gbps 线速下 CPU 成为瓶颈。国产 DPU（华为 SP680、中科驭数 KPU、
云脉芯联 X200）正在成熟，可将部分数据面逻辑卸载到硬件。

### 2.1 卸载候选

| 功能 | 当前实现 | DPU 卸载可行性 | 收益 |
|------|----------|----------------|------|
| **RSS / 流哈希** | AF_PACKET FANOUT_HASH | DPU 硬件 RSS + 精确 5-tuple 哈希 | 消除内核软哈希开销 |
| **VLAN/MPLS 剥离** | capture Rust 软解析 | 硬件 decap → 裸帧直接 DMA | 降低 per-pkt 解析 CPU |
| **GRE/VXLAN 隧道解封** | 尚未实现 | DPU 流表匹配 + 解封 | 数据中心东西向流量可见性 |
| **采样/镜像分流** | 全量复制 | 硬件 sFlow/镜像 + 精确流表过滤 | 降低无关流量到 host |
| **L4 流表** | per-core hashbrown | P4/eBPF 流表在 DPU 上运行 | 释放 host CPU 用于 L7 |
| **PCAP 落盘** | capture → local SSD | DPU RDMA 直写 NVMe | 减少 host 内存带宽占用 |

### 2.2 架构设想

```
NIC/DPU ──(RSS + decap + flow sampling)──▶ host memory (huge pages)
  │                                              │
  │  硬件流表：                                   │ AF_XDP / DPDK
  │  - 5-tuple → flow_hash                       ▼
  │  - 隧道解封                            capture (Rust)
  │  - 采样率控制                            └─ nDPI + PCAP + IPC
  │                                              │
  └─ 控制面 (P4Runtime / rte_flow)          agent (Go) → CH
```

### 2.3 待研究

- [ ] 华为 SP680 / 中科驭数 KPU SDK 评估 — 国产化合规要求
- [ ] DPDK vs AF_XDP 在 DPU 场景下的性能对比
- [ ] P4 流表 vs eBPF 流表 — 编程模型灵活度 vs 线速保证
- [ ] DPU 直写 NVMe (GPUDirect Storage 类似机制) 对 PCAP 落盘的加速
- [ ] 成本模型：DPU 硬件成本 vs 多核 x86 成本，10G/25G/100G 各档位

---

## 3. 全流量索引设计

**背景**：当前 `.idx` 是 per-packet 定长 32B 记录（flow_hash + offset + ts + caplen），
仅支持按 `flow_hash` 精确 seek。随着流量增长和取证需求复杂化，需要更丰富的索引能力。

### 3.1 当前索引的局限

| 查询场景 | 当前能力 | 期望 |
|----------|----------|------|
| 按 5-tuple 精确提取 | ✅ flow_hash seek | — |
| 按 IP 范围提取 | ⚠️ 全 .idx 线性扫描 | Trie / B-tree 索引 |
| 按时间窗口切片 | ⚠️ 二分搜索（ts 已排序） | 时间分片索引 |
| 按协议/端口过滤 | ❌ 需回到 ClickHouse | 位图索引 on .idx |
| 跨段文件联合查询 | ⚠️ 逐段扫描 | 全局合并索引 |

### 3.2 多级索引方案（草案）

```
Level 0 — per-segment .idx（现有）
    32B/pkt: flow_hash | offset | ts_ns | caplen

Level 1 — per-segment bloom filter (.bf)
    对 flow_hash 建 bloom filter，快速判断段中是否包含目标流
    → 跨段查询时先过滤，减少 I/O

Level 2 — per-segment IP-trie (.ipt)
    对 src_ip/dst_ip 建 PATRICIA trie
    → 支持 IP 前缀 / CIDR 范围查询而不需线性扫描

Level 3 — 全局时间索引 (global-timeline.idx)
    记录每个段文件的 [ts_min, ts_max, seg_path]
    → 时间范围查询直接定位相关段文件
```

### 3.3 待研究

- [ ] Bloom filter 大小调优 — FPR vs 内存，每段文件几十万到百万包
- [ ] IP trie 是否落盘还是启动时从 .idx 构建（cold start 时间 vs 存储）
- [ ] 写入性能影响 — Level 1/2 索引是否能在 capture 热路径中旁路构建
- [ ] 参考 Arkime 的 wise/session 索引、Zeek 的 conn.log 索引方式
- [ ] ClickHouse Projection 是否能替代部分 Level 2 需求

---

## 4. AF_XDP 零拷贝抓包

**背景**：当前使用 AF_PACKET v3 + mmap ring，内核到用户态仍有一次拷贝。
AF_XDP (XSK) 可实现真正零拷贝，预计提升 30-50% 吞吐。

### 4.1 待研究

- [ ] AF_XDP 在 umem 模式下的 zero-copy 性能基线（ixgbe / i40e / mlx5）
- [ ] 与 nDPI 集成 — nDPI 需要连续内存包，AF_XDP 的 frame 布局是否兼容
- [ ] 多队列绑核 — `XDP_REDIRECT` + `xsk_socket__create` per-queue
- [ ] 回退策略 — 不支持 XDP 的网卡自动回退 AF_PACKET
- [ ] aya (Rust eBPF) vs libbpf 直接绑定
- [ ] 国产网卡 XDP 驱动成熟度（华为 Hi1822、中科驭数）

---

## 5. eBPF 进程归属

**背景**：当前进程归属通过 `/proc` 扫描实现，存在延迟和竞态。eBPF kprobe/tracepoint
可在 socket 创建时实时关联 PID，精度更高。

### 5.1 待研究

- [ ] `kprobe:tcp_v4_connect` + `tracepoint:sock:inet_sock_set_state` 方案
- [ ] socket → flow_hash 映射表 — BPF_MAP_TYPE_LRU_HASH 大小调优
- [ ] 容器环境 — cgroup / netns 感知，映射到 Pod 粒度
- [ ] 国产内核兼容性 — 麒麟 V10 / 统信 UOS 的 BTF 支持
- [ ] 与 capture Rust 进程的通信 — perf_event_array vs ringbuf

---

## 6. 加密流量分析（ETA）

**背景**：TLS 1.3 普及后明文元数据减少。需要从加密流量的统计特征中推断应用/威胁。

### 6.1 待研究

- [ ] JA3/JA4 指纹库建设 — 已有字段，需要持续更新威胁情报库
- [ ] 包长序列 + 到达间隔（IAT）特征 — flow_features 表已有基础
- [ ] TLS 证书链分析 — 自签名检测（nDPI risk bit）、证书透明度日志交叉验证
- [ ] QUIC 特征 — 版本协商、ALPN、Initial 包大小分布
- [ ] ML 模型：CNN/LSTM on packet-level features vs 流级统计特征
- [ ] 推理延迟要求 — 100ms 内完成分类才能触发实时告警

---

## 7. 分布式多探针架构

**背景**：单机 10G 是 M3 目标，超过 10G 需要多探针横向扩展。

### 7.1 待研究

- [ ] 流量分发 — 硬件 TAP vs 软件负载均衡，保证同一流到同一探针
- [ ] 元数据聚合 — 多探针写同一 ClickHouse 集群 vs 联邦查询
- [ ] PCAP 联邦提取 — 跨探针的 flow_hash seek（已有 `/pcap/sessions` 基础）
- [ ] 集中告警去重 — 同一攻击链在多探针重复告警的关联合并
- [ ] 配置同步 — Manager 下发规则/模型到所有探针
- [ ] 时钟同步 — PTP / PPS 在分布式取证回溯中的精度要求

---

## 8. 性能基准与持续回归

**背景**：需要建立 CI 可重复的性能基线，防止优化退化。

### 8.1 待研究

- [ ] T-Rex / TRex 自动化发包 — 1G/5G/10G 标准 profile
- [ ] 关键指标自动采集 — pps、bps、丢包率、flush 延迟、drop_rate_pct
- [ ] ClickHouse 写入压测 — 模拟 N 张表并发 batch insert 的极限吞吐
- [ ] 内存预算 — 各队列 × 各优先级的内存占用上限
- [ ] 长跑稳定性 — 24h / 72h 连续运行的内存泄漏检测

---

## 优先级排序

| 优先级 | 课题 | 理由 |
|--------|------|------|
| **P0** | Store 写入优化 v2（async_insert、自适应背压） | 直接减少数据丢失 |
| **P0** | AF_XDP 零拷贝 | M3 10G 目标的关键路径 |
| **P1** | 全流量索引 Level 1-2 | 取证检索速度的核心瓶颈 |
| **P1** | eBPF 进程归属 | 替代 /proc 扫描，精度提升 |
| **P2** | DPU 卸载 PoC | 25G/100G 场景的长期方向 |
| **P2** | 加密流量分析 | 安全检测能力差异化 |
| **P3** | 分布式架构 | M5 才需要，但设计需提前 |
| **P3** | 性能基准 CI | 基础设施，越早越好 |
