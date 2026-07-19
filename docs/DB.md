# NetSentry 数据库表参考

> **存储引擎**：ClickHouse（列式 OLAP，ZSTD 压缩）  
> **数据库名**：`netsentry`  
> **Schema 定义**：[`schema/clickhouse.sql`](../schema/clickhouse.sql) + 各模块内联 DDL  
> **多租户**：所有表均以 `(tenant_id, probe_id)` 作前缀，分区键包含 `tenant_id`，保证租户级 partition pruning。  
> **Server 兼容列**：主表均通过 ALTER 追加 `received_at DateTime`、`agent_id UInt32`、`org_id UInt16`，供 DeepShield Server 统一管理。  
> **自愈迁移**：所有表使用 `CREATE TABLE IF NOT EXISTS` + `ALTER ... ADD COLUMN IF NOT EXISTS`，新旧部署无需手动 DDL。

---

## 一览表

| # | 表名 | 粒度 | 来源 | TTL | 引擎 | 说明 |
|---|------|------|------|-----|------|------|
| 1 | `session_flows` | 每流（五元组聚合） | capture → agent 实时 | 7d | MergeTree | 核心流量表，含 nDPI 分类 + 安全指纹 |
| 2 | `flow_features` | 每连接 | lzprobe 离线 / 在线流特征 | 7d | MergeTree | 流特征向量（统计 + FFT + TCP 指标），113 维 |
| 3 | `l2_frames` | 每 L2 帧 / IP 流链路层视图 | capture → agent 实时 | 14d | MergeTree | 链路层分析（ARP/LLDP/STP/EAPOL…） |
| 4 | `tls_sessions` | 每 TLS 握手 | agent 重组+解析 | 无 TTL | MergeTree | TLS 会话（JA3/JA3S/证书/握手延迟） |
| 5 | `ssh_sessions` | 每 SSH 会话 | agent 解析 | 30d | MergeTree | SSH banner + 认证结果 |
| 6 | `dns_transactions` | 每 DNS 查询-响应对 | agent DNSCorrelator | 30d | MergeTree | DNS 事务（含延迟） |
| 7 | `http_transactions` | 每 HTTP 请求-响应对 | agent HTTPCorrelator | 30d | MergeTree | HTTP 事务（含延迟） |
| 8 | `alert_logs` | 每条告警 | agent 告警引擎 | 180d | MergeTree | 规则/nDPI Risk/ARP/流量异常告警 |
| 9 | `ioc_hits` | 每条 IOC 命中 | agent IOC 匹配引擎 | 180d | MergeTree | 威胁情报匹配结果 |
| 10 | `iocs_local` | 每条 IOC 指标 | intel-puller 拉取 | 无 TTL | ReplacingMergeTree | 本地 IOC 指标库索引 |
| 11 | `suricata_events` | 每条 IDS 事件 | Suricata eve.json 入库 | 180d | MergeTree | IDS 签名检测事件 |
| 12 | `maltrail_events` | 每条威胁事件 | Maltrail 外部 sensor | 无 TTL | MergeTree | 外部威胁情报事件 |
| 13 | `process_stats` | 每进程 × 每窗口 | agent 进程追踪 | 无 TTL | SummingMergeTree | 进程级流量统计 |
| 14 | `probe_metrics` | 每采集周期 | agent 指标收集 | 30d | MergeTree | 探针性能指标（pps/bps/cpu/mem） |
| 15 | `probe_health` | 每健康检查周期 | agent 运维监控 | 90d | MergeTree | 探针综合健康状态 |
| 16 | `pcap_segments` | 每 PCAP 段文件 | agent 段清单 | 无 TTL | ReplacingMergeTree | PCAP 段索引 |
| 17 | `traffic_metrics_1m` | 每分钟 | agent 流量聚合 | 90d | MergeTree | 分钟级流量曲线 |
| 18 | `causal_edges` | 每因果关系边 | agent Causal Linker | 90d | MergeTree | 因果图边表（DNS→Connect 等） |
| 19 | `security_events` | 每条安全检测事件 | 安全分析引擎 | 90d | MergeTree | 多分析器产出的统一事件表 |
| 20 | `domain_risk_scores` | 每域名 | 安全分析引擎 | 无 TTL | ReplacingMergeTree | 域名风险评分（6 信号加权） |
| 21 | `incident_chains` | 每攻击链 | 安全分析引擎 | 无 TTL | ReplacingMergeTree | Kill Chain 关联事件 |
| 22 | `security_daily_stats` | 每天 | 安全分析引擎 | 无 TTL | ReplacingMergeTree | 每日安全态势摘要 |
| 23 | `zeek_conn` | 每连接 | Zeek 离线分析 | 90d | MergeTree | Zeek conn.log |
| 24 | `zeek_dns` | 每 DNS 事务 | Zeek 离线分析 | 90d | MergeTree | Zeek dns.log |
| 25 | `zeek_http` | 每 HTTP 事务 | Zeek 离线分析 | 90d | MergeTree | Zeek http.log |
| 26 | `zeek_ssl` | 每 TLS 握手 | Zeek 离线分析 | 90d | MergeTree | Zeek ssl.log |
| 27 | `zeek_files` | 每文件传输 | Zeek 离线分析 | 90d | MergeTree | Zeek files.log |

