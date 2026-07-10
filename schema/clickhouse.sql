-- NetSentry ClickHouse schema (M0 草稿)
-- 数据库：netsentry
--
-- 设计原则：
--   - 全部 ReplicatedMergeTree（M3 上集群时直接用，单机也无副本）
--   - 按月 (toYYYYMM) 分区，按 timestamp 排序
--   - tenant_id 作为主键第一字段，保证租户查询时 partition pruning
--   - 列存压缩：默认 ZSTD(3)；高基数列单独 CODEC

CREATE DATABASE IF NOT EXISTS netsentry;

-- ─────────────────────────────────────────────────────────────────────────────
-- 流量会话（流级，从 5 元组聚合而来）
-- ─────────────────────────────────────────────────────────────────────────────
CREATE TABLE IF NOT EXISTS netsentry.session_flows
(
    tenant_id      LowCardinality(String),
    probe_id       LowCardinality(String),
    timestamp      DateTime64(3) CODEC(Delta, ZSTD(3)),
    src_ip         String,
    dst_ip         String,
    src_port       UInt16,
    dst_port       UInt16,
    protocol       LowCardinality(String),
    packet_count   UInt64 CODEC(Delta, ZSTD(3)),
    bytes_count    UInt64 CODEC(Delta, ZSTD(3)),
    duration_ms    UInt32,
    session_type   LowCardinality(String),  -- DNS / HTTP / TLS / ICMP / Other
    process_pid    Int32,
    process_name   LowCardinality(String),
    direction      LowCardinality(String),  -- inbound/outbound/internal/unknown
    process_exe    String,
    flow_hash      UInt64,                  -- 五元组哈希，便于关联
    -- ── nDPI 分类（capture 端 nDPI engine 识别）────────────────────────────
    master_proto   LowCardinality(String) DEFAULT '',   -- e.g. "TLS"
    app_proto      LowCardinality(String) DEFAULT '',   -- e.g. "YOUTUBE"
    category       LowCardinality(String) DEFAULT '',   -- e.g. "MEDIA"/"VPN"/"MALWARE"
    ndpi_risk      UInt64                 DEFAULT 0,    -- NDPI_RISK_* bitmap
    ndpi_final     UInt8                  DEFAULT 0,    -- 1 = capture 已定型
    host_server_name String               DEFAULT ''    -- nDPI 提取: DNS query / HTTP Host / TLS SNI / QUIC SNI
)
ENGINE = MergeTree
PARTITION BY (tenant_id, toYYYYMM(timestamp))
ORDER BY (tenant_id, probe_id, timestamp, flow_hash)
TTL toDateTime(timestamp) + INTERVAL 7 DAY
SETTINGS index_granularity = 8192;

