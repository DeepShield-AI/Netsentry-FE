# PCAP 全流量存储架构设计

> 状态：**已实现** — 核心索引体系 + 多机联邦提取 + NetSentry 网络智能哨兵集成（`list_pcap_segments` + `analyze_pcap_*` 工具）

## 0. 核心概念：写入单元 vs 查询单元

```
写入单元 = Segment（时间切片，顺序 I/O，高吞吐）
查询单元 = Session / Flow（五元组生命周期，用户关心的最小粒度）
```

**用户从不关心"段"**，用户关心的查询维度有多个层级：

### 查询维度层级

```
┌──────────────────────────────────────────────────────────────────────────┐
│                        用户视角的查询维度                                  │
├──────────┬───────────────────────────────────────────────────────────────┤
│ 维度     │ 用户问题示例                                                   │
├──────────┼───────────────────────────────────────────────────────────────┤
│ Session  │ "给我 10.0.0.5:443 的这个 TCP 连接的所有包"                    │
│          │ "过去 1 小时 HTTP session 列表"                                │
├──────────┼───────────────────────────────────────────────────────────────┤
│ Transact │ "这个 HTTP session 里的第 3 个 request-response 对"            │
│ ion      │ "query example.com 的 DNS 请求-应答"                          │
│          │ 注: 一个 session 可能包含数百个 transaction (HTTP keep-alive)   │
├──────────┼───────────────────────────────────────────────────────────────┤
│ Object / │ "那个被下载的 malware.exe"                                    │
│ File     │ "过去 24h 所有传输的 PDF 文件"                                 │
│          │ 注: 从 session 的 payload 中 carve 出的文件                    │
├──────────┼───────────────────────────────────────────────────────────────┤
│ Alert /  │ "触发这条 IDS 告警的那个包"                                    │
│ Event    │ "所有命中 CVE-2024-XXXX 规则的 session"                       │
├──────────┼───────────────────────────────────────────────────────────────┤
│ Host /   │ "10.0.0.5 这台机器过去 1 小时做了什么"                         │
│ Endpoint │ "连接过 8.8.8.8 的所有主机"                                   │
├──────────┼───────────────────────────────────────────────────────────────┤
│ Artifact │ "使用这个 JA3 指纹的所有 TLS 连接"                            │
│          │ "访问过 *.evil.com 域名的所有 DNS 查询"                        │
│          │ "包含这个 X.509 证书的 TLS session"                           │
├──────────┼───────────────────────────────────────────────────────────────┤
│ Time     │ "给我 23:05:00 - 23:05:30 之间的所有原始流量"                  │
│ Slice    │ （调试/复现用，不按 session 过滤）                              │
└──────────┴───────────────────────────────────────────────────────────────┘
```

### 维度间关系

```
Packet ──∈── Session ──∈── Host/Endpoint
              │
              ├── Transaction (HTTP req-resp, DNS query-answer)
              │       │
              │       └── Object/File (carved from payload)
              │
              └── Alert/Event (IDS rule match at specific packet)
              │
              └── Artifact (JA3, cert, domain, URI, ...)
```

### 索引策略

| 维度 | 索引实现 | 存储位置 |
|------|----------|----------|
| **Session** | Session 表 (5-tuple + time + stats) | ClickHouse / SQLite |
| **Transaction** | Transaction 表 (session_id + seq + type + detail) | ClickHouse（现有 dns_tx / http_tx 表） |
| **Object/File** | Files 表 (session_id + filename + mime + hash) | ClickHouse（Zeek files.log 已有） |
| **Alert** | Alerts 表 (session_id + rule + severity + pkt_offset) | ClickHouse（现有 alerts 表） |
| **Host** | 不单独建表；通过 Session 表的 src_ip/dst_ip 聚合 | — |
| **Artifact** | Artifacts 表 或 Session 扩展字段 (ja3, sni, cert_hash) | ClickHouse |
| **Time Slice** | Segment Manifest (ts_start/ts_end per segment) | SQLite manifest.db |

### 核心洞察

**Session 是中心节点** — 几乎所有其他维度都关联到 Session：

```
Transaction.session_id → Session
Object.session_id      → Session
Alert.session_id       → Session
Artifact.session_id    → Session
Host                   → 通过 Session.src_ip / dst_ip 聚合
```

所以设计原则是：
- **写路径**：按时间切段（write-optimized，顺序 I/O）
- **读路径**：以 Session 为中心索引，其他维度挂载在 Session 上
- **桥梁**：Session.segment_ids + .idx → 精确定位原始包
- **丰富度**：Transaction / Object / Alert / Artifact 表提供多维检索入口，但最终都回到 Session → PCAP