**共计 27 张表**，分为 5 大类：
- **核心流量**（#1-7）：实时协议会话 + 特征向量
- **安全检测**（#8-12）：告警 + IOC + IDS + 外部威胁
- **运维监控**（#13-18）：进程/性能/健康/PCAP/流量聚合/因果图
- **安全分析**（#19-22）：分析引擎产出
- **Zeek 离线**（#23-27）：PCAP 段离线深度协议分析

---

## 详细字段说明

### 1. `session_flows` — 流量会话（核心表）

**粒度**：每个活跃五元组（src_ip, dst_ip, src_port, dst_port, protocol）每快照周期一行。capture 进程实时推送，agent 聚合后写入。

**引擎**：MergeTree  
**分区**：`(tenant_id, toYYYYMM(timestamp))`  
**排序键**：`(tenant_id, probe_id, timestamp, flow_hash)`  
**TTL**：7 天

| 字段 | 类型 | 说明 |
|------|------|------|
| `tenant_id` | LowCardinality(String) | 租户 ID |
| `probe_id` | LowCardinality(String) | 探针 ID |
| `timestamp` | DateTime64(3) | 快照时间戳（毫秒精度） |
| `src_ip` | String | 源 IP |
| `dst_ip` | String | 目的 IP |
| `src_port` | UInt16 | 源端口 |
| `dst_port` | UInt16 | 目的端口 |
| `protocol` | LowCardinality(String) | L4 协议（TCP/UDP/ICMP/…） |
| `packet_count` | UInt64 | 累计包数 |
| `bytes_count` | UInt64 | 累计字节数 |
| `duration_ms` | UInt32 | 流持续时间（毫秒） |
| `session_type` | LowCardinality(String) | L7 协议族：DNS/HTTP/TLS/ICMP/Other |
| `direction` | LowCardinality(String) | 方向：inbound/outbound/internal/unknown |
| `flow_hash` | UInt64 | 五元组哈希，用于关联其他表 |
| **nDPI 分类** | | |
| `master_proto` | LowCardinality(String) | nDPI 主协议，如 "TLS" |
| `app_proto` | LowCardinality(String) | nDPI 应用协议，如 "YOUTUBE" |
| `category` | LowCardinality(String) | nDPI 分类，如 "MEDIA"/"VPN"/"MALWARE" |
| `ndpi_risk` | UInt64 | NDPI_RISK_* 位图 |
| `ndpi_final` | UInt8 | 1 = nDPI 分类已定型 |
| `host_server_name` | String | nDPI 提取的主机名（DNS query/HTTP Host/TLS SNI/QUIC SNI） |
| `segment_ids` | Array(UInt32) | 该流跨越的 PCAP 段 ID 列表（O(K) PCAP 提取） |
| **v5 安全字段** | | |
| `ja3_hash` | String | JA3 客户端指纹（hex） |
| `ja3s_hash` | String | JA3S 服务端指纹（hex） |
| `tls_version` | UInt16 | TLS 版本号（0x0303=TLS1.2, 0x0304=TLS1.3） |
| `tls_cert_sha1` | String | 首张证书 SHA1（hex） |
| `http_method` | LowCardinality(String) | HTTP 请求方法（GET/POST/…） |
| `http_status` | UInt16 | HTTP 响应状态码 |
| `dns_answers` | String | DNS 应答 IP（逗号分隔） |
| `dns_answer_count` | UInt8 | DNS 应答数 |
| **v6 扩展 nDPI 字段** | | |
| `confidence` | UInt8 | nDPI 识别置信度 |
| `ja4_client` | String | JA4 客户端指纹 |
| `ssh_hassh_client` | String | SSH HASSH 客户端指纹 |
| `ssh_hassh_server` | String | SSH HASSH 服务端指纹 |
| `tls_alpn` | LowCardinality(String) | TLS ALPN 协商结果 |
| `tls_issuer_dn` | String | TLS 证书颁发者 DN |
| `tls_subject_dn` | String | TLS 证书主题 DN |
| `http_url` | String | HTTP 请求 URL |
| `http_user_agent` | String | HTTP User-Agent |
| `http_content_type` | LowCardinality(String) | HTTP 响应 Content-Type |
| `http_server` | LowCardinality(String) | HTTP 响应 Server 头 |

---

