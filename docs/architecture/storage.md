# nDPI Storage Design — Recommendations

**Status**: §1–5 metadata enhancements = design proposal (M1.5 → M2);
**§6 WAL Tiered Store = implemented & shipped (Phase 4)**;
**§8 full-traffic PCAP store & forensic hunt = implemented & shipped**.
**Last updated**: 2026-07-08

> NetSentry 网络智能哨兵通过 `query_clickhouse`、`list_tables`、`analyze_pcap_tshark`、`analyze_pcap_flowfeat`、`analyze_pcap_zeek` 等工具直接查询本文档描述的存储层数据，详见 [AI 能力与计费](../AI.md)。
>
> 实际已落地的完整表结构（session_flows / tls_sessions / dns_transactions / http_transactions / alert_logs / zeek_* 等）以 [ClickHouse Schema](../reference/schema.md) 为准；本文 §1–5 的部分字段为早期设计提案。

This document is a focused review of how NetSentry currently persists nDPI
output and a concrete plan for the next iteration. The goal is to make the
data **queryable for security analysts**, not just a dump. §6 documents the
shipped WAL tiered store; §8 documents the shipped full-traffic packet store
that complements the metadata store.

---

## 1. What nDPI actually gives us

For every flow that nDPI sees, the engine produces (per-snapshot, then
finalises after a few packets):

| Field | Source | Cardinality | Indexable? |
|---|---|---|---|
| `master_proto` | `ndpi_protocol.master_protocol` | ~50 | ✅ low-card |
| `app_proto` | `ndpi_protocol.app_protocol` | 441 | ✅ low-card |
| `category` | `ndpi_get_proto_category()` | ~30 | ✅ low-card |
| `confidence` | `ndpi_protocol.confidence` | 8 enum values | ✅ |
| `is_finalised` | guess vs DPI complete | 2 | ✅ |
| `is_protocol_by_ip` | matched on dest IP only | 2 | ✅ |
| `is_dpi_partial` | only some packets analysed | 2 | ✅ |
| `risk` bitmap | `ndpi_risk` (uint64, 56 bits used) | 56 distinct flags | ⚠️ needs unrolling |
| `risk_score` | weighted sum | int 0–~500 | ✅ |
| `flow.host_server_name` | DNS query / HTTP Host / TLS SNI | high | ⚠️ needs dedicated col |
| `flow.bittorrent_hash` | infohash | sparse | rare |
| `flow.detected_protocol_stack` | full master/app/sub trail | ~hundreds | ⚠️ |
| TLS-specific: `JA3`, `JA4`, `cert_*`, `ALPN`, `version`, `cipher` | nDPI parses TLS | high | ⚠️ |
| HTTP-specific: `method`, `url`, `user_agent`, `content_type`, `response_status` | nDPI parses HTTP/1 | high | ⚠️ |
| DNS-specific: `query`, `query_type`, `rsp_type` | nDPI parses DNS | high | ⚠️ |
| QUIC-specific: SNI, ALPN, version | nDPI parses QUIC | high | ⚠️ |

What we currently store (`netsentry.session_flows`):

```sql
master_proto LowCardinality(String) DEFAULT ''
app_proto    LowCardinality(String) DEFAULT ''
category     LowCardinality(String) DEFAULT ''
ndpi_risk    UInt64                 DEFAULT 0
ndpi_final   UInt8                  DEFAULT 0
```

---

## 6. WAL Tiered Store（已落地，Phase 4）

Agent 热路径不再直接阻塞于 ClickHouse batch insert。所有写入先追加到本地 mmap WAL，再由后台 flusher 异步批量落盘到 ClickHouse。

### 架构

```
Agent hot path ──→ WAL Store (mmap append-only segment)
                         │
                         ↓ async flusher goroutine
                   ClickHouse batch insert
                         │
                         ↓
                   成功 → 删除 segment
                   失败 → 保留 segment，指数退避重试
```