-- Self-healing migrations: `CREATE TABLE IF NOT EXISTS` above never adds new
-- columns to a table that predates them. These idempotent ALTERs bring an
-- older session_flows up to the current shape (e.g. `direction`, added after
-- some deployments were initialised) so /history/* and /history/hunt queries
-- don't fail with "Unknown expression identifier".
ALTER TABLE netsentry.session_flows
    ADD COLUMN IF NOT EXISTS direction LowCardinality(String) DEFAULT '' AFTER process_name;
ALTER TABLE netsentry.session_flows
    ADD COLUMN IF NOT EXISTS host_server_name String DEFAULT '' AFTER ndpi_final;
ALTER TABLE netsentry.session_flows
    ADD COLUMN IF NOT EXISTS segment_ids Array(UInt32) DEFAULT [] AFTER host_server_name;
ALTER TABLE netsentry.session_flows MODIFY TTL toDateTime(timestamp) + INTERVAL 7 DAY;


-- ─────────────────────────────────────────────────────────────────────────────
-- 流特征（flow_features）：lzprobe 离线流特征抽取器对全流量 PCAP 段的产物。
--   - 每个连接一行（Zeek conn.log 风格 + tcptrace 风格 TCP 统计 + 包长/IAT/RTT
--     分布的分位数/偏度/峰度 + IAT 的 FFT top-10 频率特征 + bulk 模式特征）
--   - 由 agent 的 flowfeat worker 定时全量处理 sealed 段后写入
--   - flow_hash 与 session_flows 对齐，可按五元组关联元数据
--   - 高价值标量特征提升为独立列以便检索/聚合；完整特征向量存 `features`(JSON String)
--     —— 特征集会随 lzprobe 演进，JSON 列保证 schema 稳定且 ML 消费方拿到全量
-- ─────────────────────────────────────────────────────────────────────────────
CREATE TABLE IF NOT EXISTS netsentry.flow_features
(
    tenant_id        LowCardinality(String),
    probe_id         LowCardinality(String),
    timestamp        DateTime64(6) CODEC(Delta, ZSTD(3)),  -- 连接起始 ts（微秒）
    flow_hash        UInt64,                               -- 与 session_flows 对齐
    uid              String,                               -- lzprobe 连接 UID
    src_ip           String,                               -- upstream（发起方）
    dst_ip           String,                               -- downstream（响应方）
    src_port         UInt16,
    dst_port         UInt16,
    protocol         LowCardinality(String),               -- TCP/UDP/ICMP
    service          LowCardinality(String),               -- http/ssl/dns/...
    conn_state       LowCardinality(String),               -- Zeek conn_state (S0/SF/...)
    history          String,                               -- Zeek history 串
    duration         Float64,
    up_bytes         UInt64,
    down_bytes       UInt64,
    up_pkts          UInt64,
    down_pkts        UInt64,
    -- 提升的高价值标量特征（便于按特征检索/排序/聚合）
    up_iat_skewness        Float64 DEFAULT 0,
    down_iat_skewness      Float64 DEFAULT 0,
    up_rtt_avg             Float64 DEFAULT 0,
    down_rtt_avg           Float64 DEFAULT 0,
    up_rexmt_data_pkts     UInt32  DEFAULT 0,
    down_rexmt_data_pkts   UInt32  DEFAULT 0,
    bulk_trans_transitions UInt32  DEFAULT 0,
    time_spent_in_bulk     Float64 DEFAULT 0,
    -- 完整特征向量（lzprobe conn 记录原样 JSON：size/iat/rtt/control 分布 + fft + tcp 标志统计）
    features         String,
    seg_file         String                                -- 来源 PCAP 段（溯源）
)
ENGINE = MergeTree
PARTITION BY (tenant_id, toYYYYMM(timestamp))
ORDER BY (tenant_id, probe_id, timestamp, flow_hash)
TTL toDateTime(timestamp) + INTERVAL 7 DAY
SETTINGS index_granularity = 8192;


-- ─────────────────────────────────────────────────────────────────────────────
-- 链路层帧明细（L2 frames）：把链路层分析结果单独落库。
--   - 每个 L2-only 帧（ARP/LLDP/STP/EAPOL/MPLS…）一行
--   - 每个 IP 流快照的链路层视图一行（has_l3=1）
-- 与 session_flows 解耦：独立 TTL、独立查询；按协议/IP 版本分页检索。
-- ip_version: 4 / 6 / 0(无 L3)，便于前端按 IPv4 / IPv6 分标签页。
-- ─────────────────────────────────────────────────────────────────────────────
CREATE TABLE IF NOT EXISTS netsentry.l2_frames
(
    tenant_id        LowCardinality(String),
    probe_id         LowCardinality(String),
    timestamp        DateTime64(3) CODEC(Delta, ZSTD(3)),
    flow_hash        UInt64,
    src_mac          String,
    dst_mac          String,
    ether_type       UInt16,
    inner_ether_type UInt16,
    l2_proto         UInt8,                   -- 0=EthernetII,1=ARP,2=RARP,3=LLDP,4=EAPOL,5=VLAN,6=QinQ,7=MPLS,8/9=PPPoE,11=STP,12=LLC
    vlan_id          UInt16,
    vlan_depth       UInt8,
    is_broadcast     UInt8,
    is_multicast     UInt8,
    has_l3           UInt8,                   -- 0 = 纯 L2 帧（无 IP 层）
    l3_proto         UInt8,                   -- 0=Unknown,1=TCP,2=UDP,3=ICMP,4=ICMPv6,...
    icmpv6_type      UInt8,
    ipv6_ext_mask    UInt8,
    ip_version       UInt8,                   -- 4 / 6 / 0(无 L3)
    src_ip           String,
    dst_ip           String,
    src_port         UInt16,
    dst_port         UInt16,
    protocol         LowCardinality(String),
    packet_count     UInt64 CODEC(Delta, ZSTD(3)),
    bytes_count      UInt64 CODEC(Delta, ZSTD(3)),
    session_type     LowCardinality(String),
    media            LowCardinality(String)   -- 链路介质：ethernet/wifi/cellular/loopback/other（按抓包网卡推断，非帧字节）
)
ENGINE = MergeTree
PARTITION BY (tenant_id, toYYYYMM(timestamp))
ORDER BY (tenant_id, probe_id, timestamp, l2_proto)
TTL toDateTime(timestamp) + INTERVAL 14 DAY
SETTINGS index_granularity = 8192;

-- 迁移：为已存在的 l2_frames 表补充 media 列（CREATE IF NOT EXISTS 不会改旧表）。
ALTER TABLE netsentry.l2_frames ADD COLUMN IF NOT EXISTS media LowCardinality(String) AFTER session_type;


-- ─────────────────────────────────────────────────────────────────────────────
-- DNS 会话（包含查询/响应详情）
-- ─────────────────────────────────────────────────────────────────────────────
CREATE TABLE IF NOT EXISTS netsentry.dns_sessions
(
    tenant_id    LowCardinality(String),
    probe_id     LowCardinality(String),
    timestamp    DateTime64(3) CODEC(Delta, ZSTD(3)),
    src_ip       String,
    dst_ip       String,
    src_port     UInt16,
    dst_port     UInt16,
    domain       String,
    query_type   LowCardinality(String),
    response_ip  String,
    process_pid  Int32,
    process_name LowCardinality(String),
    direction    LowCardinality(String)  -- inbound/outbound/internal/unknown
)
ENGINE = MergeTree
PARTITION BY (tenant_id, toYYYYMM(timestamp))
ORDER BY (tenant_id, probe_id, timestamp, domain)
TTL toDateTime(timestamp) + INTERVAL 30 DAY;


-- ─────────────────────────────────────────────────────────────────────────────
-- HTTP 会话
-- ─────────────────────────────────────────────────────────────────────────────
CREATE TABLE IF NOT EXISTS netsentry.http_sessions
(
    tenant_id    LowCardinality(String),
    probe_id     LowCardinality(String),
    timestamp    DateTime64(3) CODEC(Delta, ZSTD(3)),
    src_ip       String,
    dst_ip       String,
    src_port     UInt16,
    dst_port     UInt16,
    method       LowCardinality(String),
    host         String,
    path         String,
    status_code  UInt16,
    user_agent   String,
    content_type LowCardinality(String),
    process_pid  Int32,
    process_name LowCardinality(String),
    direction    LowCardinality(String)  -- inbound/outbound/internal/unknown
)
ENGINE = MergeTree
PARTITION BY (tenant_id, toYYYYMM(timestamp))
ORDER BY (tenant_id, probe_id, timestamp, host)
TTL toDateTime(timestamp) + INTERVAL 30 DAY;


-- ─────────────────────────────────────────────────────────────────────────────
-- DNS transactions: paired query+response with measured latency.
-- One row per *completed or timed-out* DNS exchange (NOT per packet).
-- Source: agent's DNSCorrelator (correlate/dns.go). Keyed on (5-tuple, txid).
-- ─────────────────────────────────────────────────────────────────────────────
CREATE TABLE IF NOT EXISTS netsentry.dns_transactions
(
    tenant_id      LowCardinality(String),
    probe_id       LowCardinality(String),
    query_ts       DateTime64(3) CODEC(Delta, ZSTD(3)),
    response_ts    DateTime64(3) CODEC(Delta, ZSTD(3)),   -- zero when Timeout=1
    latency_ms     Float32,                                -- 0 when Timeout=1
    client_ip      String,
    server_ip      String,
    server_port    UInt16,
    txid           UInt16,
    domain         String,
    query_type     LowCardinality(String),
    rcode          UInt8,
    rcode_text     LowCardinality(String),
    response_ips   Array(String),
    timeout        UInt8,                                  -- 0 = paired, 1 = no response within TTL
    process_pid    Int32,
    process_name   LowCardinality(String),
    direction      LowCardinality(String)  -- inbound/outbound/internal/unknown
)
ENGINE = MergeTree
PARTITION BY (tenant_id, toYYYYMM(query_ts))
ORDER BY (tenant_id, probe_id, query_ts, domain)
TTL toDateTime(query_ts) + INTERVAL 30 DAY;


-- ─────────────────────────────────────────────────────────────────────────────
-- HTTP transactions: paired request+response on HTTP/1.x flows.
-- One row per *completed or timed-out* exchange. HTTP/2 / TLS are not here.
-- Source: agent's HTTPCorrelator (correlate/http.go). FIFO matched per flow.
-- ─────────────────────────────────────────────────────────────────────────────
CREATE TABLE IF NOT EXISTS netsentry.http_transactions
(
    tenant_id              LowCardinality(String),
    probe_id               LowCardinality(String),
    request_ts             DateTime64(3) CODEC(Delta, ZSTD(3)),
    response_ts            DateTime64(3) CODEC(Delta, ZSTD(3)),
    latency_ms             Float32,
    client_ip              String,
    server_ip              String,
    server_port            UInt16,
    method                 LowCardinality(String),
    host                   String,
    path                   String,
    user_agent             String,
    status_code            UInt16,
    response_content_type  LowCardinality(String),
    request_size           UInt32,
    response_size          UInt32,
    timeout                UInt8,
    process_pid            Int32,
    process_name           LowCardinality(String),
    direction              LowCardinality(String)  -- inbound/outbound/internal/unknown
)
ENGINE = MergeTree
PARTITION BY (tenant_id, toYYYYMM(request_ts))
ORDER BY (tenant_id, probe_id, request_ts, host)
TTL toDateTime(request_ts) + INTERVAL 30 DAY;


-- ─────────────────────────────────────────────────────────────────────────────
-- TLS 会话（含 JA3）
-- ─────────────────────────────────────────────────────────────────────────────
CREATE TABLE IF NOT EXISTS netsentry.tls_sessions
(
    tenant_id    LowCardinality(String),
    probe_id     LowCardinality(String),
    timestamp    DateTime64(3) CODEC(Delta, ZSTD(3)),
    src_ip       String,
    dst_ip       String,
    src_port     UInt16,
    dst_port     UInt16,
    sni          String,
    ja3_md5      FixedString(32),
    cert_sha1    FixedString(40),
    process_pid  Int32,
    process_name LowCardinality(String),
    direction    LowCardinality(String)  -- inbound/outbound/internal/unknown
)
ENGINE = MergeTree
PARTITION BY (tenant_id, toYYYYMM(timestamp))
ORDER BY (tenant_id, probe_id, timestamp, ja3_md5);

-- Self-healing migrations for TLS deep params + latency waterfall.
ALTER TABLE netsentry.tls_sessions
    ADD COLUMN IF NOT EXISTS tls_version      LowCardinality(String) DEFAULT '' AFTER direction;
ALTER TABLE netsentry.tls_sessions
    ADD COLUMN IF NOT EXISTS cipher_suite     LowCardinality(String) DEFAULT '' AFTER tls_version;
ALTER TABLE netsentry.tls_sessions
    ADD COLUMN IF NOT EXISTS alpn             LowCardinality(String) DEFAULT '' AFTER cipher_suite;
ALTER TABLE netsentry.tls_sessions
    ADD COLUMN IF NOT EXISTS ja3s             FixedString(32) DEFAULT '' AFTER alpn;
ALTER TABLE netsentry.tls_sessions
    ADD COLUMN IF NOT EXISTS cert_subject     String DEFAULT '' AFTER ja3s;
ALTER TABLE netsentry.tls_sessions
    ADD COLUMN IF NOT EXISTS cert_issuer      String DEFAULT '' AFTER cert_subject;
ALTER TABLE netsentry.tls_sessions
    ADD COLUMN IF NOT EXISTS cert_not_before  DateTime64(3) DEFAULT toDateTime(0) AFTER cert_issuer;
ALTER TABLE netsentry.tls_sessions
    ADD COLUMN IF NOT EXISTS cert_not_after   DateTime64(3) DEFAULT toDateTime(0) AFTER cert_not_before;
ALTER TABLE netsentry.tls_sessions
    ADD COLUMN IF NOT EXISTS cert_self_signed UInt8 DEFAULT 0 AFTER cert_not_after;
ALTER TABLE netsentry.tls_sessions
    ADD COLUMN IF NOT EXISTS tcp_connect_ms   Float64 DEFAULT 0 AFTER cert_self_signed;
ALTER TABLE netsentry.tls_sessions
    ADD COLUMN IF NOT EXISTS tls_handshake_ms Float64 DEFAULT 0 AFTER tcp_connect_ms;


-- ─────────────────────────────────────────────────────────────────────────────
-- ICMP 会话
-- ─────────────────────────────────────────────────────────────────────────────
CREATE TABLE IF NOT EXISTS netsentry.icmp_sessions
(
    tenant_id    LowCardinality(String),
    probe_id     LowCardinality(String),
    timestamp    DateTime64(3) CODEC(Delta, ZSTD(3)),
    src_ip       String,
    dst_ip       String,
    icmp_type    UInt8,
    icmp_code    UInt8,
    icmp_seq     UInt16,
    payload_size UInt32,
    process_pid  Int32,
    process_name LowCardinality(String),
    direction    LowCardinality(String)  -- inbound/outbound/internal/unknown
)
ENGINE = MergeTree
PARTITION BY (tenant_id, toYYYYMM(timestamp))
ORDER BY (tenant_id, probe_id, timestamp)
TTL toDateTime(timestamp) + INTERVAL 30 DAY;


-- ─────────────────────────────────────────────────────────────────────────────
-- 告警日志（命中规则后的事件）
-- ─────────────────────────────────────────────────────────────────────────────
CREATE TABLE IF NOT EXISTS netsentry.alert_logs
(
    tenant_id     LowCardinality(String),
    probe_id      LowCardinality(String),
    timestamp     DateTime64(3) CODEC(Delta, ZSTD(3)),
    rule_id       UInt64,
    rule_name     String,
    rule_type     LowCardinality(String),
    alert_level   LowCardinality(String),  -- info / warning / error / critical
    src_ip        String,
    dst_ip        String,
    protocol      LowCardinality(String),
    domain        String,
    url           String,
    details       String,
    flow_hash     UInt64                    -- 关联 session_flows
)
ENGINE = MergeTree
PARTITION BY (tenant_id, toYYYYMM(timestamp))
ORDER BY (tenant_id, probe_id, alert_level, timestamp)
TTL toDateTime(timestamp) + INTERVAL 180 DAY;


-- ─────────────────────────────────────────────────────────────────────────────
-- Maltrail 事件（外部 sensor 上报）
-- ─────────────────────────────────────────────────────────────────────────────
CREATE TABLE IF NOT EXISTS netsentry.maltrail_events
(
    tenant_id    LowCardinality(String),
    probe_id     LowCardinality(String),
    timestamp    DateTime64(3) CODEC(Delta, ZSTD(3)),
    sensor_name  LowCardinality(String),
    src_ip       String,
    src_port     UInt16,
    dst_ip       String,
    dst_port     UInt16,
    protocol     LowCardinality(String),
    trail_type   LowCardinality(String),
    trail        String,
    info         String,
    reference    String
)
ENGINE = MergeTree
PARTITION BY (tenant_id, toYYYYMM(timestamp))
ORDER BY (tenant_id, probe_id, timestamp);


-- ─────────────────────────────────────────────────────────────────────────────
-- 探针进程统计（每个进程每窗口）
-- ─────────────────────────────────────────────────────────────────────────────
CREATE TABLE IF NOT EXISTS netsentry.process_stats
(
    tenant_id     LowCardinality(String),
    probe_id      LowCardinality(String),
    timestamp     DateTime64(3),
    process_pid   Int32,
    process_name  LowCardinality(String),
    process_exe   String,
    packets_in    UInt64,
    packets_out   UInt64,
    bytes_in      UInt64,
    bytes_out     UInt64,
    conn_count    UInt32
)
ENGINE = SummingMergeTree
PARTITION BY (tenant_id, toYYYYMM(timestamp))
ORDER BY (tenant_id, probe_id, process_name, timestamp);


-- ─────────────────────────────────────────────────────────────────────────────
-- 探针指标时序（pps/bps/drops/cpu/mem）
-- ─────────────────────────────────────────────────────────────────────────────
CREATE TABLE IF NOT EXISTS netsentry.probe_metrics
(
    tenant_id        LowCardinality(String),
    probe_id         LowCardinality(String),
    timestamp        DateTime64(3),
    packets_total    UInt64,
    bytes_total      UInt64,
    packets_dropped  UInt64,
    pps              Float64,
    bps              Float64,
    cpu_percent      Float32,
    mem_bytes        UInt64
)
ENGINE = MergeTree
PARTITION BY (tenant_id, toYYYYMM(timestamp))
ORDER BY (tenant_id, probe_id, timestamp)
TTL toDateTime(timestamp) + INTERVAL 30 DAY;

-- ─────────────────────────────────────────────────────────────────────────────
-- 探针健康状况（运维监控：定时采集，驱动实时+历史健康视图）
-- ─────────────────────────────────────────────────────────────────────────────
CREATE TABLE IF NOT EXISTS netsentry.probe_health
(
    tenant_id             LowCardinality(String),
    probe_id              LowCardinality(String),
    timestamp             DateTime64(3) CODEC(Delta, ZSTD(3)),
    -- 整体健康：ok / degraded / critical
    status                LowCardinality(String),
    -- Capture 进程
    capture_alive         UInt8,
    rx_packets            UInt64 CODEC(Delta, ZSTD(3)),
    rx_bytes              UInt64 CODEC(Delta, ZSTD(3)),
    parse_errors          UInt64,
    ipc_pushed            UInt64,
    ipc_drops             UInt64,
    flow_count            UInt64,
    -- 鲁棒性指标
    worker_restarts       UInt64,
    worker_stalls         UInt64,
    iface_down_seconds    UInt64,
    pcap_skipped          UInt64,
    ipc_backpressure      UInt64,
    flow_evictions        UInt64,
    -- ClickHouse 存储
    clickhouse_alive      UInt8  DEFAULT 1,
    -- Agent 进程
    agent_alive           UInt8,
    store_pushed          UInt64,
    store_dropped         UInt64,
    store_inserted        UInt64,
    store_batch_fail      UInt64,
    alerts_emitted        UInt64,
    -- 系统资源
    cpu_percent           Float32,
    mem_used_bytes        UInt64,
    mem_total_bytes       UInt64,
    disk_free_bytes       UInt64,
    disk_total_bytes      UInt64,
    -- 网络接口
    iface_link_up         UInt8,
    iface_rx_errors       UInt64,
    iface_tx_errors       UInt64
)
ENGINE = MergeTree
PARTITION BY (tenant_id, toYYYYMM(timestamp))
ORDER BY (tenant_id, probe_id, timestamp)
TTL toDateTime(timestamp) + INTERVAL 90 DAY
SETTINGS index_granularity = 8192;

-- ─────────────────────────────────────────────────────────────────────────────
-- Zeek 协议日志（离线 PCAP 段分析产出）
-- ─────────────────────────────────────────────────────────────────────────────

-- Zeek conn.log — 连接级记录
CREATE TABLE IF NOT EXISTS netsentry.zeek_conn
(
    tenant_id      LowCardinality(String),
    probe_id       LowCardinality(String),
    timestamp      DateTime64(3) CODEC(Delta, ZSTD(3)),
    uid            String,
    src_ip         String,
    src_port       UInt16,
    dst_ip         String,
    dst_port       UInt16,
    proto          LowCardinality(String),    -- tcp / udp / icmp
    service        LowCardinality(String),    -- http / dns / ssl / ...
    duration_ms    Float64,
    orig_bytes     Int64,
    resp_bytes     Int64,
    orig_pkts      UInt64,
    resp_pkts      UInt64,
    conn_state     LowCardinality(String),    -- S0/S1/SF/REJ/...
    missed_bytes   Int64,
    history        String,                    -- ShADad...
    tunnel_parents String,
    pcap_segment   String                     -- 来源 PCAP 段文件名
)
ENGINE = MergeTree
PARTITION BY (tenant_id, toYYYYMM(timestamp))
ORDER BY (tenant_id, probe_id, timestamp, uid)
TTL toDateTime(timestamp) + INTERVAL 90 DAY
SETTINGS index_granularity = 8192;

-- Zeek dns.log — DNS 查询/响应
CREATE TABLE IF NOT EXISTS netsentry.zeek_dns
(
    tenant_id      LowCardinality(String),
    probe_id       LowCardinality(String),
    timestamp      DateTime64(3) CODEC(Delta, ZSTD(3)),
    uid            String,
    src_ip         String,
    src_port       UInt16,
    dst_ip         String,
    dst_port       UInt16,
    proto          LowCardinality(String),
    trans_id       UInt16,
    query          String,
    qclass         UInt16,
    qclass_name    LowCardinality(String),
    qtype          UInt16,
    qtype_name     LowCardinality(String),
    rcode          UInt16,
    rcode_name     LowCardinality(String),
    aa             UInt8,
    tc             UInt8,
    rd             UInt8,
    ra             UInt8,
    z              UInt8,
    answers        String,                    -- JSON array
    ttls           String,                    -- JSON array
    rejected       UInt8,
    pcap_segment   String
)
ENGINE = MergeTree
PARTITION BY (tenant_id, toYYYYMM(timestamp))
ORDER BY (tenant_id, probe_id, timestamp, query)
TTL toDateTime(timestamp) + INTERVAL 90 DAY
SETTINGS index_granularity = 8192;

-- Zeek http.log — HTTP 请求/响应
CREATE TABLE IF NOT EXISTS netsentry.zeek_http
(
    tenant_id         LowCardinality(String),
    probe_id          LowCardinality(String),
    timestamp         DateTime64(3) CODEC(Delta, ZSTD(3)),
    uid               String,
    src_ip            String,
    src_port          UInt16,
    dst_ip            String,
    dst_port          UInt16,
    trans_depth       UInt16,
    method            LowCardinality(String),
    host              String,
    uri               String,
    referrer          String,
    version           LowCardinality(String),
    user_agent        String,
    origin            String,
    request_body_len  Int64,
    response_body_len Int64,
    status_code       UInt16,
    status_msg        String,
    info_code         UInt16,
    info_msg          String,
    tags              String,                  -- JSON array
    resp_fuids        String,                  -- JSON array
    resp_mime_types   String,                  -- JSON array
    pcap_segment      String
)
ENGINE = MergeTree
PARTITION BY (tenant_id, toYYYYMM(timestamp))
ORDER BY (tenant_id, probe_id, timestamp, host)
TTL toDateTime(timestamp) + INTERVAL 90 DAY
SETTINGS index_granularity = 8192;

-- Zeek ssl.log — TLS/SSL 握手
CREATE TABLE IF NOT EXISTS netsentry.zeek_ssl
(
    tenant_id          LowCardinality(String),
    probe_id           LowCardinality(String),
    timestamp          DateTime64(3) CODEC(Delta, ZSTD(3)),
    uid                String,
    src_ip             String,
    src_port           UInt16,
    dst_ip             String,
    dst_port           UInt16,
    version            LowCardinality(String),   -- TLSv12 / TLSv13
    cipher             String,
    curve              LowCardinality(String),
    server_name        String,                   -- SNI
    resumed            UInt8,
    established        UInt8,
    ssl_history        String,
    cert_chain_fps     String,                   -- JSON array of SHA256 fingerprints
    client_cert_chain_fps String,
    subject            String,
    issuer             String,
    validation_status  LowCardinality(String),
    ja3                String,                   -- JA3 fingerprint
    ja3s               String,                   -- JA3S fingerprint
    pcap_segment       String
)
ENGINE = MergeTree
PARTITION BY (tenant_id, toYYYYMM(timestamp))
ORDER BY (tenant_id, probe_id, timestamp, server_name)
TTL toDateTime(timestamp) + INTERVAL 90 DAY
SETTINGS index_granularity = 8192;

-- Zeek files.log — 文件传输记录
CREATE TABLE IF NOT EXISTS netsentry.zeek_files
(
    tenant_id      LowCardinality(String),
    probe_id       LowCardinality(String),
    timestamp      DateTime64(3) CODEC(Delta, ZSTD(3)),
    fuid           String,
    uid            String,
    src_ip         String,
    dst_ip         String,
    conn_uids      String,                    -- JSON array
    source         LowCardinality(String),    -- HTTP / SSL / SMTP / ...
    depth          UInt16,
    analyzers      String,                    -- JSON array
    mime_type      LowCardinality(String),
    filename       String,
    duration_ms    Float64,
    is_orig        UInt8,
    seen_bytes     Int64,
    total_bytes    Int64,
    missing_bytes  Int64,
    overflow_bytes Int64,
    timedout       UInt8,
    md5            String,
    sha1           String,
    sha256         String,
    pcap_segment   String
)
ENGINE = MergeTree
PARTITION BY (tenant_id, toYYYYMM(timestamp))
ORDER BY (tenant_id, probe_id, timestamp, mime_type)
TTL toDateTime(timestamp) + INTERVAL 90 DAY
SETTINGS index_granularity = 8192;


-- ─────────────────────────────────────────────────────────────────────────────
-- PCAP 段清单（Segment Manifest）：每个已封口的 PCAP 段一行。
--   - 记录段文件的时间范围、大小、包数、所在存储节点
--   - 是 Session → Segment → 物理文件的索引中间层（Level 2 索引）
--   - 用于：按时间剪枝跳过无关段、多机定位段文件、Zeek/flowfeat 处理调度
-- ─────────────────────────────────────────────────────────────────────────────
CREATE TABLE IF NOT EXISTS netsentry.pcap_segments
(
    tenant_id      LowCardinality(String),
    probe_id       LowCardinality(String),
    segment_id     UInt32,                              -- probe 内单调递增
    name           String,                              -- 文件名 (cap-w0-xxx.pcap)
    store_node     LowCardinality(String) DEFAULT 'local', -- 多机部署时标识存储节点
    path           String,                              -- 完整路径或对象存储 URI
    worker_id      UInt8,                               -- capture worker 编号
    ts_start       DateTime64(9) CODEC(Delta, ZSTD(3)), -- 段内首包时间戳（纳秒精度）
    ts_end         DateTime64(9) CODEC(Delta, ZSTD(3)), -- 段内末包时间戳
    bytes          UInt64 CODEC(Delta, ZSTD(3)),        -- 文件大小（字节）
    packets        UInt64 CODEC(Delta, ZSTD(3)),        -- 包数（.idx 记录数）
    sealed_at      DateTime,                            -- 封口时间
    -- 下游处理状态
    zeek_done      UInt8 DEFAULT 0,                     -- Zeek 已处理
    flowfeat_done  UInt8 DEFAULT 0                      -- flowfeat 已处理
)
ENGINE = ReplacingMergeTree(sealed_at)
PARTITION BY (tenant_id, toYYYYMM(sealed_at))
ORDER BY (tenant_id, probe_id, segment_id)
SETTINGS index_granularity = 256;


-- ─────────────────────────────────────────────────────────────────────────────
-- SSH 审计会话（banner + 认证结果）
-- ─────────────────────────────────────────────────────────────────────────────
CREATE TABLE IF NOT EXISTS netsentry.ssh_sessions
(
    tenant_id      LowCardinality(String),
    probe_id       LowCardinality(String),
    timestamp      DateTime64(3) CODEC(Delta, ZSTD(3)),
    src_ip         String,
    dst_ip         String,
    src_port       UInt16,
    dst_port       UInt16,
    client_banner  String,                     -- SSH-2.0-OpenSSH_8.9p1 ...
    server_banner  String,                     -- SSH-2.0-OpenSSH_9.0 ...
    auth_method    LowCardinality(String),     -- password/publickey/keyboard-interactive/none
    auth_result    LowCardinality(String),     -- success/fail/unknown
    client_version String,                     -- parsed from banner
    server_version String,                     -- parsed from banner
    process_pid    Int32,
    process_name   LowCardinality(String),
    direction      LowCardinality(String)
)
ENGINE = MergeTree
PARTITION BY (tenant_id, toYYYYMM(timestamp))
ORDER BY (tenant_id, probe_id, timestamp, src_ip)
TTL toDateTime(timestamp) + INTERVAL 30 DAY;

-- ─────────────────────────────────────────────────────────────────────────────
-- Syslog 审计会话（UDP 514）
-- ─────────────────────────────────────────────────────────────────────────────
CREATE TABLE IF NOT EXISTS netsentry.syslog_sessions
(
    tenant_id      LowCardinality(String),
    probe_id       LowCardinality(String),
    timestamp      DateTime64(3) CODEC(Delta, ZSTD(3)),
    src_ip         String,
    dst_ip         String,
    src_port       UInt16,
    dst_port       UInt16,
    facility       LowCardinality(String),     -- kern/user/mail/auth/...
    severity       LowCardinality(String),     -- emergency/alert/critical/error/warning/notice/info/debug
    hostname       String,                     -- origin hostname
    tag            String,                     -- program/tag
    message        String,                     -- syslog message body
    process_pid    Int32,
    process_name   LowCardinality(String),
    direction      LowCardinality(String)
)
ENGINE = MergeTree
PARTITION BY (tenant_id, toYYYYMM(timestamp))
ORDER BY (tenant_id, probe_id, timestamp, src_ip)
TTL toDateTime(timestamp) + INTERVAL 30 DAY;

-- ─────────────────────────────────────────────────────────────────────────────
-- NetBIOS 审计会话（NBNS/NBSS, UDP/TCP 137-139）
-- ─────────────────────────────────────────────────────────────────────────────
CREATE TABLE IF NOT EXISTS netsentry.netbios_sessions
(
    tenant_id      LowCardinality(String),
    probe_id       LowCardinality(String),
    timestamp      DateTime64(3) CODEC(Delta, ZSTD(3)),
    src_ip         String,
    dst_ip         String,
    src_port       UInt16,
    dst_port       UInt16,
    protocol       LowCardinality(String),     -- UDP/TCP
    nbns_name      String,                     -- NetBIOS name queried/registered
    nbns_type      LowCardinality(String),     -- NB/NBSTAT/NAME_QUERY/NAME_REG/...
    service_type   LowCardinality(String),     -- Workstation/File Server/...
    operation      LowCardinality(String),     -- query/registration/response/positive/negative
    resource       String,                     -- resource name
    status         LowCardinality(String),     -- success/conflict/unknown
    process_pid    Int32,
    process_name   LowCardinality(String),
    direction      LowCardinality(String)
)
ENGINE = MergeTree
PARTITION BY (tenant_id, toYYYYMM(timestamp))
ORDER BY (tenant_id, probe_id, timestamp, src_ip)
TTL toDateTime(timestamp) + INTERVAL 30 DAY;


-- ─────────────────────────────────────────────────────────────────────────────
-- Causal Edges: 因果关系图边表。
--   - 由 agent 的 Causal Linker 从 transaction 时序+内容推断
--   - R1: DNS→Connect (dns_answer → tcp_syn within 5s)
--   - R8: Same-Session Sequence (tx_n → tx_n+1 within same session)
--   - 支持从任意 transaction BFS 展开完整攻击链
-- ─────────────────────────────────────────────────────────────────────────────
CREATE TABLE IF NOT EXISTS netsentry.causal_edges
(
    tenant_id      LowCardinality(String),
    probe_id       LowCardinality(String),
    cause_tx_id    UInt64,                          -- 因 transaction ID
    effect_tx_id   UInt64,                          -- 果 transaction ID
    rule_id        LowCardinality(String),          -- R1/R2/.../R8
    confidence     Float32,                         -- 置信度 (0-1)
    ts             DateTime64(3) CODEC(Delta, ZSTD(3)), -- 边创建时间
    -- 便于查询的冗余字段
    cause_type     LowCardinality(String),          -- dns_query/http_request/tls_handshake/...
    effect_type    LowCardinality(String),          -- dns_query/http_request/tls_handshake/...
    cause_ts       DateTime64(3),                   -- cause transaction 时间戳
    effect_ts      DateTime64(3),                   -- effect transaction 时间戳
    -- 因果元数据
    cause_session_id  UInt64,                       -- cause 所属 session
    effect_session_id UInt64                        -- effect 所属 session
)
ENGINE = MergeTree
PARTITION BY (tenant_id, toYYYYMM(ts))
ORDER BY (tenant_id, probe_id, cause_tx_id, effect_tx_id)
TTL toDateTime(ts) + INTERVAL 90 DAY;

-- ─────────────────────────────────────────────────────────────────────────────
-- DeepShield Server 兼容列：server 对所有 netsentry.* 表执行
--   CREATE TABLE IF NOT EXISTS ... (received_at DateTime, agent_id UInt32, org_id UInt16, ...)
--   ENGINE = MergeTree PARTITION BY toYYYYMMDD(received_at) ORDER BY (agent_id, received_at)
-- 如果 server 先建表，NetSentry 的 CREATE IF NOT EXISTS 不会覆盖；
-- 如果 NetSentry 先建表，server 的 CREATE IF NOT EXISTS 也不会覆盖。
-- 以下 ALTER 确保无论谁先建表，三个 server 必需列都存在。
-- ─────────────────────────────────────────────────────────────────────────────
ALTER TABLE netsentry.session_flows     ADD COLUMN IF NOT EXISTS received_at DateTime DEFAULT now();
ALTER TABLE netsentry.session_flows     ADD COLUMN IF NOT EXISTS agent_id UInt32 DEFAULT 0;
ALTER TABLE netsentry.session_flows     ADD COLUMN IF NOT EXISTS org_id UInt16 DEFAULT 0;
ALTER TABLE netsentry.flow_features     ADD COLUMN IF NOT EXISTS received_at DateTime DEFAULT now();
ALTER TABLE netsentry.flow_features     ADD COLUMN IF NOT EXISTS agent_id UInt32 DEFAULT 0;
ALTER TABLE netsentry.flow_features     ADD COLUMN IF NOT EXISTS org_id UInt16 DEFAULT 0;
ALTER TABLE netsentry.l2_frames         ADD COLUMN IF NOT EXISTS received_at DateTime DEFAULT now();
ALTER TABLE netsentry.l2_frames         ADD COLUMN IF NOT EXISTS agent_id UInt32 DEFAULT 0;
ALTER TABLE netsentry.l2_frames         ADD COLUMN IF NOT EXISTS org_id UInt16 DEFAULT 0;
ALTER TABLE netsentry.dns_sessions      ADD COLUMN IF NOT EXISTS received_at DateTime DEFAULT now();
ALTER TABLE netsentry.dns_sessions      ADD COLUMN IF NOT EXISTS agent_id UInt32 DEFAULT 0;
ALTER TABLE netsentry.dns_sessions      ADD COLUMN IF NOT EXISTS org_id UInt16 DEFAULT 0;
ALTER TABLE netsentry.http_sessions     ADD COLUMN IF NOT EXISTS received_at DateTime DEFAULT now();
ALTER TABLE netsentry.http_sessions     ADD COLUMN IF NOT EXISTS agent_id UInt32 DEFAULT 0;
ALTER TABLE netsentry.http_sessions     ADD COLUMN IF NOT EXISTS org_id UInt16 DEFAULT 0;
ALTER TABLE netsentry.dns_transactions  ADD COLUMN IF NOT EXISTS received_at DateTime DEFAULT now();
ALTER TABLE netsentry.dns_transactions  ADD COLUMN IF NOT EXISTS agent_id UInt32 DEFAULT 0;
ALTER TABLE netsentry.dns_transactions  ADD COLUMN IF NOT EXISTS org_id UInt16 DEFAULT 0;
ALTER TABLE netsentry.http_transactions ADD COLUMN IF NOT EXISTS received_at DateTime DEFAULT now();
ALTER TABLE netsentry.http_transactions ADD COLUMN IF NOT EXISTS agent_id UInt32 DEFAULT 0;
ALTER TABLE netsentry.http_transactions ADD COLUMN IF NOT EXISTS org_id UInt16 DEFAULT 0;
ALTER TABLE netsentry.tls_sessions      ADD COLUMN IF NOT EXISTS received_at DateTime DEFAULT now();
ALTER TABLE netsentry.tls_sessions      ADD COLUMN IF NOT EXISTS agent_id UInt32 DEFAULT 0;
ALTER TABLE netsentry.tls_sessions      ADD COLUMN IF NOT EXISTS org_id UInt16 DEFAULT 0;
ALTER TABLE netsentry.icmp_sessions     ADD COLUMN IF NOT EXISTS received_at DateTime DEFAULT now();
ALTER TABLE netsentry.icmp_sessions     ADD COLUMN IF NOT EXISTS agent_id UInt32 DEFAULT 0;
ALTER TABLE netsentry.icmp_sessions     ADD COLUMN IF NOT EXISTS org_id UInt16 DEFAULT 0;
ALTER TABLE netsentry.alert_logs        ADD COLUMN IF NOT EXISTS received_at DateTime DEFAULT now();
ALTER TABLE netsentry.alert_logs        ADD COLUMN IF NOT EXISTS agent_id UInt32 DEFAULT 0;
ALTER TABLE netsentry.alert_logs        ADD COLUMN IF NOT EXISTS org_id UInt16 DEFAULT 0;
ALTER TABLE netsentry.pcap_segments     ADD COLUMN IF NOT EXISTS received_at DateTime DEFAULT now();
ALTER TABLE netsentry.pcap_segments     ADD COLUMN IF NOT EXISTS agent_id UInt32 DEFAULT 0;
ALTER TABLE netsentry.pcap_segments     ADD COLUMN IF NOT EXISTS org_id UInt16 DEFAULT 0;
ALTER TABLE netsentry.causal_edges      ADD COLUMN IF NOT EXISTS received_at DateTime DEFAULT now();
ALTER TABLE netsentry.causal_edges      ADD COLUMN IF NOT EXISTS agent_id UInt32 DEFAULT 0;
ALTER TABLE netsentry.causal_edges      ADD COLUMN IF NOT EXISTS org_id UInt16 DEFAULT 0;
ALTER TABLE netsentry.ssh_sessions      ADD COLUMN IF NOT EXISTS received_at DateTime DEFAULT now();
ALTER TABLE netsentry.ssh_sessions      ADD COLUMN IF NOT EXISTS agent_id UInt32 DEFAULT 0;
ALTER TABLE netsentry.ssh_sessions      ADD COLUMN IF NOT EXISTS org_id UInt16 DEFAULT 0;
ALTER TABLE netsentry.syslog_sessions   ADD COLUMN IF NOT EXISTS received_at DateTime DEFAULT now();
ALTER TABLE netsentry.syslog_sessions   ADD COLUMN IF NOT EXISTS agent_id UInt32 DEFAULT 0;
ALTER TABLE netsentry.syslog_sessions   ADD COLUMN IF NOT EXISTS org_id UInt16 DEFAULT 0;
ALTER TABLE netsentry.netbios_sessions  ADD COLUMN IF NOT EXISTS received_at DateTime DEFAULT now();
ALTER TABLE netsentry.netbios_sessions  ADD COLUMN IF NOT EXISTS agent_id UInt32 DEFAULT 0;
ALTER TABLE netsentry.netbios_sessions  ADD COLUMN IF NOT EXISTS org_id UInt16 DEFAULT 0;

-- ─────────────────────────────────────────────────────────────────────────────
-- 流量分钟级聚合（供 NetVisor 系统信息 / 流量概况 的 日/周/月 曲线）
-- Agent 每 60 秒写入一行；日=raw 1min, 周=在查询侧再聚合到 15min,
-- 月=聚合到 1h。TTL 90d 覆盖"月"tab 30 天窗口 + 缓冲。
-- ─────────────────────────────────────────────────────────────────────────────
CREATE TABLE IF NOT EXISTS netsentry.traffic_metrics_1m
(
    tenant_id      LowCardinality(String),
    probe_id       LowCardinality(String),
    timestamp      DateTime,     -- 分钟起点 (Unix minute aligned)
    avg_bps        UInt64,       -- 平均比特率 (bytes*8/60)
    max_bps        UInt64,       -- 峰值 (每秒最大 * 8)
    avg_pps        UInt64,       -- 平均包速率
    max_pps        UInt64,       -- 峰值包速率
    new_conns      UInt64,       -- 该分钟内 finalize 的 flow 数
    online_users   UInt32        -- 该分钟内出现过的不同源 IP 数
)
ENGINE = MergeTree
PARTITION BY (tenant_id, toYYYYMM(timestamp))
ORDER BY (tenant_id, probe_id, timestamp)
TTL toDateTime(timestamp) + INTERVAL 90 DAY;