### 2. `flow_features` — 流特征向量

**粒度**：每条连接一行（Zeek conn.log 风格），由 lzprobe 离线分析 sealed PCAP 段后写入。

**引擎**：MergeTree | **TTL**：7 天

| 字段 | 类型 | 说明 |
|------|------|------|
| `timestamp` | DateTime64(6) | 连接起始时间（微秒精度） |
| `flow_hash` | UInt64 | 与 session_flows 对齐 |
| `uid` | String | lzprobe 连接 UID |
| `src_ip/dst_ip` | String | 发起方/响应方 IP |
| `src_port/dst_port` | UInt16 | 端口 |
| `protocol` | LowCardinality(String) | TCP/UDP/ICMP |
| `service` | LowCardinality(String) | http/ssl/dns/… |
| `conn_state` | LowCardinality(String) | Zeek 连接状态（S0/SF/…） |
| `history` | String | Zeek 连接历史字符串 |
| `duration` | Float64 | 持续时长（秒） |
| `up_bytes/down_bytes` | UInt64 | 上行/下行字节 |
| `up_pkts/down_pkts` | UInt64 | 上行/下行包数 |
| `up_iat_skewness` | Float64 | 上行 IAT 偏度 |
| `down_iat_skewness` | Float64 | 下行 IAT 偏度 |
| `up_rtt_avg/down_rtt_avg` | Float64 | 上行/下行 RTT 均值 |
| `up_rexmt_data_pkts` | UInt32 | 上行 TCP 重传包数 |
| `down_rexmt_data_pkts` | UInt32 | 下行 TCP 重传包数 |
| `bulk_trans_transitions` | UInt32 | 批量传输状态转换次数 |
| `time_spent_in_bulk` | Float64 | 处于批量传输的时间 |
| `features` | String | 完整特征向量（JSON：size/iat/rtt 分布 + FFT + TCP 统计） |
| `seg_file` | String | 来源 PCAP 段文件名 |

---

### 3. `l2_frames` — 链路层帧

**粒度**：每个 L2-only 帧（ARP/LLDP/STP…）或 IP 流的链路层视图一行。

**引擎**：MergeTree | **TTL**：14 天  
**排序键**：`(tenant_id, probe_id, timestamp, l2_proto)`

| 字段 | 类型 | 说明 |
|------|------|------|
| `src_mac/dst_mac` | String | MAC 地址 |
| `ether_type` | UInt16 | 外层 EtherType（0x0800=IPv4, 0x86DD=IPv6, 0x0806=ARP…） |
| `inner_ether_type` | UInt16 | 内层 EtherType（VLAN/QinQ 剥离后） |
| `l2_proto` | UInt8 | L2 协议枚举：0=EthernetII, 1=ARP, 2=RARP, 3=LLDP, 4=EAPOL, 5=VLAN, 6=QinQ, 7=MPLS, 8/9=PPPoE, 11=STP, 12=LLC |
| `vlan_id/vlan_depth` | UInt16/UInt8 | VLAN ID 和嵌套深度 |
| `is_broadcast/is_multicast/has_l3` | UInt8 | 标志位 |
| `l3_proto` | UInt8 | L3 协议枚举（TCP=1, UDP=2, ICMP=3, ICMPv6=4…） |
| `ip_version` | UInt8 | 4/6/0（0=纯 L2） |
| `media` | LowCardinality(String) | 链路介质：ethernet/wifi/cellular/loopback/other |
| 五元组+统计 | — | src_ip, dst_ip, src_port, dst_port, protocol, packet_count, bytes_count, session_type |

---

### 4. `tls_sessions` — TLS 握手记录

**粒度**：每次 TLS 握手一行，agent 重组 TCP 流后解析。

**引擎**：MergeTree | **排序键**：`(…, timestamp, ja3_md5)` | **无 TTL**

| 字段 | 类型 | 说明 |
|------|------|------|
| 五元组 | — | src_ip, dst_ip, src_port, dst_port |
| `sni` | String | Server Name Indication |
| `ja3_md5` | FixedString(32) | JA3 客户端指纹 |
| `cert_sha1` | FixedString(40) | 证书 SHA1 指纹 |
| `tls_version` | LowCardinality(String) | TLS 版本 |
| `cipher_suite` | LowCardinality(String) | 加密套件 |
| `alpn` | LowCardinality(String) | ALPN |
| `ja3s` | FixedString(32) | JA3S 服务端指纹 |
| `cert_subject/cert_issuer` | String | 证书主题/颁发者 |
| `cert_not_before/cert_not_after` | DateTime64(3) | 证书有效期 |
| `cert_self_signed` | UInt8 | 是否自签名 |
| `tcp_connect_ms` | Float64 | TCP 握手延迟（ms） |
| `tls_handshake_ms` | Float64 | TLS 握手延迟（ms） |