这和 Arkime (Moloch) 的 SPI (Session Profile Index) + Tags 是同一思路。
Zeek 的 conn.log = Session，http.log = Transaction，files.log = Object，这些天然对应。

---

## 1. 现状与问题

### 1.1 当前实现

```
/var/lib/netsentry/pcap/
├── cap-w0-1718000000000.pcap          # 已封口段
├── cap-w0-1718000000000.pcap.idx      # 五元组偏移索引
├── cap-w1-1718000300000.pcap.active   # 正在写入
├── cap-w1-1718000300000.pcap.idx
└── ...（可能数千个文件平铺）
```

- **切割方式**：`segment_mb`（默认 256MB）或 `segment_seconds`（默认 300s）先到即轮转
- **索引**：每段旁挂 `.idx`（32 字节定长记录：flow_hash + offset + ts_ns + caplen）
- **回收**：janitor 按总容量 FIFO + retention_seconds 时间淘汰
- **查询**：agent 线性扫描所有 `.idx` 文件找命中的 flow_hash

### 1.2 问题

| # | 问题 | 影响 |
|---|------|------|
| 1 | **平铺目录** — 所有段文件堆在一个目录 | 文件数到达万级时 readdir/stat 性能退化 |
| 2 | **无段目录** — 没有按时间分层 | 无法快速定位某时间范围的段 |
| 3 | **无段元数据** — 不知道每段覆盖 [ts_start, ts_end] | 查某时刻必须打开所有 .idx |
| 4 | **仅五元组精确匹配** — 不支持子网/前缀/协议过滤 | Dashboard 按 /24 网段搜索需全量扫描 |
| 5 | **无段清单** — 没有集中注册表 | 段被删后无历史记录；跨组件感知段状态困难 |
| 6 | **无压缩** — 原始 PCAP 不压缩 | 磁盘空间利用率低（典型压缩比 2-4x） |
| 7 | **命名不含时间范围语义** — epoch_ms 是段"开始写"的瞬间 | 解析文件名才能推断时间，且无结束时间 |
| 8 | **flowfeat/Zeek 如何定位封存段** — 靠扫描 .pcap 无 .active 后缀 | 缺少显式 "段已就绪" 事件通知 |

---

## 2. 设计目标

1. **O(1) 时间范围定位**：给定 [t1, t2]，立即知道哪些段与之重叠
2. **分层目录结构**：单目录文件数 ≤ 数百
3. **段元数据清单**：集中可查询的段注册表（谁、何时、多大、哈希）
4. **多级索引**：全局时间索引 → 段级五元组索引 → 包偏移
5. **可选压缩**：封口后可 zstd 压缩归档
6. **事件驱动**：段封口后触发下游（flowfeat / Zeek）
7. **向后兼容**：现有 `.idx` 格式保留；新增层在其上

---

## 3. 目录结构

```
/var/lib/netsentry/pcap/
├── manifest.db                        # SQLite 段清单（轻量、单文件、事务安全）
├── active/                            # 正在写入的段（worker 独占）
│   ├── w0-current.pcap
│   └── w1-current.pcap
├── 2025/
│   └── 06/
│       └── 15/
│           ├── 23/                    # 小时目录
│           │   ├── seg-20250615T230000-20250615T230500-w0.pcap
│           │   ├── seg-20250615T230000-20250615T230500-w0.pcap.idx
│           │   ├── seg-20250615T230500-20250615T231000-w1.pcap
│           │   ├── seg-20250615T230500-20250615T231000-w1.pcap.idx
│           │   └── ...
│           └── ...
│       └── ...
└── ...
```

### 3.1 命名规范

```
seg-{ts_start}-{ts_end}-w{worker_id}.pcap[.zst]
```

- `ts_start` / `ts_end`：段内首包/末包的 UTC 时间，格式 `YYYYMMDDTHHmmss`
- `worker_id`：写入该段的 capture worker 编号
- `.zst`：可选 zstd 压缩后缀（归档模式）

### 3.2 分层逻辑

| 层级 | 路径 | 文件数上限 |
|------|------|-----------|
| 年 | `2025/` | 1-2 |
| 月 | `2025/06/` | 12 |
| 日 | `2025/06/15/` | 31 |
| 时 | `2025/06/15/23/` | ≈ 12×N_workers（5min段，1小时12段/worker） |

典型 4-worker 部署：每小时目录 ≈ 48 段文件 + 48 idx 文件 = 96 个条目。

---

## 4. 段清单（Manifest）

### 4.1 选型：SQLite

