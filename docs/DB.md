# NetSentry 数据库表参考

> **存储引擎**：ClickHouse（列式 OLAP，ZSTD 压缩）  
> **数据库名**：`netsentry`  
> **Schema 定义**：[`schema/clickhouse.sql`](../schema/clickhouse.sql)  
> **多租户**：所有表均以 `(tenant_id, probe_id)` 作前缀，分区键包含 `tenant_id`，保证租户级 partition pruning。  
> **Server 兼容列**：每张表均通过 ALTER 追加 `received_at DateTime`、`agent_id UInt32`、`org_id UInt16`，供 DeepShield Server 统一管理。

---

## 一览表

| # | 表名 | 粒度 | 来源 | TTL | 说明 |
|---|------|------|------|-----|------|
| 1 | `session_flows` | 每流（五元组聚合） | capture → agent 实时 | 7d | 核心流量表，含 nDPI 分类 + 安全指纹 |
| 2 | `flow_features` | 每连接 | lzprobe 离线分析 PCAP 段 | 7d | 流特征向量（统计 + FFT + TCP 指标） |
| 3 | `l2_frames` | 每 L2 帧 / 每 IP 流的链路层视图 | capture → agent 实时 | 14d | 链路层分析（ARP/LLDP/STP/EAPOL…） |
| 4 | `tls_sessions` | 每 TLS 握手 | agent 重组+解析 | 无 TTL | TLS 会话（JA3/证书/握手延迟） |
| 5 | `ssh_sessions` | 每 SSH 会话 | agent 解析 | 30d | SSH banner + 认证结果 |
| 6 | `dns_transactions` | 每 DNS 查询-响应对 | agent DNSCorrelator | 30d | DNS 事务（含延迟，替代已废弃的 dns_sessions） |
| 7 | `http_transactions` | 每 HTTP 请求-响应对 | agent HTTPCorrelator | 30d | HTTP 事务（含延迟，替代已废弃的 http_sessions） |
| 8 | `alert_logs` | 每条告警 | agent 告警引擎 | 180d | 规则/nDPI Risk/ARP/流量异常告警 |
| 9 | `maltrail_events` | 每条威胁事件 | Maltrail 外部 sensor | 无 TTL | 外部威胁情报事件 |
| 10 | `process_stats` | 每进程 × 每窗口 | agent 进程追踪 | 无 TTL | 进程级流量统计（SummingMergeTree） |
| 11 | `probe_metrics` | 每采集周期 | agent 指标收集 | 30d | 探针性能指标（pps/bps/cpu/mem） |
| 12 | `probe_health` | 每健康检查周期 | agent 运维监控 | 90d | 探针综合健康状态 |
| 13 | `pcap_segments` | 每 PCAP 段文件 | agent 段清单 | 无 TTL | PCAP 段索引（ReplacingMergeTree） |
| 14 | `traffic_metrics_1m` | 每分钟 | agent 流量聚合 | 90d | 分钟级流量曲线（bps/pps/连接数/在线用户） |
| 15 | `causal_edges` | 每因果关系边 | agent Causal Linker | 90d | 因果图边表（DNS→Connect 等） |
| 16 | `zeek_conn` | 每连接 | Zeek 离线分析 | 90d | Zeek conn.log |
| 17 | `zeek_dns` | 每 DNS 事务 | Zeek 离线分析 | 90d | Zeek dns.log |
| 18 | `zeek_http` | 每 HTTP 事务 | Zeek 离线分析 | 90d | Zeek http.log |
| 19 | `zeek_ssl` | 每 TLS 握手 | Zeek 离线分析 | 90d | Zeek ssl.log |
| 20 | `zeek_files` | 每文件传输 | Zeek 离线分析 | 90d | Zeek files.log |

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

### 7. `dns_transactions` — DNS 事务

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

### 12. `http_transactions` — HTTP 事务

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

### 13. `alert_logs` — 告警日志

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

### 14. `maltrail_events` — 外部威胁事件

**粒度**：每条 Maltrail sensor 上报的事件一行。

| 字段 | 类型 | 说明 |
|------|------|------|
| `sensor_name` | LowCardinality(String) | 传感器名称 |
| 五元组 | — | src_ip, dst_ip, src_port, dst_port, protocol |
| `trail_type` | LowCardinality(String) | 威胁类型 |
| `trail` | String | 匹配的 IoC 值 |
| `info/reference` | String | 威胁描述/参考链接 |

---

### 15. `process_stats` — 进程级统计

**粒度**：每个进程 × 每统计窗口一行。

**引擎**：SummingMergeTree（自动合并聚合）

| 字段 | 类型 | 说明 |
|------|------|------|
| `process_pid` | Int32 | 进程 PID |
| `process_name` | LowCardinality(String) | 进程名 |
| `process_exe` | String | 可执行文件路径 |
| `packets_in/packets_out` | UInt64 | 入站/出站包数 |
| `bytes_in/bytes_out` | UInt64 | 入站/出站字节 |
| `conn_count` | UInt32 | 连接数 |

---

### 16. `probe_metrics` — 探针性能指标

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

### 17. `probe_health` — 探针健康状态

**粒度**：每个探针每健康检查周期一行。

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

### 18. `pcap_segments` — PCAP 段清单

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

### 19. `traffic_metrics_1m` — 分钟级流量聚合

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

### 20. `causal_edges` — 因果关系图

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

---

### 21-25. Zeek 离线分析表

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
           ┌──────────┐
           │  网络接口  │
           └────┬─────┘
                │ 镜像/SPAN
         ┌──────▼──────┐
         │   capture   │  Rust, libpcap + nDPI
         │ (per-worker)│
         └──────┬──────┘
                │ SHM IPC (v6 wire format)
         ┌──────▼──────┐
         │    agent    │  Go, 实时解析 + 告警 + 聚合
         └──┬──┬──┬────┘
            │  │  │
    ┌───────┘  │  └──────────────────┐
    ▼          ▼                      ▼
 session_  tls/ssh                alert_logs
  flows    _sessions              maltrail
           dns/http               _events
           _transactions

         ┌──────────────┐
         │ Zeek + lzprobe│  离线 PCAP 段分析
         └──────┬───────┘
                │
    ┌───────────┼────────────┐
    ▼           ▼            ▼
 zeek_conn   zeek_dns     flow_features
 zeek_http   zeek_ssl
 zeek_files

         ┌──────────────┐
         │ agent 定时任务 │
         └──────┬───────┘
                │
    ┌───────────┼──────────────────┐
    ▼           ▼                  ▼
 probe_      probe_health      traffic_
 metrics     pcap_segments     metrics_1m
             causal_edges
```