---

### 5. `ssh_sessions` — SSH 审计

**粒度**：每个 SSH 会话一行。

**引擎**：MergeTree | **TTL**：30 天

| 字段 | 类型 | 说明 |
|------|------|------|
| 五元组 | — | src_ip, dst_ip, src_port, dst_port |
| `client_banner/server_banner` | String | SSH 版本 banner |
| `auth_method` | LowCardinality(String) | password/publickey/keyboard-interactive/none |
| `auth_result` | LowCardinality(String) | success/fail/unknown |
| `client_version/server_version` | String | 从 banner 解析的版本 |

---

### 6. `dns_transactions` — DNS 事务

**粒度**：每个 DNS 查询-响应配对一行（含超时未响应的孤立查询）。

**引擎**：MergeTree | **TTL**：30 天 | **来源**：agent DNSCorrelator

| 字段 | 类型 | 说明 |
|------|------|------|
| `query_ts/response_ts` | DateTime64(3) | 查询/响应时间 |
| `latency_ms` | Float32 | DNS 延迟（超时时为 0） |
| `client_ip/server_ip` | String | 客户端/服务端 IP |
| `server_port` | UInt16 | 服务端端口 |
| `txid` | UInt16 | DNS Transaction ID |
| `domain` | String | 查询域名 |
| `query_type` | LowCardinality(String) | 查询类型 |
| `rcode/rcode_text` | UInt8/LowCardinality(String) | 响应码（0=NOERROR, 3=NXDOMAIN…） |
| `response_ips` | Array(String) | 解析结果 IP 列表 |
| `timeout` | UInt8 | 1 = 超时未收到响应 |

---

### 7. `http_transactions` — HTTP 事务

**粒度**：每个 HTTP 请求-响应配对一行（HTTP/1.x 明文）。

**引擎**：MergeTree | **TTL**：30 天 | **来源**：agent HTTPCorrelator

| 字段 | 类型 | 说明 |
|------|------|------|
| `request_ts/response_ts` | DateTime64(3) | 请求/响应时间 |
| `latency_ms` | Float32 | HTTP 事务延迟 |
| `method/host/path` | String | 请求方法/主机/路径 |
| `user_agent` | String | User-Agent |
| `status_code` | UInt16 | 响应状态码 |
| `response_content_type` | LowCardinality(String) | 响应 Content-Type |
| `request_size/response_size` | UInt32 | 请求/响应大小 |
| `timeout` | UInt8 | 1 = 超时 |

---

### 8. `alert_logs` — 告警日志

**粒度**：每条告警一行。来源包括 nDPI Risk 告警、JA3 威胁匹配、端口扫描检测、ARP 欺骗、流量异常等。

**引擎**：MergeTree | **TTL**：180 天 | **排序键**：`(…, alert_level, timestamp)`

| 字段 | 类型 | 说明 |
|------|------|------|
| `rule_id` | UInt64 | 规则 ID |
| `rule_name` | String | 规则名称 |
| `rule_type` | LowCardinality(String) | 规则类型 |
| `alert_level` | LowCardinality(String) | info/warning/error/critical |
| `src_ip/dst_ip` | String | IP 地址 |
| `protocol/domain/url` | String | 协议/域名/URL |
| `details` | String | 告警详情 |
| `flow_hash` | UInt64 | 关联 session_flows |

---

### 9. `ioc_hits` — IOC 威胁情报命中

**粒度**：每条 IOC 匹配一行。agent 的 IOC 匹配引擎在每个 flow snapshot 进行实时比对。

**引擎**：MergeTree | **TTL**：180 天 | **来源**：agent IOC 匹配引擎 (`internal/pipeline/dispatcher.go`)

| 字段 | 类型 | 说明 |
|------|------|------|
| `timestamp` | DateTime64(3) | 命中时间 |
| `src_ip/dst_ip` | String | 源/目的 IP |
| `src_port/dst_port` | UInt16 | 端口 |
| `protocol` | LowCardinality(String) | 协议 |
| `indicator` | String | 匹配到的 IOC 值（IP/域名/URL/哈希） |
| `indicator_type` | LowCardinality(String) | IOC 类型：ip/domain/url/certificate |
| `category` | LowCardinality(String) | 威胁分类（c2/malware/phishing…） |
| `confidence` | Float32 | 置信度 (0-1) |
| `sources` | Array(String) | IOC 来源列表（情报 feed 名称） |
| `domain` | String | 关联域名 |
| `url` | String | 关联 URL |
| `details` | String | 补充详情 |

---

### 10. `iocs_local` — 本地 IOC 指标库

**粒度**：每条 IOC 指标一行。intel-puller 从 DeepShield Server 定期拉取并写入。

**引擎**：ReplacingMergeTree(imported_at) | **无 TTL** | **排序键**：`(type, indicator)`