理由：
- 单文件、零运维、事务安全
- 支持 SQL 时间范围查询
- capture（Rust）和 agent（Go）均有成熟驱动
- 不依赖外部服务（ClickHouse 可能未启用）

### 4.2 表结构

```sql
CREATE TABLE segments (
    id          INTEGER PRIMARY KEY AUTOINCREMENT,
    worker_id   INTEGER NOT NULL,
    ts_start_ns INTEGER NOT NULL,  -- 段内首包内核时间戳（ns）
    ts_end_ns   INTEGER NOT NULL,  -- 段内末包内核时间戳（ns）
    path        TEXT NOT NULL,     -- 相对于 pcap.dir 的路径
    bytes       INTEGER NOT NULL,  -- 段文件大小
    packets     INTEGER NOT NULL,  -- 段内包数
    sealed_at   INTEGER NOT NULL,  -- 封口 Unix 时间戳(s)
    compressed  INTEGER NOT NULL DEFAULT 0,  -- 0=raw, 1=zstd
    idx_bytes   INTEGER NOT NULL DEFAULT 0,  -- .idx 文件大小
    -- 下游处理状态
    flowfeat_done INTEGER NOT NULL DEFAULT 0,
    zeek_done     INTEGER NOT NULL DEFAULT 0,
    -- 统计信息（封口时一次性写入）
    unique_flows  INTEGER NOT NULL DEFAULT 0,  -- 段内不重复五元组数
    UNIQUE(path)
);

CREATE INDEX idx_segments_time ON segments(ts_start_ns, ts_end_ns);
CREATE INDEX idx_segments_sealed ON segments(sealed_at);
CREATE INDEX idx_segments_pending_flowfeat ON segments(flowfeat_done) WHERE flowfeat_done = 0;
CREATE INDEX idx_segments_pending_zeek ON segments(zeek_done) WHERE zeek_done = 0;
```

### 4.3 使用场景

| 操作 | SQL |
|------|-----|
| 时间范围查段 | `SELECT * FROM segments WHERE ts_end_ns >= ? AND ts_start_ns <= ? ORDER BY ts_start_ns` |
| flowfeat 待处理 | `SELECT * FROM segments WHERE flowfeat_done=0 AND sealed_at>0 ORDER BY ts_start_ns LIMIT 5` |
| Zeek 待处理 | `SELECT * FROM segments WHERE zeek_done=0 AND sealed_at>0 ORDER BY ts_start_ns LIMIT 5` |
| 容量回收（FIFO） | `SELECT id,path,bytes FROM segments ORDER BY ts_start_ns ASC` |
| Dashboard 统计 | `SELECT COUNT(*), SUM(bytes), MIN(ts_start_ns), MAX(ts_end_ns) FROM segments` |

---

## 5. Session 索引体系（核心）

### 5.1 为什么以 Session 为查询单元

| 方案 | 写入 | 查询 | 问题 |
|------|------|------|------|
| 按 flow 存 PCAP | 每 flow 一个文件 | 直接读 | 百万并发 flow = 百万 open fd，随机 I/O，不可行 |
| 按时间段存 PCAP | 顺序写，高吞吐 | 需索引桥接 | 查 session 需跨段拼接 |
| **时间段存 + Session 索引** | 顺序写 | Session → 段+偏移 | ✓ 兼顾写性能和查询语义 |

结论：**PCAP 仍按时间段存储（写入单元），但建立以 Session 为核心的索引（查询单元）**。

### 5.2 什么是 Session

```
Session = 一个完整的网络会话（五元组 + 时间生命周期）

标识: session_id = hash(src_ip, dst_ip, src_port, dst_port, proto, first_pkt_ts)
      或直接用 capture 侧的 flow_id（流表条目 ID）

属性:
  - 五元组: src_ip, dst_ip, src_port, dst_port, proto
  - 时间: first_pkt_ts, last_pkt_ts, duration
  - 统计: packets_orig, packets_resp, bytes_orig, bytes_resp
  - 协议: service (HTTP/DNS/TLS/SSH/...)  — 来自 nDPI
  - 状态: conn_state (S0/S1/SF/REJ/...)
  - 存储引用: [(segment_id, offset, caplen), ...] — 这个 session 的包在哪
```

### 5.3 索引分层