### 设计要点

| 项 | 实现 |
|---|---|
| 文件格式 | 每个表一个 `wal/<table>/` 目录；segment 文件 `*.wal` 使用 mmap 追加 |
| segment 切分 | 64 MB 或 10 s 封存一个 segment |
| 序列化 | 行按 ClickHouse Native block 格式序列化，flush 时零转换 |
| 并发 | hot path 单线程追加；flusher 单 goroutine 顺序处理封存 segment |
| 容错 | ClickHouse 不可用时，WAL 继续写入（磁盘容量为上限）；恢复后按 segment 时间序追赶 |
| crash 安全 | 最多丢最后一个 4 KB page（约 20–50 行） |
| 降级 | 无 DSN 配置时使用 `Noop` store；有 DSN 时 `WALStore` 包装 real store |

### 关键文件

- `probe/agent/internal/store/wal.go`：`WALStore` 实现
- `probe/agent/internal/store/store.go`：`Store` 接口 + `Noop` 降级

### 收益

- 热路径延迟：channel send (~20 ns) → mmap append (~5 ns)
- ClickHouse 维护窗口 / 网络抖动：agent 不丢数据、不阻塞告警
- 批量写入更稳定：flusher 可按 segment 大小做稳定的 batch insert

---

## 2. Recommended schema changes

### 2.1 Wide table for per-flow metadata

Add four columns to `session_flows`. They cost almost nothing because nDPI
only fills them for flows where the field applies, and ClickHouse stores
the empty default very cheaply.

```sql
ALTER TABLE netsentry.session_flows
  ADD COLUMN host_name      String DEFAULT '' AFTER category,         -- DNS/HTTP host / TLS SNI
  ADD COLUMN confidence     LowCardinality(String) DEFAULT '' AFTER host_name,
  ADD COLUMN risk_score     UInt16 DEFAULT 0 AFTER ndpi_risk,
  ADD COLUMN risk_bits      Array(UInt8)            AFTER risk_score; -- which risks fired
```

`host_name` is the single most useful field after `app_proto`: it lets
you write *"all TLS flows to `*.malicious.example`"* in one term. Adding a
**bloom-filter skip index** on it is essentially free at our row rate:

```sql
ALTER TABLE netsentry.session_flows
  ADD INDEX idx_host host_name TYPE ngrambf_v1(4, 1024, 3, 0) GRANULARITY 1,
  ADD INDEX idx_risk risk_bits TYPE bloom_filter GRANULARITY 1;
```

The `risk_bits Array(UInt8)` representation is the key win: instead of
`bitTest(ndpi_risk, 6)` (no index, full scan), you write `has(risk_bits, 6)`
(uses bloom filter, **100×–1000× faster** at scale).

### 2.2 New table `tls_handshakes`

> **实现状态**：该建议已落地为 `netsentry.tls_sessions` 表（含 JA3/JA3S、SNI、TLS 版本、证书字段）；capture 侧 **Wire v5** FlowSnapshot 已直接前置 JA3/JA3S/TLS version/cert SHA1 转发给 agent。实际列名以 [ClickHouse Schema](../reference/schema.md) 为准，与下方提案略有出入。

JA3/JA4 fingerprinting is a separate use case (threat-intel correlation,
malware family identification) and shouldn't share a row layout with HTTP
or DNS metadata. Recommended dedicated table:

```sql
CREATE TABLE IF NOT EXISTS netsentry.tls_handshakes
(
    tenant_id     LowCardinality(String),
    probe_id      LowCardinality(String),
    timestamp     DateTime64(3) CODEC(Delta, ZSTD(3)),
    flow_hash     UInt64,                              -- joins back to session_flows
    src_ip        IPv6,
    dst_ip        IPv6,
    sni           String,
    ja3           FixedString(32) DEFAULT '',          -- md5 hex
    ja3s          FixedString(32) DEFAULT '',          -- server-side
    ja4           String          DEFAULT '',          -- ja4 = letter+md5+md5
    alpn          LowCardinality(String) DEFAULT '',
    tls_version   LowCardinality(String) DEFAULT '',   -- "TLSv1.3"
    cipher        LowCardinality(String) DEFAULT '',
    cert_sha1     FixedString(40) DEFAULT '',
    cert_subject  String          DEFAULT '',
    cert_issuer   String          DEFAULT '',
    cert_not_before DateTime      DEFAULT 0,
    cert_not_after  DateTime      DEFAULT 0,
    INDEX idx_ja3 ja3 TYPE bloom_filter GRANULARITY 1,
    INDEX idx_sni sni TYPE ngrambf_v1(4, 1024, 3, 0) GRANULARITY 1
)
ENGINE = MergeTree
PARTITION BY (tenant_id, toYYYYMM(timestamp))
ORDER BY (tenant_id, probe_id, timestamp, flow_hash)
TTL toDateTime(timestamp) + INTERVAL 180 DAY;
```

Why separate:

- **Different retention** (TLS handshakes are valuable longer than raw flows)
- **Different access pattern** (analyst hunts JA3 across all flows; not
  every flow row needs cert subject)
- **Wider rows** (cert subject can be 200 B; pulling that into every
  row in `session_flows` triples its size)

Populated only when `master_proto IN ('TLS','QUIC')` or
`app_proto = 'TLS'`.

### 2.3 Materialised view for top-N dashboards

The dashboard's "Top app proto by hour" query currently scans the
session_flows table. A materialised view turns it into an O(1) read:

```sql
CREATE MATERIALIZED VIEW netsentry.mv_app_proto_hourly
ENGINE = SummingMergeTree
PARTITION BY toYYYYMM(hour)
ORDER BY (tenant_id, probe_id, hour, app_proto)
TTL hour + INTERVAL 365 DAY
AS
SELECT
    tenant_id,
    probe_id,
    toStartOfHour(timestamp)        AS hour,
    app_proto,
    category,
    sumState(packet_count)          AS packets_state,
    sumState(bytes_count)           AS bytes_state,
    countState()                    AS flows_state
FROM netsentry.session_flows
GROUP BY tenant_id, probe_id, hour, app_proto, category;
```

Now "show me the last 30 days of HTTPS traffic" is a sub-second query
on **365 days × 24 hours × ~50 distinct app_protos = ~440 K rows**,
not a scan of billions of flow rows.

### 2.4 Risk-specific drill-down view

Same idea for the alerts page:

```sql
CREATE MATERIALIZED VIEW netsentry.mv_risk_hourly
ENGINE = SummingMergeTree
PARTITION BY toYYYYMM(hour)
ORDER BY (tenant_id, probe_id, hour, risk_bit)
AS
SELECT
    tenant_id,
    probe_id,
    toStartOfHour(timestamp) AS hour,
    arrayJoin(risk_bits)     AS risk_bit,
    countState()             AS flows_state,
    uniqState(host_name)     AS hosts_state
FROM netsentry.session_flows
WHERE length(risk_bits) > 0
GROUP BY tenant_id, probe_id, hour, risk_bit;
```

This gives the SOC analyst a "risks over time" heatmap with one query.

---

## 3. Query examples after the migration

```sql
-- Top 20 hosts that triggered "self-signed certificate" risk last 24h.
SELECT host_name, count() AS hits
FROM netsentry.session_flows
WHERE timestamp >= now() - INTERVAL 24 HOUR
  AND has(risk_bits, 6)              -- NDPI_TLS_SELFSIGNED_CERTIFICATE
GROUP BY host_name
ORDER BY hits DESC
LIMIT 20;

-- All flows where the JA3 matches a known malware fingerprint.
SELECT timestamp, src_ip, dst_ip, sni, app_proto
FROM netsentry.tls_handshakes
WHERE ja3 = '6734f37431670b3ab4292b8f60f29984'  -- ex: SoftEther VPN
ORDER BY timestamp DESC LIMIT 100;

-- Bandwidth share by app_proto over last 7 days (uses MV — fast!).
SELECT
    app_proto,
    sumMerge(bytes_state) / 1e9 AS gb
FROM netsentry.mv_app_proto_hourly
WHERE hour >= now() - INTERVAL 7 DAY
GROUP BY app_proto
ORDER BY gb DESC LIMIT 20;
```