| 字段 | 类型 | 说明 |
|------|------|------|
| `indicator` | String | IOC 值（IP 地址 / 域名 / URL / 证书哈希） |
| `type` | String | 类型：ip / domain / url / certificate |
| `sources` | Array(String) | 情报来源列表 |
| `threat_type` | String | 威胁类型（c2/malware/phishing/scanner…） |
| `malware_family` | String | 关联恶意软件家族 |
| `confidence` | Float32 | 置信度 (0-1) |
| `first_seen` | DateTime | 首次发现时间 |
| `last_seen` | DateTime | 最近更新时间 |
| `imported_at` | DateTime | 入库时间（版本列） |

---

### 11. `suricata_events` — IDS 签名检测事件

**粒度**：每条 Suricata eve.json 事件一行。由 results syncer 将 eve.json 解析入库。

**引擎**：MergeTree | **TTL**：180 天 | **来源**：Suricata IDS (TAP/AF_PACKET 模式)

| 字段 | 类型 | 说明 |
|------|------|------|
| `timestamp` | DateTime64(3) | 事件时间 |
| `event_type` | LowCardinality(String) | 事件类型（alert/dns/http/tls…） |
| `src_ip/dst_ip` | String | 源/目的 IP |
| `src_port/dst_port` | UInt16 | 端口 |
| `protocol` | LowCardinality(String) | 协议 |
| `alert_action` | LowCardinality(String) | 动作：allowed/blocked |
| `alert_gid` | UInt32 | 规则 GID |
| `alert_sid` | UInt32 | 规则 SID |
| `alert_rev` | UInt32 | 规则版本 |
| `alert_severity` | UInt8 | 严重级别 (1-4) |
| `alert_category` | LowCardinality(String) | 规则分类 |
| `alert_signature` | String | 规则签名描述 |
| `raw_json` | String | 原始 eve.json 记录 |

---

### 12. `maltrail_events` — 外部威胁事件

**粒度**：每条 Maltrail sensor 上报的事件一行。

**引擎**：MergeTree | **无 TTL**

| 字段 | 类型 | 说明 |
|------|------|------|
| `sensor_name` | LowCardinality(String) | 传感器名称 |
| 五元组 | — | src_ip, dst_ip, src_port, dst_port, protocol |
| `trail_type` | LowCardinality(String) | 威胁类型 |
| `trail` | String | 匹配的 IoC 值 |
| `info/reference` | String | 威胁描述/参考链接 |

---

### 13. `process_stats` — 进程级统计

**粒度**：每个进程 × 每统计窗口一行。

**引擎**：SummingMergeTree（自动合并聚合） | **无 TTL**

| 字段 | 类型 | 说明 |
|------|------|------|
| `process_pid` | Int32 | 进程 PID |
| `process_name` | LowCardinality(String) | 进程名 |
| `process_exe` | String | 可执行文件路径 |
| `packets_in/packets_out` | UInt64 | 入站/出站包数 |
| `bytes_in/bytes_out` | UInt64 | 入站/出站字节 |
| `conn_count` | UInt32 | 连接数 |

---

### 14. `probe_metrics` — 探针性能指标

**粒度**：每个探针每采集周期一行。

**引擎**：MergeTree | **TTL**：30 天

| 字段 | 类型 | 说明 |
|------|------|------|
| `packets_total/bytes_total` | UInt64 | 累计包/字节数 |
| `packets_dropped` | UInt64 | 丢包数 |
| `pps/bps` | Float64 | 实时包速率/比特率 |
| `cpu_percent` | Float32 | CPU 使用率 |
| `mem_bytes` | UInt64 | 内存使用量 |

---

### 15. `probe_health` — 探针健康状态

**粒度**：每个探针每健康检查周期一行（默认 30 秒）。

**引擎**：MergeTree | **TTL**：90 天

| 字段组 | 字段 | 说明 |
|--------|------|------|
| **整体状态** | `status` | ok/degraded/critical |
| **Capture** | `capture_alive`, `rx_packets`, `rx_bytes`, `parse_errors`, `ipc_pushed/drops`, `flow_count` | 抓包进程状态 |
| **鲁棒性** | `worker_restarts/stalls`, `iface_down_seconds`, `pcap_skipped`, `ipc_backpressure`, `flow_evictions` | 异常恢复指标 |
| **ClickHouse** | `clickhouse_alive` | 存储连通性 |
| **Agent** | `agent_alive`, `store_pushed/dropped/inserted/batch_fail`, `alerts_emitted` | agent 进程状态 |
| **系统资源** | `cpu_percent`, `mem_used/total_bytes`, `disk_free/total_bytes` | 系统资源 |
| **网络接口** | `iface_link_up`, `iface_rx/tx_errors` | 网卡状态 |