```
┌─────────────────────────────────────────────────────────────┐
│  Layer 1: Session Table (ClickHouse / SQLite)               │
│  "过去1小时 HTTP session 列表" → session 元数据              │
│  "10.0.0.5 参与的所有 session" → session 列表               │
│                                                             │
│  字段: session_id, 5-tuple, time_range, stats, service      │
├─────────────────────────────────────────────────────────────┤
│  Layer 2: Packet Reference Table                            │
│  "session_id=X 的所有原始包" → (segment_id, offset, caplen) │
│                                                             │
│  用途: 从 session 还原 PCAP，精确 seek 提取                  │
├─────────────────────────────────────────────────────────────┤
│  Layer 3: Segment Manifest                                  │
│  segment_id → 物理文件路径、时间范围、大小                     │
│                                                             │
│  用途: 段生命周期管理、回收、下游调度                          │
└─────────────────────────────────────────────────────────────┘
```

### 5.4 Session Table 设计

```sql
-- ClickHouse（有 CH 时用，支持大规模分析）
CREATE TABLE IF NOT EXISTS netsentry.sessions (
    tenant_id      LowCardinality(String),
    probe_id       LowCardinality(String),
    session_id     UInt64,              -- FNV-1a(5-tuple + first_ts)
    flow_hash      UInt64,              -- FNV-1a(5-tuple) 方向无关
    src_ip         IPv6,
    src_port       UInt16,
    dst_ip         IPv6,
    dst_port       UInt16,
    proto          UInt8,
    service        LowCardinality(String),  -- nDPI 识别
    first_pkt_ts   DateTime64(3),
    last_pkt_ts    DateTime64(3),
    duration_ms    UInt64,
    packets_orig   UInt64,
    packets_resp   UInt64,
    bytes_orig     UInt64,
    bytes_resp     UInt64,
    conn_state     LowCardinality(String),
    -- PCAP 引用：该 session 跨越了哪些段（可能多个）
    segment_ids    Array(UInt64),
    packet_count   UInt64               -- 总包数（用于判断是否值得提取）
)
ENGINE = MergeTree
PARTITION BY (tenant_id, toYYYYMM(first_pkt_ts))
ORDER BY (tenant_id, probe_id, first_pkt_ts, session_id);

-- 常用查询索引
CREATE INDEX idx_sessions_src ON sessions(src_ip) TYPE bloom_filter;
CREATE INDEX idx_sessions_dst ON sessions(dst_ip) TYPE bloom_filter;
CREATE INDEX idx_sessions_service ON sessions(service) TYPE set(0);
```

```sql
-- SQLite（无 CH 时降级用，或作为本地快速缓存）
CREATE TABLE sessions (
    session_id   INTEGER PRIMARY KEY,
    flow_hash    INTEGER NOT NULL,
    src_ip       TEXT NOT NULL,
    src_port     INTEGER NOT NULL,
    dst_ip       TEXT NOT NULL,
    dst_port     INTEGER NOT NULL,
    proto        INTEGER NOT NULL,
    service      TEXT,
    first_pkt_ns INTEGER NOT NULL,
    last_pkt_ns  INTEGER NOT NULL,
    packets_orig INTEGER DEFAULT 0,
    packets_resp INTEGER DEFAULT 0,
    bytes_orig   INTEGER DEFAULT 0,
    bytes_resp   INTEGER DEFAULT 0,
    conn_state   TEXT
);
CREATE INDEX idx_sess_time ON sessions(first_pkt_ns, last_pkt_ns);
CREATE INDEX idx_sess_src ON sessions(src_ip);
CREATE INDEX idx_sess_dst ON sessions(dst_ip);
CREATE INDEX idx_sess_service ON sessions(service);
```

### 5.5 Packet Reference Table

```sql
-- 每个 session 的每个包在段文件中的物理位置
-- 这是将 session (逻辑) 映射回 segment (物理) 的桥梁
CREATE TABLE packet_refs (
    session_id  INTEGER NOT NULL,
    segment_id  INTEGER NOT NULL,
    offset      INTEGER NOT NULL,   -- 包在 .pcap 中的字节偏移
    ts_ns       INTEGER NOT NULL,   -- 包时间戳
    caplen      INTEGER NOT NULL,   -- 包长度
    PRIMARY KEY (session_id, ts_ns, offset)
);
CREATE INDEX idx_pktref_segment ON packet_refs(segment_id);
```

**注意**：这个表可能非常大（每个包一条记录）。两种策略：

| 策略 | 适用场景 | 存储开销 |
|------|----------|----------|
| **全量记录** | 精确到包级别提取 | ~24 bytes/packet（大） |
| **段级引用** | 只记 session 跨了哪些段 + 段内 .idx 定位 | ~8 bytes/segment（小） |

推荐 **混合**：Session 表记 `segment_ids` 列表，精确包定位仍用现有 `.idx` 文件：

