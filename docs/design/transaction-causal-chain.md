# Transaction + Causal Chain 索引设计

> 状态：**因果推理引擎 R1-R8 已实现并运行** (2026-07-10)。causal_edges 表已建并持续写入。
> Transaction 表暂用 dns_transactions + http_transactions 等现有表替代。
> — 与传统 Session 索引方案对比

## 1. 问题：Session 索引的局限性

Session（TCP 连接）是当前业界标准的 PCAP 查询粒度（Arkime、Zeek conn.log、Suricata flow）。
但 Session 粒度存在根本性不足：

### 1.1 粒度太粗

```
一个 HTTP/2 Session 可能包含：
  - 200 个并发 stream
  - 跨越 50 个不同 URL
  - 下载了 10 个文件
  - 持续 30 分钟

在 Session 索引中，这只是"一条记录"。
分析师无法直接定位到"第 37 个请求下载了恶意文件"。
```

### 1.2 Session 之间是孤岛

```
DNS 查询:     10.0.0.5 → 8.8.8.8:53       (Session #1)
HTTPS 连接:   10.0.0.5 → 1.2.3.4:443      (Session #2)
横向移动:     10.0.0.5 → 10.0.0.20:445    (Session #3)
C2 回连:      10.0.0.20 → 5.6.7.8:443     (Session #4)

Session 索引看到的：4 条独立记录，没有任何关联。
分析师看到的：一次完整的入侵链。
```

### 1.3 手动关联是分析师的主要时间消耗

安全分析师 80% 的时间在做"从 DNS 查到连接、从连接查到请求、从请求查到文件"——
本质上就是在**手动重建因果链**。

---

## 2. 创新方案：Transaction + Causal Chain

### 2.1 核心思想

```
索引粒度:  Session (连接)      →  Transaction (单次请求/应答)
关联模型:  扁平列表 (孤立)      →  因果 DAG (有向无环图)
查询语义:  "找 IP=X 的连接"     →  "这个攻击的完整故事是什么"
```

### 2.2 什么是 Transaction

Transaction = **协议层面一次完整的请求-应答交互**。

| 协议 | Session 粒度 | Transaction 粒度 |
|------|-------------|-----------------|
| HTTP/1.1 | 1 TCP 连接 | 每个 GET/POST 请求-响应对 |
| HTTP/2 | 1 TCP 连接 | 每个 stream（可能数百个并发） |
| DNS | 1 UDP "连接" | 每个 query-answer 对 |
| TLS | 1 TCP 连接 | 握手 = 1 tx，每个 app data exchange = 1 tx |
| SMB | 1 TCP 连接 | 每个命令（TreeConnect, Create, Read, Write） |
| SSH | 1 TCP 连接 | 握手 = 1 tx，每个 channel open/data = 1 tx |
| SMTP | 1 TCP 连接 | 每封邮件（MAIL FROM → DATA → .） |

### 2.3 什么是 Causal Chain

Causal Chain = **Transaction 之间的因果关系图（DAG）**。

```
                    ┌─────────────────────────────┐
                    │ Causal DAG (因果有向无环图)   │
                    └─────────────────────────────┘

 ① DNS query "evil.com"                              tx_id=1001
    → answer: 1.2.3.4                                 type=dns_query
         │
         │ resolves_to (DNS 解析触发连接)
         ▼
 ② TLS ClientHello                                    tx_id=1002
    sni=evil.com, ja3=abc123                          type=tls_handshake
    (within Session #2)
         │
         │ establishes (握手完成后发请求)
         ▼
 ③ HTTP2 GET /stage1.ps1                              tx_id=1003
    → 200 OK, 52KB, sha256=deadbeef...                type=http_request
         │
         │ delivers (下载了可执行内容)
         ▼
 ④ HTTP2 GET /config.json                             tx_id=1004
    → 200 OK, target=10.0.0.20                        type=http_request
    (同一 Session #2 内的第 2 个请求)
         │
         │ configures (配置了横向目标)
         ▼
 ⑤ SMB TreeConnect \\10.0.0.20\C$                     tx_id=1005
    → Write payload.exe                               type=smb_command
    (Session #3)
         │
         │ lateral_to (横向移动到新主机)
         ▼
 ⑥ HTTPS beacon from 10.0.0.20                       tx_id=1006
    → GET /c2/checkin, interval=60s                   type=http_request
    (Session #4, 不同源主机)
```

---

## 3. 与 Session 索引的全面对比

### 3.1 架构对比