---

### 16. `pcap_segments` — PCAP 段清单

**粒度**：每个已封口（sealed）的 PCAP 段文件一行。

**引擎**：ReplacingMergeTree(sealed_at) | **无 TTL**

| 字段 | 类型 | 说明 |
|------|------|------|
| `segment_id` | UInt32 | probe 内单调递增的段 ID |
| `name` | String | 文件名（cap-w0-xxx.pcap） |
| `store_node` | LowCardinality(String) | 存储节点（多机部署时标识） |
| `path` | String | 完整路径或对象存储 URI |
| `worker_id` | UInt8 | capture worker 编号 |
| `ts_start/ts_end` | DateTime64(9) | 段内首包/末包时间戳（纳秒精度） |
| `bytes/packets` | UInt64 | 文件大小/包数 |
| `sealed_at` | DateTime | 封口时间 |
| `zeek_done/flowfeat_done` | UInt8 | 下游处理完成标志 |

---

### 17. `traffic_metrics_1m` — 分钟级流量聚合

**粒度**：每个探针每分钟一行。agent 每 60 秒写入。

**引擎**：MergeTree | **TTL**：90 天

| 字段 | 类型 | 说明 |
|------|------|------|
| `timestamp` | DateTime | 分钟对齐的起始时间 |
| `avg_bps/max_bps` | UInt64 | 平均/峰值比特率 |
| `avg_pps/max_pps` | UInt64 | 平均/峰值包速率 |
| `new_conns` | UInt64 | 该分钟新完成的流数 |
| `online_users` | UInt32 | 该分钟出现的不同源 IP 数 |

---

### 18. `causal_edges` — 因果关系图

**粒度**：每条因果推断边一行。由 agent Causal Linker 从 transaction 时序推断。

**引擎**：MergeTree | **TTL**：90 天

| 字段 | 类型 | 说明 |
|------|------|------|
| `cause_tx_id/effect_tx_id` | UInt64 | 因/果 transaction ID |
| `rule_id` | LowCardinality(String) | 推断规则（R1=DNS→Connect, R8=Same-Session…） |
| `confidence` | Float32 | 置信度（0-1） |
| `cause_type/effect_type` | LowCardinality(String) | dns_query/http_request/tls_handshake/… |
| `cause_ts/effect_ts` | DateTime64(3) | 因/果时间戳 |
| `cause_session_id/effect_session_id` | UInt64 | 所属 session ID |

**因果推断规则**：

| 规则 | 说明 |
|------|------|
| R1 | DNS→Connect：DNS 解析结果 IP 匹配后续 TCP SYN 目的 |
| R2 | Connect→HTTP：同五元组 TCP 建连后的 HTTP 请求 |
| R3 | DNS→TLS：DNS 解析后的 TLS SNI 匹配 |
| R4 | HTTP→Redirect：HTTP 3xx 重定向到新目标 |
| R5 | TLS→HTTP2：TLS 握手后的 HTTP/2 请求 |
| R6 | DNS→DNS：CNAME 链递归 |
| R7 | Cross-Protocol：同 IP 不同端口的跨协议关联 |
| R8 | Same-Session：同会话内时序相邻的事务 |

---

### 19. `security_events` — 安全检测事件（分析引擎）

**粒度**：每条检测事件一行。由安全分析引擎的各分析器产出。

**引擎**：MergeTree | **TTL**：90 天 | **来源**：`internal/analysis/` 各分析器

| 字段 | 类型 | 说明 |
|------|------|------|
| `timestamp` | DateTime | 检测时间 |
| `event_type` | LowCardinality(String) | 事件类型：dns_anomaly / beaconing / domain_risk / … |
| `severity` | LowCardinality(String) | 严重级别：info / warning / critical |
| `src_ip` | String | 源 IP |
| `dst_ip` | String | 目的 IP（可为空） |
| `domain` | String | 关联域名（可为空） |
| `port` | UInt16 | 端口 |
| `score` | Float32 | 置信度评分 (0-1) |
| `details` | String | JSON 详情（分析器特定字段） |
| `kill_chain` | LowCardinality(String) | MITRE Kill Chain 阶段 |

**Kill Chain 值**：`recon` / `delivery` / `exploit` / `install` / `c2` / `lateral` / `exfil`

---

### 20. `domain_risk_scores` — 域名风险评分（分析引擎）

**粒度**：每个域名最新一次评估（ReplacingMergeTree 自动去重保留最新）。

**引擎**：ReplacingMergeTree(timestamp) | **无 TTL** | **排序键**：`(tenant_id, probe_id, domain)`