---

## 4. Capture-side TODOs

To populate the new columns, the capture process needs to surface a few
more fields per flow snapshot. nDPI already computes them; we just don't
forward them on the IPC wire.

> **实现状态**：下表提案已在 **Wire v5** 中落地——FlowSnapshot 现已携带 JA3/JA3S、DNS answers、HTTP method/status、TLS cert SHA1/version 等安全字段（见 [拓包引擎](capture.md) “IPC Wire 格式 v5”）。

### Wire v3 additions to `FlowSnapshot`（已升级为 Wire v5）

| Field | Type | Bytes | Source |
|---|---|---|---|
| `host_name_len` + `host_name` | u16 + bytes | up to 256 | `flow->host_server_name` |
| `confidence` | u8 | 1 | `ndpi_proto.confidence` |
| `risk_score` | u16 | 2 | `ndpi_risk2score(risk, &..)` |
| (TLS only) `ja3` | u8[16] | 16 | `flow->protos.tls_quic.ja3_client_hash` (md5 raw) |
| (TLS only) `ja3s` | u8[16] | 16 | `flow->protos.tls_quic.ja3_server_hash` |
| (TLS only) `tls_version` | u16 | 2 | `flow->protos.tls_quic.ssl_version` |
| (TLS only) `cipher` | u32 | 4 | `flow->protos.tls_quic.server_cipher` |

That's about +40 B per non-TLS snapshot, +80 B per TLS snapshot. With
1 K active flows × 1 snapshot/s, the IPC bandwidth cost is < 80 KB/s —
trivial for shared memory.

### Why not just call libndpi from the agent

We do nDPI on the capture side because:

1. nDPI needs to see the same packets it classified — sharing per-flow
   state across a TCP/UDP-IPC boundary is fragile.
2. nDPI is C and pulls in OpenSSL; keeping it inside the privileged
   `capture` process keeps the larger Go agent free of native deps.
3. Per-packet hot path is much tighter in Rust than in Go.

So: capture computes, IPC forwards, agent persists.

---

## 5. Implementation phasing

| Phase | Effort | Scope |
|---|---|---|
| **P1** (1 day) | small | Add `host_name`, `confidence`, `risk_score`, `risk_bits` columns + bloom indexes; capture sends them. Backfill via materialised default = `bitmapToArray(ndpi_risk)`. |
| **P2** (2 days) | medium | Move to wire v3 (TLS fields). New `tls_handshakes` table, populated from flow snapshots. |
| **P3** (1 day) | small | Two materialised views (`mv_app_proto_hourly`, `mv_risk_hourly`). Manager dashboards consume them. |
| **P4** (later) | large | DNS / HTTP-specific MV tables similar to `tls_handshakes`. Useful only when manager + analyst console exist. |

Total to "fully exploit nDPI" ≈ **4 engineer-days** spread across capture
(Rust IPC encode), agent (Go batchers), and ClickHouse (DDL + MVs).

---

## 7. Non-goals (for *this metadata store*)

- **Per-packet storage *in ClickHouse***. nDPI gives us per-flow signals;
  cramming every packet into the columnar store defeats the architecture.
  Raw packets belong in pcap files — and that is exactly what the
  **full-traffic PCAP store** (§8) does, on disk and out of ClickHouse.
- **Parsing cleartext payloads** (HTTP body, SMB messages). nDPI extracts
  metadata only — actual content inspection would need a separate
  decryption pipeline + legal review.