```
Session 索引 (Arkime 模型):                Transaction + Causal Chain:

┌──────────────┐                          ┌──────────────┐
│   Sessions   │  扁平表                   │ Transactions │  细粒度表
│ (5-tuple+ts) │  N 条独立记录              │ (tx_id+meta) │  M 条记录 (M >> N)
└──────┬───────┘                          └──────┬───────┘
       │                                         │
       │ segment_ids                              │ session_id + causal_edges
       ▼                                         ▼
┌──────────────┐                          ┌──────────────┐
│   Segments   │                          │   Sessions   │  中间层
│  (.pcap)     │                          │ + Segments   │
└──────────────┘                          └──────────────┘
                                                 │
                                                 ▼
                                          ┌──────────────┐
                                          │ Causal Edges │  因果关系图
                                          │ (DAG)        │
                                          └──────────────┘
```

### 3.2 能力对比

| 能力 | Session 索引 | Transaction + Causal Chain |
|------|-------------|---------------------------|
| "查 IP=10.0.0.5 的连接" | ✅ 基础能力 | ✅ 同样支持 |
| "查过去 1 小时 HTTP 流量" | ✅ 按 service 过滤 | ✅ 且能看到每个请求 |
| "提取某连接的 PCAP" | ✅ session→segment→pcap | ✅ 且能只提取某个请求的包 |
| "这个 HTTP 连接访问了哪些 URL" | ❌ 需要解析 PCAP | ✅ Transaction 表直接查 |
| "谁下载了这个文件" | ❌ 需手动关联 | ✅ file→tx→session→host |
| "这次入侵的完整过程" | ❌ 分析师手动拼 | ✅ **从任意节点展开因果链** |
| "和这个 C2 行为相似的还有谁" | ❌ 无能力 | ✅ 因果链模式匹配 |
| "DNS 查询 evil.com 后连了谁" | ❌ 两个孤立 session | ✅ dns_tx → causal_edge → tls_tx |
| "攻击链可视化" | ❌ 无数据支撑 | ✅ DAG 天然可渲染为时间线/图 |
| "HTTP/2 第 37 个 stream 是什么" | ❌ 只知道一个 session | ✅ 每个 stream 独立 transaction |

### 3.3 查询示例对比

#### 查询 1："evil.com 相关的所有活动"

```sql
-- Session 索引：只能查 DNS 和 IP，无法关联
SELECT * FROM sessions WHERE dst_ip = '1.2.3.4';
-- 分析师还得手动查 DNS 确认 1.2.3.4 对应 evil.com

-- Transaction + Causal Chain：一句话搞定
WITH root AS (
  SELECT tx_id FROM transactions
  WHERE type = 'dns_query' AND query_domain = 'evil.com'
)
SELECT t.* FROM transactions t
JOIN causal_edges e ON t.tx_id = e.effect_tx_id
START WITH e.cause_tx_id IN (SELECT tx_id FROM root)
CONNECT BY PRIOR e.effect_tx_id = e.cause_tx_id;
-- → 返回从 DNS 查询开始的整条因果链上的所有 transaction
```

#### 查询 2："过去 1 小时下载了可执行文件的完整链"

```sql
-- Session 索引：无法实现

-- Transaction + Causal Chain：
SELECT chain.*
FROM transactions dl
JOIN causal_edges e ON dl.tx_id = e.effect_tx_id
JOIN transactions chain ON e.cause_tx_id = chain.tx_id
WHERE dl.type = 'http_request'
  AND dl.resp_content_type LIKE 'application/%executable%'
  AND dl.ts > now() - INTERVAL 1 HOUR;
-- → 返回每个下载事件的前因（DNS → TLS → HTTP 链）
```

### 3.4 数据量对比

| 指标 | Session 索引 | Transaction 索引 |
|------|-------------|-----------------|
| 记录数/小时 (1Gbps 网络) | ~50 万 session | ~500 万 transaction |
| 每条记录大小 | ~200 bytes | ~300 bytes |
| 索引存储/小时 | ~100 MB | ~1.5 GB |
| 因果边/小时 | — | ~200 万 edges (~32 MB) |
| **总索引开销/小时** | **~100 MB** | **~1.5 GB** |

Transaction 索引存储开销约 15x，但对于存了几十 GB PCAP 的系统来说，1.5 GB/h 的索引是可接受的。
且 ClickHouse 对这类数据有很好的压缩率（通常 5-10x），实际磁盘约 150-300 MB/h。

---

## 4. 因果关系推断规则

因果边不需要 ML，靠 **确定性规则** 从 Transaction 时序和内容中推断：