| 字段 | 类型 | 说明 |
|------|------|------|
| `timestamp` | DateTime | 评估时间 |
| `domain` | String | 被评估域名 |
| `risk_score` | Float32 | 综合风险评分 (0-1) |
| `dga_score` | Float32 | DGA 似然评分 |
| `ioc_matched` | UInt8 | 是否命中 IOC (0/1) |
| `client_count` | UInt32 | 访问该域名的独立客户端数 |
| `query_count` | UInt32 | DNS 查询总次数 |
| `factors` | String | JSON：各信号得分明细 |

**评分权重**（默认，可通过 `config.yaml` 调整）：

| 信号 | 权重 | 说明 |
|------|------|------|
| DGA | 0.25 | 域名生成算法似然 |
| IOC | 0.20 | 威胁情报命中 |
| Client | 0.15 | 客户端分布（越少越可疑） |
| NXDOMAIN | 0.10 | NXDOMAIN 比率 |
| Frequency | 0.15 | 查询频率（归一化） |
| Length | 0.15 | 域名长度异常 |

---

### 21. `incident_chains` — 攻击链关联（分析引擎）

**粒度**：每个关联事件链一行（随更新去重）。

**引擎**：ReplacingMergeTree(updated_at) | **无 TTL** | **排序键**：`(tenant_id, probe_id, incident_id)`

| 字段 | 类型 | 说明 |
|------|------|------|
| `incident_id` | UInt64 | 自增事件链 ID |
| `created_at` | DateTime64(3) | 创建时间 |
| `updated_at` | DateTime64(3) | 最近更新时间 |
| `severity` | LowCardinality(String) | medium / high / critical |
| `score` | Float32 | 归一化评分 (0-1) |
| `kill_chain_stages` | Array(String) | 覆盖的 Kill Chain 阶段列表 |
| `involved_src_ips` | Array(String) | 涉及的源 IP |
| `involved_dst_ips` | Array(String) | 涉及的目的 IP |
| `involved_domains` | Array(String) | 涉及的域名 |
| `alert_ids` | Array(UInt64) | 关联的告警 ID |
| `summary` | String | 自然语言摘要 |

---

### 22. `security_daily_stats` — 每日安全态势（分析引擎）

**粒度**：每天一行（每日 02:00 UTC 生成昨日报告）。

**引擎**：ReplacingMergeTree | **无 TTL** | **排序键**：`(tenant_id, probe_id, date)`

| 字段 | 类型 | 说明 |
|------|------|------|
| `date` | Date | 统计日期 |
| `total_flows` | UInt64 | 当日总会话数 |
| `total_bytes` | UInt64 | 当日总字节数 |
| `unique_src_ips` | UInt32 | 独立源 IP 数 |
| `unique_dst_ips` | UInt32 | 独立目的 IP 数 |
| `alert_info` | UInt32 | info 级告警数 |
| `alert_warning` | UInt32 | warning 级告警数 |
| `alert_critical` | UInt32 | critical 级告警数 |
| `ioc_hit_count` | UInt32 | IOC 命中数 |
| `suricata_count` | UInt32 | Suricata 事件数 |
| `top_src_ips` | Array(String) | Top N 源 IP |
| `top_dst_ips` | Array(String) | Top N 目的 IP |
| `top_domains` | Array(String) | Top N 域名 |
| `risk_score` | Float32 | 每日风险评分 (0-100) |

**风险评分公式**：
```
risk_score = min(max_risk_score,
  alert_critical × weight_critical +
  alert_warning × weight_warning +
  ioc_hit_count × weight_ioc +
  suricata_count × weight_suricata)
```
默认权重：critical=10, warning=2, ioc=5, suricata=3, 上限=100。

---

### 23-27. Zeek 离线分析表

由 agent 的 Zeek worker 对 sealed PCAP 段离线分析后批量写入。每张表对应一种 Zeek 日志。

| 表名 | Zeek 日志 | 粒度 | 关键字段 |
|------|-----------|------|----------|
| `zeek_conn` | conn.log | 每连接 | uid, 五元组, service, conn_state, history, duration, bytes/pkts |
| `zeek_dns` | dns.log | 每 DNS 事务 | uid, query, qtype, rcode, answers(JSON), ttls(JSON) |
| `zeek_http` | http.log | 每 HTTP 事务 | uid, method, host, uri, user_agent, status_code, body_len |
| `zeek_ssl` | ssl.log | 每 TLS 握手 | uid, server_name(SNI), version, cipher, ja3/ja3s, cert 链, subject/issuer |
| `zeek_files` | files.log | 每文件传输 | fuid, source, mime_type, filename, seen/total_bytes, md5/sha1/sha256 |

所有 Zeek 表 **TTL = 90 天**，均含 `pcap_segment` 字段溯源到原始 PCAP 段。

---

## 数据流向

