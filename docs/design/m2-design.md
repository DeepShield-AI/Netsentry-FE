# M2 实现方案 — 全流量存储与取证检索（自研 PCAP + .idx）

> **核心思路**：全流量 PCAP 落盘复用 Rust capture 的 zero-copy 热路径，旁挂定长
> `.idx` 偏移索引；元数据检索走 ClickHouse，提取/下载与检索 UI 由 Go agent +
> dashboard 完成。**不引入 Arkime / OpenSearch。**

---

## 背景：曾评估的 Arkime 方案（已放弃）

早期方案（路径 A）拟引入 **Arkime + OpenSearch** 做 PCAP 落盘与检索。评估后放弃，
直接落地下面的自研方案——复用 Rust capture 的 zero-copy 热路径写 PCAP，零外部依赖。
此处保留两者对照作为设计取舍记录。

| 能力 | 路径 A（Arkime+OpenSearch，已放弃） | 实际实现（已上线） |
|---|---|---|
| PCAP 落盘 | Arkime Capture (C) 独立 socket | **Rust capture `src/pcap.rs`**：每 worker 一个滚动段文件，复用抓包热路径 |
| 会话索引 | OpenSearch 全文索引 | **旁挂 `.idx` 偏移索引**：每包一条定长 32B 记录（`flow_hash`+offset+ts+caplen），按 `flow_hash` seek |
| 元数据检索 | Arkime Viewer SPI | **ClickHouse `session_flows`**（nDPI 元数据）+ agent `/history/hunt` 字段检索 |
| 提取/下载 | Arkime `/api/sessions/pcap` | **agent `/pcap/session`、`/pcap/sessions`（批量合并）、`/pcap/extract`（按 IP）** |
| 检索 UI | Arkime Viewer (:8005) | **dashboard 合并页 `/traffic/forensics`**：「取证检索」+「存储与段文件」双 Tab |
| 额外组件 | OpenSearch + Arkime ×2 进程 | **无**（仅 capture + agent + ClickHouse，已有栈） |

**桥梁**：`flow_hash`（方向敏感 FNV-1a）。ClickHouse 每行带它，`.idx` 也按它建索引，
所以「按元数据查到的会话」能精确映射回「磁盘段文件里的包」。详见 `docs/STORAGE.md`
§7 与 `probe/capture/src/pcap.rs` 头部注释。

开关：`capture.toml [storage].enabled`；关闭时无任何落盘开销，检索页仍可查元数据但无包可提。

---

## 一、系统架构

**全流量 PCAP 写入复用 Rust capture 的 zero-copy 热路径**，旁挂 Arkime 风格的
`.idx` 偏移索引；元数据检索走 ClickHouse；检索/提取由 Go agent 的 `/pcap/*`、
`/history/hunt` 完成；UI 是 dashboard 合并页 `/traffic/forensics`。
**无 Arkime、无 OpenSearch、零新增进程。**