- **Inline blocking** (responding with RST). We are an observer; blocking
  belongs in the firewall layer fed by our alerts.

---

## 8. Full-traffic PCAP store & forensic hunt (implemented)

The metadata store above answers *"which flows are interesting?"*. The
full-traffic store answers *"give me the actual packets of that flow"*.
They are two layers of one pipeline, linked by `flow_hash`. This is the
self-built, zero-extra-dependency alternative to Arkime+OpenSearch — see
[M2 全流量实现方案](../design/m2-design.md) (path A, dropped) 与 [整体架构](overview.md) ADR-005.

### 7.1 Write path (capture, `probe/capture/src/pcap.rs` + `src/index.rs`)

When `pcap.enabled`（`config.yaml`，start.sh 生成到 capture.toml `[storage]`）, each capture worker writes a **second
copy** of the raw packets on the hot path (decoupled from the IPC ring, so it
never blocks analysis):

- **Segment files** `cap-w{id}-{epoch_ms}.pcap` — standard libpcap,
  `LINKTYPE_ETHERNET`, microsecond timestamps; readable by
  Wireshark/tcpdump/gopacket. One writer per worker → no cross-thread lock.
  In-progress segments carry a `.active` suffix, dropped on rotation/close.
- **Offset index** `cap-w{id}-{epoch_ms}.pcap.idx` (Arkime-style) — one
  **fixed 32-byte** record appended per packet:

  | field | type | meaning |
  |---|---|---|
  | `flow_hash` | u64 LE | direction-sensitive FNV-1a of the 5-tuple (same as IPC/flow snapshot) |
  | `offset`    | u64 LE | byte offset of the packet's 16-byte pcap record header in the `.pcap` |
  | `ts_ns`     | u64 LE | kernel timestamp (ns) |
  | `caplen`    | u32 LE | captured length (`incl_len`) |
  | `_pad`      | u32 LE | alignment reserved |

- **Rotation**: a segment rolls when it hits `segment_bytes` or
  `segment_seconds`. A janitor reclaims old segments by capacity/age; the
  `.idx` shares the segment's lifecycle (rolls and is deleted with it).

This means an analyst can seek **only the matching packets** by `flow_hash`
instead of linearly scanning whole segments.

### 7.2 Read path (agent `/pcap/*` endpoints)

| Endpoint | Purpose |
|---|---|
| `GET /pcap/stats` | store on/off, total bytes, segment count, oldest/newest |
| `GET /pcap/files` | segment listing (sealed vs `.active`) |
| `GET /pcap/extract` | extract by **IP** within a time window — does *not* need ClickHouse, a fallback when the metadata store is off |
| `GET /pcap/session` | extract one session by 5-tuple (both directions), windowed to its lifetime |
| `GET /pcap/sessions` | **batch merge**: repeated `s=src,dst,sport,dport,proto` params → one merged `.pcap` (union of per-session fwd/rev `flow_hash`, single `.idx` scan, time-ordered) |

All are streamed `GET`s so the browser saves a `.pcap` via a plain
`<a download>` without buffering.

### 7.3 Forensic hunt (metadata → packets)

The dashboard merges search and storage into one page
(`/traffic/forensics`, tabs «取证检索» + «存储与段文件»):

```
/history/hunt  → field filter over ClickHouse session_flows
                 (ip / port / proto / app_proto / category / process / risk_bit)
              → each hit carries the 5-tuple + flow_hash
              → row-level or batch "download pcap"
              → /pcap/session(s) seeks the matching packets via .idx
```

`flow_hash` is the bridge: every `session_flows` row and every `.idx` record
carry it, so a metadata hit maps precisely back to its packets on disk.

### 7.4 Dependency boundary

- **Searching** metadata does **not** require the pcap store — with the
  store off you can still hunt sessions and read their nDPI metadata.
- **Downloading packets** requires `pcap.enabled` — without segments
  and `.idx`, `/pcap/*` has nothing to extract.