```
Session 提取流程:
1. SELECT segment_ids FROM sessions WHERE session_id = X
2. 对每个 segment_id → 查 manifest 得文件路径
3. 打开对应 .idx 文件，扫描 flow_hash 匹配的记录 → 得 offset 列表
4. Seek .pcap 读取包
```

这样 **不需要** packet_refs 巨表，仅用 Session 表 + 现有 .idx 即可完成精确提取。

### 5.6 查询流程对比

#### 场景 A：提取某 Session 的完整 PCAP

```
现状:
  1. 用户给出 5-tuple
  2. 遍历整个 pcap/ 目录所有 .idx 文件
  3. 每个 .idx 全量扫描找 flow_hash 匹配
  4. 汇总所有命中偏移 → 读包
  → 段数多时 O(N_segments × packets_per_segment)

新设计:
  1. 用户给出 5-tuple 或 session_id
  2. SELECT segment_ids FROM sessions WHERE session_id = ?
     → 得到该 session 跨越的 2-3 个段 ID
  3. 仅扫描这 2-3 个 .idx 文件
  4. 匹配 flow_hash → 偏移 → 读包
  → O(session 跨越的段数 × 该段中该 flow 的包数)
```

#### 场景 B：查找某 IP 的所有 Session

```
现状:
  无此能力。只能全量扫描 .idx（flow_hash 无法反推 IP）

新设计:
  SELECT * FROM sessions
  WHERE src_ip = '10.0.0.5' OR dst_ip = '10.0.0.5'
  ORDER BY first_pkt_ts DESC
  LIMIT 100
  → 直接返回 session 列表（含时间、协议、字节数）
  → 用户选择某 session → 走场景 A 提取 PCAP
```

#### 场景 C：某时间段的流量概览

```
新设计:
  SELECT service, COUNT(*), SUM(bytes_orig+bytes_resp)
  FROM sessions
  WHERE first_pkt_ts BETWEEN '2025-06-15 23:00' AND '2025-06-15 23:30'
  GROUP BY service
  → 直接展示协议分布
```

### 5.7 Session 何时写入

Session 索引由 **agent** 维护（不是 capture）：

```
capture:
  - 写 PCAP 段 + .idx（热路径，不做复杂逻辑）
  - 流表到期/轮转时，通过 IPC 将 FlowRecord 推给 agent

agent:
  - 收到 FlowRecord（含 flow_hash, 5-tuple, first/last ts, stats）
  - INSERT INTO sessions（ClickHouse 或 SQLite）
  - segment_ids = 根据 [first_ts, last_ts] 查 manifest 推断该 flow 跨越了哪些段
```

这复用了现有的 IPC 流记录机制，**无需新增 capture 侧逻辑**。

---

## 6. 段生命周期

```
                  ┌──── capture worker ────┐
                  │                        │
 ① 打开新段       │  active/w{id}-current  │
 ② 写包 + 写 idx  │      (独占写)          │
 ③ 达到轮转条件   │                        │
                  └──────────┬─────────────┘
                             │ seal
                             ▼
              ┌───────── 封口 ──────────────┐
              │ ① rename → 最终路径          │
              │ ② 写 manifest.db INSERT     │
              │ ③ (可选) 生成 .bloom         │
              │ ④ 通知下游（eventfd/inotify） │
              └──────────┬─────────────────┘
                         │
          ┌──────────────┼──────────────────┐
          ▼              ▼                  ▼
     flowfeat          Zeek            agent query
   (特征提取)      (协议分析)         (取证检索)
          │              │
          ▼              ▼
   UPDATE segments  UPDATE segments
   SET flowfeat_done=1  SET zeek_done=1
                         │
                         ▼ (retention / capacity)
                    ┌─── janitor ───┐
                    │ DELETE oldest │
                    │ rm files     │
                    └──────────────┘
```

### 6.1 段封口流程（capture 侧）

```rust
fn seal_segment(&mut self) {
    // 1. flush + close current pcap + idx
    // 2. 确定最终路径: {pcap.dir}/YYYY/MM/DD/HH/seg-{start}-{end}-w{id}.pcap
    // 3. rename active → final path
    // 4. INSERT INTO manifest.db (单次 SQLite write, WAL mode ~1ms)
    // 5. (可选) write .bloom
}
```

### 6.2 下游消费（agent 侧调度）

flowfeat / Zeek 不再扫描文件系统找 `.pcap`，改为查 manifest：

```sql
SELECT path FROM segments
WHERE flowfeat_done = 0
ORDER BY ts_start_ns ASC
LIMIT :max_segments_per_tick
```

处理完后：
```sql
UPDATE segments SET flowfeat_done = 1 WHERE id = :id
```