### 4.1 规则列表

| 规则 ID | 名称 | 条件 | 因果类型 |
|---------|------|------|----------|
| R1 | DNS→Connect | dns_answer(domain=D, ip=X) 后 5s 内 tcp_syn(dst=X) | `resolves_to` |
| R2 | TLS→HTTP | 同 session 内 tls_handshake 后 http_request | `establishes` |
| R3 | HTTP Redirect | http_resp(302, Location=U2) 后 2s 内 http_req(U2) | `redirects_to` |
| R4 | DNS CNAME | dns_answer(CNAME=D2) 后 dns_query(D2) | `cname_chain` |
| R5 | Download→Outbound | http_resp(executable) 后 60s 内 src_host 新建 outbound | `delivers` |
| R6 | Auth→Access | auth_success(target=B) 后 smb/ssh_session(target=B) | `authenticates` |
| R7 | Refer/Origin | http_req(Referer=U1) | `navigates_from` |
| R8 | Same-Session Sequence | 同 session 内 tx_n 后 tx_n+1 | `followed_by` |

### 4.2 规则引擎工作方式

```
capture → PCAP segment (写)
    │
    ▼
Zeek → http.log, dns.log, ssl.log, conn.log, files.log (Transaction 记录)
    │
    ▼
agent Causal Linker:
    1. 读取最近 N 秒的 Transaction 记录
    2. 对每条新 transaction，检查 R1-R8 规则
    3. 匹配则 INSERT INTO causal_edges (cause_tx, effect_tx, rule_id, confidence)
    4. 定期清理过期的滑动窗口数据
```

---

## 5. 数据模型

### 5.1 Transaction 表

```sql
CREATE TABLE IF NOT EXISTS netsentry.transactions (
    tx_id          UInt64,               -- 全局唯一 transaction ID
    session_id     UInt64,               -- 所属 Session
    probe_id       LowCardinality(String),
    ts             DateTime64(3),        -- transaction 时间戳
    type           LowCardinality(String),  -- dns_query | http_request | tls_handshake | smb_command | ...
    src_ip         IPv6,
    src_port       UInt16,
    dst_ip         IPv6,
    dst_port       UInt16,
    proto          UInt8,

    -- 协议特定字段（Zeek log 的核心字段）
    -- DNS
    query_domain   Nullable(String),
    query_type     Nullable(String),
    answer_ips     Array(IPv6),
    rcode          Nullable(String),
    -- HTTP
    method         Nullable(String),
    uri            Nullable(String),
    host           Nullable(String),
    status_code    Nullable(UInt16),
    req_bytes      Nullable(UInt64),
    resp_bytes     Nullable(UInt64),
    resp_content_type Nullable(String),
    referrer       Nullable(String),
    user_agent     Nullable(String),
    -- TLS
    sni            Nullable(String),
    ja3            Nullable(String),
    ja3s           Nullable(String),
    cert_subject   Nullable(String),
    cert_issuer    Nullable(String),
    -- File
    file_hash      Nullable(String),
    file_name      Nullable(String),
    file_mime       Nullable(String),
    file_size      Nullable(UInt64),
    -- SMB
    smb_command    Nullable(String),
    smb_path       Nullable(String),

    -- PCAP 定位
    segment_id     UInt64,
    pkt_offset     UInt64,              -- transaction 首包在段中的偏移
    pkt_count      UInt32               -- transaction 涉及的包数
)
ENGINE = MergeTree
PARTITION BY toYYYYMM(ts)
ORDER BY (probe_id, ts, tx_id);

CREATE INDEX idx_tx_domain ON transactions(query_domain) TYPE bloom_filter;
CREATE INDEX idx_tx_uri ON transactions(uri) TYPE tokenbf_v1(512, 3, 0);
CREATE INDEX idx_tx_src ON transactions(src_ip) TYPE bloom_filter;
CREATE INDEX idx_tx_dst ON transactions(dst_ip) TYPE bloom_filter;
CREATE INDEX idx_tx_ja3 ON transactions(ja3) TYPE bloom_filter;
CREATE INDEX idx_tx_filehash ON transactions(file_hash) TYPE bloom_filter;
```

### 5.2 Causal Edge 表