```
                       eth0（镜像 / 被监控流量）
                            │  AF_PACKET v3 + PACKET_FANOUT
                            ▼
  ┌──────────────────────────────────────────────────────────────┐
  │ SiteGuard Capture (Rust)                                       │
  │   • L2-L4 零拷贝解析 + FNV 流哈希(flow_hash) + per-core 流表   │
  │   • nDPI 协议分类：master / app / category / ndpi_risk         │
  │   • 全流量 PCAP 段文件 cap-w*.pcap  + .idx 偏移索引（可选开关）│
  └──────┬──────────────────────────────────────┬─────────────────┘
         │ SHM ring（FlowSnapshot/Packet）       │ 写盘（[storage].enabled）
         ▼                                       ▼
  ┌────────────────────────────┐      ┌──────────────────────────────┐
  │ SiteGuard Agent (Go) :7080 │      │ /var/lib/siteguard/pcap/     │
  │   • L7 解析 / 告警 / 异常   │ 读   │   cap-w{id}-{ms}.pcap(.idx)  │
  │   • 批量写 / 查询 ClickHouse│◄──── │   每包 32B 定长索引记录       │
  │   • /history/hunt 字段检索  │/pcap/*   {flow_hash,offset,ts,len} │
  │   • /pcap/session(s) 提取   │      └──────────────────────────────┘
  │   • 内置 /ui 托管 dashboard │
  └──────┬───────────────────────────────┬───────────────────────────┘
         │ 批量写 / 查询                  │ HTTP :7080（API + /ui/）
         ▼                                ▼
  ┌────────────────────┐        ┌────────────────────────────────────┐
  │ ClickHouse :9000   │        │ 浏览器：dashboard /ui/             │
  │ session_flows 等   │        │   /traffic/forensics               │
  │ （元数据 / 历史）  │◄─查询──│   「取证检索」Tab + 「全流量存储」Tab│
  └────────────────────┘        └────────────────────────────────────┘

  桥梁：flow_hash（方向敏感 FNV-1a）。ClickHouse 每行 + .idx 每条都带它，
  所以「按元数据查到的会话」能精确映射回「磁盘段文件里的包」。
```

---

## 二、关键实现点

| 模块 | 位置 | 要点 |
|---|---|---|
| PCAP 写入 | `probe/capture/src/pcap.rs` | 每 worker 一个 `PcapWriter`，热路径写 `cap-w{id}-{ms}.pcap` 段文件（libpcap, LINKTYPE_ETHERNET）；按 `segment_bytes`/`segment_seconds` 轮转，`.active` 后缀标识在写段，janitor 按容量/时间回收 |
| 偏移索引 | `probe/capture/src/pcap.rs` | 段旁挂 `.idx`，每包一条定长 **32B**：`{flow_hash u64, offset u64, ts_ns u64, caplen u32, _pad u32}`（全小端），与段同生命周期 |
| 字段检索 | `probe/agent/internal/store/clickhouse_query_history.go` · `HuntFlows` | 在 `session_flows` 上按 ip / port / proto / app_proto / category / process / risk 过滤 |
| 检索端点 | `probe/agent/cmd/agent/history_handlers.go` | `GET /history/hunt` |
| 提取端点 | `probe/agent/cmd/agent/pcap_handlers.go` | `/pcap/stats`、`/pcap/files`、`/pcap/extract`（按 IP）、`/pcap/session`（单会话双向）、`/pcap/sessions`（多会话合并下载） |
| 检索 UI | `probe/dashboard/src/views/ForensicsView.vue` | 合并页 `/traffic/forensics`，双 Tab：`HuntView`（取证检索）+ `TrafficStorageView`（存储与段文件） |
| 配置开关 | `capture.toml [storage]` | `enabled` / `dir` / `segment_mb` / `segment_seconds` / 保留策略 |

---

## 三、数据流（取证检索 → 提取）

```
dashboard /traffic/forensics「取证检索」按字段查
  → GET /history/hunt（ClickHouse session_flows 字段过滤）
  → 命中行带五元组 + flow_hash
  → 行内 / 批量「下载 PCAP」
  → GET /pcap/session(s)：对每个会话算正/反向 flow_hash，
     扫各段 .idx 命中记录 → 按 offset seek .pcap → 按时间合并 → 流式回传单个 .pcap
```

桥梁是 `flow_hash`：`session_flows` 每行与每条 `.idx` 记录都带它，所以元数据命中能精确
映射回磁盘段文件里的包。搜元数据不依赖存储；下载包需要 `[storage].enabled`。

---

## 四、详细文档

- `docs/STORAGE.md` §7 — 全流量 PCAP 存储与取证检索的完整设计（写/读路径、`.idx` 记录布局、依赖边界）
- `docs/ARCHITECTURE.md` ADR-005 + §4.1 / §4.4 — 架构决策与数据流
- `probe/capture/src/pcap.rs` 头部注释 — 段文件与 `.idx` 的权威定义