---

## 7. 完整查询流程

### 7.1 "提取某 Session 的 PCAP 下载"

```
输入: session_id (或 5-tuple)

1. sessions 表: SELECT segment_ids, flow_hash FROM sessions WHERE session_id = ?
   → segment_ids = [42, 43], flow_hash = 0xABCD1234

2. manifest: SELECT path FROM segments WHERE id IN (42, 43)
   → paths = ["2025/06/15/23/seg-...-w0.pcap", "2025/06/15/23/seg-...-w1.pcap"]

3. 对每个段打开 .idx, 扫描 flow_hash == 0xABCD1234 的记录
   → offsets = [(seg42, 8192, 1500), (seg42, 12800, 800), (seg43, 1024, 1200)]

4. seek .pcap at each offset → 读包 → 输出下载流
```

### 7.2 "查找某 IP 参与的所有 Session"

```
输入: ip=10.0.0.5, time=[t1, t2]

1. sessions 表:
   SELECT session_id, src_ip, dst_ip, src_port, dst_port, proto,
          service, first_pkt_ts, duration_ms, bytes_orig+bytes_resp as total_bytes
   FROM sessions
   WHERE (src_ip = '10.0.0.5' OR dst_ip = '10.0.0.5')
     AND first_pkt_ts BETWEEN t1 AND t2
   ORDER BY first_pkt_ts DESC
   LIMIT 100

   → 返回 session 列表给 Dashboard
   → 用户点击某行 → 触发 7.1 提取
```

### 7.3 "某子网的流量概览"

```
输入: subnet=10.0.0.0/24, time=[t1,t2]

SELECT service, COUNT(*) as sessions,
       SUM(packets_orig+packets_resp) as packets,
       SUM(bytes_orig+bytes_resp) as bytes
FROM sessions
WHERE (src_ip BETWEEN '10.0.0.0' AND '10.0.0.255'
    OR dst_ip BETWEEN '10.0.0.0' AND '10.0.0.255')
  AND first_pkt_ts BETWEEN t1 AND t2
GROUP BY service
ORDER BY bytes DESC
```

### 7.4 "按协议/端口统计 Top-N"

```
SELECT dst_port, service, COUNT(*) as cnt, SUM(bytes_orig+bytes_resp) as bytes
FROM sessions
WHERE first_pkt_ts > now() - INTERVAL 1 HOUR
GROUP BY dst_port, service
ORDER BY bytes DESC
LIMIT 20
```

---

## 8. 配置扩展

```yaml
pcap:
  enabled: true
  dir: "/var/lib/netsentry/pcap"
  max_disk_mb: 4096
  retention_seconds: 0         # 0=仅按容量回收
  segment_mb: 256
  segment_seconds: 300
  snaplen: 65535
  max_extract_mb: 200

  # ─── 新增 ──────────────────
  hierarchy: "YYYY/MM/DD/HH"   # 目录分层模式
  manifest: "sqlite"           # 段清单后端 (sqlite | clickhouse)
  compress_sealed: false       # 封口后是否 zstd 压缩
  compress_level: 3            # zstd 压缩级别 (1-19)
  bloom_filter: false          # 是否生成 per-segment IP bloom
  bloom_fpr: 0.01              # Bloom filter 误报率
  notify_method: "poll"        # 段就绪通知: poll | inotify | manifest
```

---

## 9. ClickHouse 段注册表（可选同步）

当 ClickHouse 可用时，manifest 可同步到 CH 便于 Dashboard 复杂查询：

```sql
CREATE TABLE IF NOT EXISTS netsentry.pcap_segments (
    tenant_id    LowCardinality(String),
    probe_id     LowCardinality(String),
    segment_id   UInt64,
    worker_id    UInt16,
    ts_start     DateTime64(3),
    ts_end       DateTime64(3),
    sealed_at    DateTime,
    path         String,
    bytes        UInt64,
    packets      UInt64,
    unique_flows UInt32,
    compressed   UInt8
)
ENGINE = ReplacingMergeTree(sealed_at)
ORDER BY (tenant_id, probe_id, ts_start, segment_id);
```

Dashboard 可直接 `SELECT` 展示段时间线、容量趋势、协议分布等。

---

## 10. 与 flowfeat / Zeek 协同

### 现状（有问题）

- flowfeat: 扫描 pcap.dir 找 `*.pcap`（无 `.active` 后缀）且无 `.flowfeat-done` marker
- Zeek: 扫描 pcap.dir 找 `*.pcap` 且无 `.zeek-done` marker
- 问题：扫描大目录慢；marker 文件散乱；无法知道哪些段"刚刚封口"