```sql
CREATE TABLE IF NOT EXISTS netsentry.causal_edges (
    cause_tx_id    UInt64,              -- 因 transaction
    effect_tx_id   UInt64,              -- 果 transaction
    rule_id        LowCardinality(String),  -- R1/R2/.../R8
    confidence     Float32,             -- 置信度 (0-1)
    ts             DateTime64(3),       -- 边创建时间
    probe_id       LowCardinality(String)
)
ENGINE = MergeTree
PARTITION BY toYYYYMM(ts)
ORDER BY (probe_id, cause_tx_id, effect_tx_id);

CREATE INDEX idx_ce_effect ON causal_edges(effect_tx_id) TYPE minmax;
```

### 5.3 查询：展开因果链

```sql
-- 从某个 transaction 出发，向下展开整条因果链（ClickHouse 不支持递归 CTE，用多轮查询）
-- 第 1 层：直接后果
SELECT effect_tx_id FROM causal_edges WHERE cause_tx_id = :start_tx_id;
-- 第 2 层：后果的后果
SELECT e2.effect_tx_id FROM causal_edges e1
JOIN causal_edges e2 ON e1.effect_tx_id = e2.cause_tx_id
WHERE e1.cause_tx_id = :start_tx_id;
-- agent 侧用 Go 代码做 BFS 展开，通常链深度 ≤ 10
```

---

## 6. 优势总结

### 6.1 vs Session 索引（Arkime 模型，2012）

| 维度 | Session 索引 | Transaction + Causal Chain |
|------|-------------|---------------------------|
| **粒度** | TCP 连接（粗） | 单次请求/应答（细 10-100x） |
| **关系** | 无（扁平列表） | DAG（因果图） |
| **典型查询** | "找某 IP 的连接" | "这个攻击的完整叙事" |
| **给分析师的** | 原材料 | **结论** |
| **HTTP/2 支持** | 1 连接 = 1 记录 | 每个 stream 独立 tx |
| **DNS 关联** | 手动 grep | 自动 resolves_to 边 |
| **攻击链重建** | 不可能 | 从任意节点 BFS |
| **文件溯源** | 不知道谁下载的 | file → tx → session → host |
| **可视化** | 表格列表 | 时间线 + 因果图 |

### 6.2 vs 现有产品

| 产品 | Transaction | Causal Chain | 都有？ |
|------|------------|--------------|--------|
| Arkime | ❌ Session 级 | ❌ | ❌ |
| Zeek | ✅ 有 log 但不是索引 | ❌ | ❌ |
| Suricata | ❌ Alert 级 | ❌ | ❌ |
| Corelight | ✅ 商业增强 | ⚠️ 有限的 "community_id" | ❌ 没有 DAG |
| ExtraHop | ✅ 商业 | ⚠️ "Activity Map" 但非因果 | ❌ |
| **NetSentry** | ✅ Zeek 天然支持 | ✅ 规则引擎推断 | **✅** |

### 6.3 创新性声明

```
现有开源/商业 NSM 产品：
  - 索引粒度 = Session（2012 年 Arkime 定义的范式）
  - 关联方式 = 无 / community_id（同一 5-tuple 的标记）

本方案创新点：
  1. Transaction 粒度索引 — 精确到单个请求/应答/握手/命令
  2. 确定性因果链推断 — 8 条规则从时序+内容自动建 DAG
  3. 因果链可查询 — 从任意节点 BFS 展开完整攻击叙事
  4. Zeek 天然适配 — 不需要新增解析器，Zeek log 就是 Transaction
  5. 低成本增量 — 在现有 PCAP 段存储 + Zeek 集成之上，仅增加:
     - 1 张 transactions 表（映射自 Zeek log）
     - 1 张 causal_edges 表（规则引擎输出）
     - agent 内 ~500 行 Causal Linker 代码
```

---

## 7. 实现路径

| 阶段 | 内容 | 状态 |
|------|------|------|
| **P0** | transactions 表 (ClickHouse) + Zeek log → transaction 写入 | ✅ 用 dns_transactions + http_transactions 替代 |
| **P1** | causal_edges 表 + R1(DNS→Connect) + R8(Same-Session) | ✅ 已实现并运行 |
| **P2** | 补充 R2-R7 规则 | ✅ 已实现并运行 (2026-07-10) |
| **P3** | Dashboard 因果链可视化（时间线 + DAG 图） | 🚧 待实现 |
| **P4** | 因果链模式匹配（"找所有相似攻击链"） | 🚧 待实现 |

**P0-P2 已完成**：因果推理引擎 (`internal/causal/linker.go`) 已实现 R1-R8 全部规则，
每 30 秒从 dns_transactions、http_transactions、tls_sessions、session_flows 中读取数据，
推断因果边并写入 `causal_edges` 表。生产环境已验证正常运行。