```
           ┌──────────────┐
           │   网络接口     │
           └──────┬───────┘
                  │ 镜像/SPAN
           ┌──────▼──────┐
           │   capture   │  Rust, AF_XDP + nDPI
           │ (per-worker)│
           └──────┬──────┘
                  │ SHM IPC (v6 wire format)
           ┌──────▼──────┐
           │    agent    │  Go, 实时解析 + 告警 + 聚合
           └─┬──┬──┬──┬──┘
             │  │  │  │
   ┌─────────┘  │  │  └─────────────────────────────┐
   ▼            │  ▼                                  ▼
session_flows   │  dns/http_transactions          alert_logs
l2_frames       │  tls/ssh_sessions               ioc_hits
flow_features   │                                 suricata_events
(在线提取)      ▼
          process_stats

           ┌───────────────┐
           │  intel-puller  │  IOC 情报拉取
           └──────┬────────┘
                  ▼
            iocs_local

           ┌──────────────┐
           │ Zeek + lzprobe│  离线 PCAP 段分析
           └──────┬───────┘
                  │
      ┌───────────┼────────────┐
      ▼           ▼            ▼
   zeek_conn   zeek_dns     flow_features
   zeek_http   zeek_ssl     (离线提取)
   zeek_files

           ┌──────────────────┐
           │  安全分析引擎      │  周期性 ClickHouse 读取 → 检测
           └──────┬───────────┘
                  │
      ┌───────────┼──────────────────┐
      ▼           ▼                  ▼
security_     domain_risk_       incident_chains
events        scores             security_daily_stats

           ┌──────────────┐
           │ agent 定时任务 │  运维监控 + 聚合
           └──────┬───────┘
                  │
      ┌───────────┼───────────────────┐
      ▼           ▼                   ▼
probe_metrics  probe_health      traffic_metrics_1m
               pcap_segments     causal_edges
```

---

## 数据量参考

基于单探针 1 Gbps 混合流量环境的典型数据量（24 小时）：

| 表 | 日写入行数 | 日磁盘增量 | 说明 |
|------|-----------|-----------|------|
| `session_flows` | ~5M | ~2 GB | 每流一行，nDPI 识别后写入 |
| `flow_features` | ~2M | ~1.5 GB | 每连接 113 维特征 |
| `dns_transactions` | ~2.2M | ~400 MB | 请求-响应配对 |
| `http_transactions` | ~2.1M | ~600 MB | 明文 HTTP 事务 |
| `tls_sessions` | ~1M | ~200 MB | TLS 握手 |
| `l2_frames` | ~3M | ~500 MB | L2 + IP 流链路层视图 |
| `alert_logs` | ~10K-1M | ~50-200 MB | 取决于规则数量和流量特征 |
| `ioc_hits` | ~100-10K | ~1-50 MB | 取决于 IOC 库大小和匹配率 |
| `suricata_events` | ~5K-100K | ~5-100 MB | 取决于规则集 |
| `causal_edges` | ~3.9M | ~300 MB | DNS→Connect 等因果推断 |
| `traffic_metrics_1m` | 1440 | ~100 KB | 每分钟一行 |
| `probe_health` | 2880 | ~200 KB | 每 30 秒一行 |
| `security_events` | ~100-5K | ~1-20 MB | 分析引擎检测结果 |
| `security_daily_stats` | 1 | ~1 KB | 每天一行 |

**总计**：约 **5-6 GB/天**（ZSTD 压缩后），7 天 TTL 约 35-40 GB 磁盘占用。

---

## 设计决策

| 决策 | 理由 |
|------|------|
| **MergeTree 为主** | 时序数据最佳引擎，按时间分区 + 排序，查询剪枝高效 |
| **ReplacingMergeTree** | 用于去重表（IOC 指标库、域名风险评分、PCAP 段清单、每日统计）|
| **SummingMergeTree** | 进程统计表自动聚合，减少存储 |
| **LowCardinality(String)** | 低基数字符串列（协议/状态/类型），比 Enum 灵活且等效性能 |
| **Array(String)** | IOC 来源列表、Kill Chain 阶段列表、Top IP 列表等变长集合 |
| **CODEC(Delta, ZSTD(3))** | 时间戳和计数器列使用 Delta 编码 + ZSTD 压缩，典型压缩率 10:1 |
| **按月分区** | 平衡分区数和查询效率，TTL 按时间淘汰过期数据 |
| **tenant_id + probe_id 前缀** | 所有排序键首位为租户/探针 ID，支持多租户 partition pruning |
| **flow_hash 关联** | 五元组哈希作为跨表关联键（session_flows ↔ flow_features ↔ l2_frames） |
| **Server 兼容列** | ALTER 追加 received_at/agent_id/org_id，DeepShield Server 无论先后建表均兼容 |
| **自愈迁移** | CREATE IF NOT EXISTS + ALTER ADD IF NOT EXISTS，部署升级无需 DBA 介入 |