### 新设计

```
flowfeat/Zeek 调度循环:
  1. 查 manifest.db: SELECT path FROM segments WHERE xxx_done=0 LIMIT N
  2. 依次处理
  3. UPDATE segments SET xxx_done=1
```

优势：
- **无需文件系统扫描** — 直接查 SQLite
- **无 marker 文件** — 状态在 manifest.db 内
- **有序处理** — 按时间排序，保证顺序
- **幂等** — crash 后重启，done=0 的段会被重新处理

---

## 11. 容量回收（Janitor）改进

```
当前: scan dir → sort by mtime → delete oldest until under budget
新:   SELECT id,path,bytes FROM segments ORDER BY ts_start_ns ASC
      → DELETE row + rm file + rm .idx [+ rm .bloom]
      → 循环直到 SUM(bytes) <= max_disk_mb
```

额外改进：
- 删段时同时清理空的小时/日目录（`rmdir` 空目录）
- 可配置"保护"：`flowfeat_done=0 OR zeek_done=0` 的段延迟回收（给下游处理时间）

---

## 12. 迁移策略（向后兼容）

1. 首次启动新版本时：
   - 扫描平铺目录中已有的 `cap-*.pcap` 段
   - 解析文件名中的 epoch_ms → ts_start；用 mtime → ts_end（近似）
   - INSERT 入 manifest.db
   - 文件暂不移动（保持原位，路径记为相对路径）
   
2. 后续新段按新目录结构写入

3. janitor 回收旧段时自然清除平铺文件

---

## 13. 实现优先级

| 阶段 | 内容 | 收益 |
|------|------|------|
| **P0** | Session 表 (ClickHouse) + agent 流记录写入 | **按 IP / 协议查 session 的能力** |
| **P1** | manifest.db + capture 封口注册 | 段→文件映射，解决下游调度 + segment_ids 推断 |
| **P2** | Session → segment_ids 关联 + PCAP 提取走 session 路径 | 提取效率从 O(N) → O(K) |
| **P3** | 分层目录结构 + 新命名规范 | 解决大目录 readdir 性能 |
| **P4** | flowfeat/Zeek 改用 manifest 调度 | 去除 marker 文件 + 文件扫描 |
| **P5** | zstd 压缩 | 节省 2-4x 磁盘 |

### 关键路径

```
P0 (Session 表) 是最高优先级，因为它：
  1. 让 Dashboard "全流量分析" 页面有真正的 session 列表（而非空壳）
  2. 让 "按 IP 查流量" 成为可能
  3. 复用已有的 IPC FlowRecord 机制，改动最小
  4. 即使不做 P1-P5，已经比现状好很多（现状只能按 5-tuple 精确提取）
```

---

## 14. 概念辨析：Flow vs Session vs Segment

```
┌───────────────────────────────────────────────────────────────────────────┐
│                                                                           │
│  Flow = 单向数据流 (src→dst, 同一5-tuple, 同一方向)                         │
│  Session = 双向会话 (forward flow + reverse flow, 构成一次通信)             │
│  Segment = 时间切片 (5分钟一段, 所有 session 的包混在一起)                   │
│                                                                           │
├───────────────────────────────────────────────────────────────────────────┤
│                                                                           │
│  一个 Session 的包可能跨越多个 Segment（长连接）                             │
│  一个 Segment 包含多个 Session 的包（时间交错）                              │
│  这是 N:M 关系                                                            │
│                                                                           │
├───────────────────────────────────────────────────────────────────────────┤
│                                                                           │
│  存储: Segment 文件（顺序 I/O, 高速写入, 物理单元）                         │
│  索引: Session 表 （逻辑聚合, 用户可查, 查询单元）                           │
│  桥梁: Session.segment_ids + .idx 文件                                     │
│                                                                           │
└───────────────────────────────────────────────────────────────────────────┘
```

**不应该按 flow/session 存储 PCAP 的原因：**

| 原因 | 说明 |
|------|------|
| 并发量 | 典型网络 1 万+ 并发 session → 同时打开 1 万+ 文件不可行 |
| I/O 模式 | 每个包写不同文件 = 随机 I/O，吞吐骤降 10-100x |
| 不确定生命周期 | session 何时结束未知（超时才确认），不能预分配文件 |
| 碎片化 | 短 session（DNS 1-2 包）→ 百万小文件，浪费 inode |

**Session 作为查询单元的正确做法：**
- 写入时：capture 不区分 session，只按时间顺序写所有包到段文件
- 索引时：agent 从 flow 表到期事件生成 session 记录（含 segment_ids）
- 查询时：用户按 session 查询 → 定位段 → .idx 提取

---

## 15. 多机联邦存储与提取（Multi-Machine Federation）

> 已实现 — `internal/pcapfederation/` + `/pcap/session-federated` + `/pcap/segment-extract`

### 15.1 架构概览

多探针部署时，同一会话的流量可能被不同探针捕获（流量镜像分发、多出口）。
Federation 机制使任意探针能作为"协调者"，透明地从其他探针提取 PCAP 数据。

```
┌──────────────────────────────────────────────────────────────────┐
│                    Multi-Level Indexing System                     │
├──────────────────────────────────────────────────────────────────┤
│  Level 1: Global Session Index (ClickHouse session_flows)         │
│           → 哪些 session 存在？时间范围？哪个 probe？              │
│                                                                   │
│  Level 2: Global Segment Registry (ClickHouse pcap_segments)      │
│           → 哪些段覆盖此时间范围？在哪个节点？                      │
│                                                                   │
│  Level 3: Local Packet Index (.idx sidecar files)                 │
│           → 此段中哪些包匹配 flow_hash？                           │
│                                                                   │
│  Level 4: PCAP Payload (direct seek to packet offset)             │
│           → 读取实际帧字节。                                       │
└──────────────────────────────────────────────────────────────────┘
```

### 15.2 多机提取流程

```
用户请求: GET /pcap/session-federated?src_ip=X&dst_ip=Y&since=T1&until=T2

协调探针 (Probe A):
  1. 计算 flow_hash (正向+反向)
  2. 查 ClickHouse pcap_segments: 哪些段覆盖 [T1, T2]？
     → 得到: Probe A 有段 [s1, s2], Probe B 有段 [s3, s4]
  3. 本地提取: 扫描 s1, s2 的 .idx → seek .pcap → 得包
  4. 远程提取: GET Probe_B/pcap/segment-extract?segments=s3,s4&flow_hashes=H1,H2
     → Probe B 执行本地 Level 3+4 提取，返回 PCAP 流
  5. 合并: 按时间戳排序所有包 → 输出统一 PCAP 文件

Peer Probe (Probe B):
  /pcap/segment-extract 接收到请求:
  1. 查 manifest: segment_id → 文件路径
  2. 扫描对应 .idx 文件中匹配的 flow_hash
  3. seek .pcap 读取包 → 流式返回 PCAP
```

### 15.3 Peer 配置

```yaml
# agent.yaml
peers:
  - probe_id: "probe-server-02"
    endpoint: "http://10.0.1.2:7080"
    token: "optional-bearer-token"
  - probe_id: "probe-server-03"
    endpoint: "http://10.0.1.3:7080"
```

### 15.4 API 端点

| 端点 | 角色 | 用途 |
|------|------|------|
| `GET /pcap/session-federated` | 协调者 | 透明多机提取（自动 fan-out） |
| `GET /pcap/segment-extract` | 被调用方 | 从本地段提取指定 flow 的包 |
| `GET /pcap/session-index` | 查询入口 | 从 ClickHouse 查 session 列表 |
| `GET /pcap/manifest` | 监控 | 查看本地段注册状态 |

### 15.5 Segment Locator (Level 2 查询)

```sql
-- 查找覆盖 [since, until] 时间范围的所有段（跨全部探针）
SELECT segment_id, probe_id, name, path, store_node, ts_start, ts_end
FROM netsentry.pcap_segments
WHERE tenant_id = ?
  AND ts_end >= toDateTime(since_ns / 1e9)
  AND ts_start <= toDateTime(until_ns / 1e9)
ORDER BY ts_start ASC
```

### 15.6 实现文件

| 文件 | 职责 |
|------|------|
| `internal/pcapfederation/federation.go` | Federation 协调器：peer 管理、远程提取、包合并 |
| `internal/pcapfederation/locator.go` | Segment Locator：查 ClickHouse 定位跨机段 |
| `cmd/agent/pcap_federation_handlers.go` | HTTP handlers：segment-extract + session-federated |
| `internal/manifest/manifest.go` | 本地段清单（Level 2 本地缓存） |
| `internal/manifest/scanner.go` | 后台扫描 → 注册新段 → 推送 ClickHouse |

---

## 16. 非目标（Not in scope）

- 多磁盘/RAID 管理 — 由 OS 层面处理（LVM / RAID）
- PCAPNG 格式 — 保持 libpcap 格式兼容性
- 实时流式查询 — 仅支持封口段查询，不查正在写入的段
- 自动 peer 发现 — 目前 peers 需手动配置（未来可改为 ClickHouse 查询）
