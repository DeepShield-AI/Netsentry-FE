# NetSentry ClickHouse Schema

本目录包含 NetSentry 探针系统的全部 ClickHouse 数据库表定义。

---

## 快速加载

```bash
# 前提：ClickHouse 已安装且 clickhouse-client 可用
clickhouse-client --multiquery < schema/clickhouse.sql
```

所有语句均使用 `CREATE TABLE IF NOT EXISTS` + `ALTER ... ADD COLUMN IF NOT EXISTS`，
**可反复执行**（幂等），不会破坏已有数据。

> `install.sh` 在安装完 ClickHouse 后会自动执行一次加载。

---

## 设计原则

| 原则 | 说明 |
|------|------|
| **多租户** | 每张表第一列 `tenant_id`，分区键包含它，查询自动裁剪分区 |
| **按月分区** | `PARTITION BY (tenant_id, toYYYYMM(timestamp))`，月粒度平衡分区数与裁剪效果 |
| **TTL 自动过期** | 每张表指定保留天数，过期数据由 ClickHouse 后台 merge 自动物理删除 |
| **列存压缩** | 时间戳/计数器列使用 `Delta + ZSTD(3)` 编码，典型压缩比 10:1 |
| **低基数优化** | 枚举类字段统一使用 `LowCardinality(String)`，字典编码节省存储和加速过滤 |
| **幂等迁移** | ALTER 语句补充新列，保证新旧部署执行同一脚本不报错 |
| **M3 集群就绪** | 单机使用 MergeTree；切集群时仅需替换为 ReplicatedMergeTree |

---

## 数据表一览

### 核心流量

| 表名 | 用途 | TTL | 写入方 |
|------|------|-----|--------|
| `session_flows` | 五元组聚合流（含 nDPI 分类） | 90 天 | Agent dispatcher |
| `flow_features` | lzprobe 离线流特征（ML 消费） | 90 天 | Agent flowfeat worker |
| `l2_frames` | 链路层帧明细（ARP/LLDP/L2+L3） | 14 天 | Agent dispatcher |

### 协议会话

| 表名 | 用途 | TTL | 写入方 |
|------|------|-----|--------|
| `dns_sessions` | DNS 查询/响应基础会话 | 30 天 | Agent DNS parser |
| `http_sessions` | HTTP 请求基础会话 | 30 天 | Agent HTTP parser |
| `tls_sessions` | TLS 握手 + JA3/JA4 指纹 | 无 | Agent TLS parser |
| `icmp_sessions` | ICMP echo/redirect 等 | 30 天 | Agent ICMP parser |
| `ssh_sessions` | SSH 连接审计（版本/认证/banner） | 30 天 | Agent SSH parser |
| `syslog_sessions` | Syslog 事件审计（facility/severity/message） | 30 天 | Agent Syslog parser |
| `netbios_sessions` | NetBIOS 名称/服务审计 | 30 天 | Agent NetBIOS parser |

### 安全告警

| 表名 | 用途 | TTL | 写入方 |
|------|------|-----|--------|
| `alert_logs` | 规则命中告警事件 | 180 天 | Agent alert engine |
| `maltrail_events` | Maltrail 外部 sensor 上报 | 无 | 外部 collector |

### 因果链与智能分析

| 表名 | 用途 | TTL | 写入方 |
|------|------|-----|--------|
| `causal_edges` | 因果推理边（R1-R8 规则引擎产出） | 90 天 | Agent causal linker |
| `entity_profiles` | 实体画像（主机+域名） | 无 | Agent profile aggregator |
| `baselines` | 统计基线分析 | 无 | Agent baseline engine |
| `ioc_knowledge` | IOC 知识库 | 无 | Agent IOC matcher |

### 事务（Transaction）

| 表名 | 用途 | TTL | 写入方 |
|------|------|-----|--------|
| `dns_transactions` | DNS 请求-响应事务配对 | 30 天 | Agent correlator |
| `http_transactions` | HTTP 请求-响应事务配对 | 30 天 | Agent correlator |

### Zeek 深度分析

| 表名 | 用途 | TTL | 写入方 |
|------|------|-----|--------|
| `zeek_conn` | Zeek 连接日志 | 30 天 | Agent Zeek worker |
| `zeek_dns` | Zeek DNS 日志 | 30 天 | Agent Zeek worker |
| `zeek_http` | Zeek HTTP 日志 | 30 天 | Agent Zeek worker |
| `zeek_ssl` | Zeek SSL/TLS 日志 | 30 天 | Agent Zeek worker |
| `zeek_files` | Zeek 文件日志 | 30 天 | Agent Zeek worker |

### 系统运维

| 表名 | 用途 | TTL | 写入方 |
|------|------|-----|--------|
| `process_stats` | 进程级流量统计（SummingMergeTree） | 无 | Agent dispatcher |
| `probe_metrics` | 探针性能时序（pps/bps/cpu/mem） | 30 天 | Agent metrics reporter |
| `probe_health` | 探针健康快照（运维监控面板） | 90 天 | Agent HealthCollector |
| `traffic_metrics_1m` | 1分钟粒度流量聚合指标 | 90 天 | Agent metrics aggregator |
| `pcap_segments` | PCAP 段文件索引清单 | 无 | Agent manifest store |

---

## 表详细说明

### `session_flows` — 流量会话

每条记录代表一个 **五元组聚合流**（src/dst IP + port + protocol）。  
Capture 端 nDPI 引擎识别出的 master/app/category/risk 也一并写入。

```
ORDER BY (tenant_id, probe_id, timestamp, flow_hash)
```

`flow_hash` 是五元组的一致性哈希，用于跨表关联（如关联 flow_features、alert_logs）。

---

### `flow_features` — 流特征

由 **lzprobe**（离线流特征抽取器）对全流量 PCAP 段分析产出，每个 TCP/UDP 连接一行。

特征包含：
- Zeek conn.log 风格基础字段（conn_state、history、service）
- tcptrace 风格 TCP 统计（重传、RTT）
- 包长 / IAT / RTT 分布的统计量（均值、偏度、峰度、分位数）
- IAT 序列的 FFT top-10 频率特征
- Bulk 传输模式特征

高价值标量提升为独立列（便于 `WHERE` / `ORDER BY`）；完整特征向量存于 `features` 列（JSON String），保证 schema 稳定且 ML 消费方拿到全量。

---

### `l2_frames` — 链路层帧

两类数据共存：
1. **纯 L2 帧**（`has_l3=0`）：ARP、LLDP、STP、EAPOL、MPLS 等
2. **IP 流的 L2 视图**（`has_l3=1`）：每个流快照对应的链路层信息

`ip_version` 字段（4/6/0）方便前端按 IPv4/IPv6/纯L2 分标签页。

---

### `probe_health` — 探针健康

Agent 的 HealthCollector 每 **5 秒**采集一次，记录：

| 类别 | 字段 |
|------|------|
| 整体状态 | `status`（ok / degraded / critical）、`status_reasons`（降级/严重的具体原因） |
| 运行时间 | `uptime_seconds`（系统 uptime）、`agent_uptime_seconds`（Agent 运行时长） |
| Capture 进程 | `capture_alive`、`rx_packets`、`rx_bytes`、`parse_errors`、`ipc_pushed`/`ipc_drops`、`flow_count` |
| 鲁棒性 | `worker_restarts`、`worker_stalls`、`iface_down_seconds`、`pcap_skipped`、`ipc_backpressure`、`flow_evictions` |
| Agent 进程 | `agent_alive`、`store_pushed`/`dropped`/`inserted`/`batch_fail`、`alerts_emitted` |
| 系统资源 | `cpu_percent`、`mem_used_bytes`/`mem_total_bytes`、`disk_free_bytes`/`disk_total_bytes` |
| 网络接口 | `iface_link_up`、`iface_rx_errors`/`iface_tx_errors` |

Dashboard 的"运维管理 → 探针健康"页面即以此表为数据源。

---

## 运维监控体系

Dashboard 侧边栏「运维管理」分为三个子页面，各自关注不同维度：

### 1. 探针健康 (`/ops/health`)

监控 Capture + Agent 进程及其宿主机资源。

- **API**: `GET /ops/health`（实时快照）、`GET /ops/health/history?since=&until=`（历史）
- **数据源**: `probe_health` 表 + 内存 ring（最近 30 分钟）
- **状态判定**（基于增量检测，恢复后自动回归 ok）：

| 状态 | 触发条件 |
|------|----------|
| **critical** | Capture 进程无心跳 |
| **degraded** | 网卡 link down / 本周期新增 Worker 卡死 / Worker 重启 / 存储写入失败 / IPC 背压 / PCAP 跳过 |
| **ok** | 以上均无 |

降级时 `status_reasons` 数组会列出具体问题，如 `["Worker 卡死 (+1)", "IPC 背压 (+3)"]`。

### 2. 数据库健康 (`/ops/database`)

监控 ClickHouse 连通性与存储状况。

- **API**: `GET /ops/database`
- **数据源**: ClickHouse 系统表 (`system.parts`) + 实时 ping
- **状态判定**：

| 状态 | 触发条件 |
|------|----------|
| **unreachable** | Ping 失败（连接断开） |
| **degraded** | 延迟 > 500ms |
| **ok** | Ping 成功且延迟正常 |

展示内容：
- ClickHouse 版本、服务运行时间
- 各表行数、字节数、活跃分区数
- 总数据量统计

### 3. 全流量存储 (`/ops/storage`)

监控 PCAP 全流量段文件的存储目录健康。

- **API**: `GET /ops/storage`
- **数据源**: 文件系统 (`statfs` + 目录扫描)
- **状态判定**：

| 状态 | 触发条件 |
|------|----------|
| **critical** | 磁盘剩余 < 512 MB |
| **degraded** | 磁盘剩余 < 2 GB |
| **ok** | 空间充足 |

展示内容：
- 磁盘使用率、可用空间
- PCAP 段文件数量和总大小
- 最老/最新段文件名（反映时间跨度）
- 容量规划建议

---

## 数据流向

```
                    ┌─────────────┐
  网络流量 ───────►│   Capture   │───────► /var/lib/netsentry/pcap/
                    │ (AF_PACKET) │          (全流量 PCAP 段)
                    └──────┬──────┘
                           │ IPC Ring (SHM)
                    ┌──────▼──────┐
                    │    Agent    │───────► /ops/health    (探针健康)
                    │ (dispatcher)│───────► /ops/database  (数据库健康)
                    └──────┬──────┘───────► /ops/storage   (全流量存储)
                           │ Batch INSERT
                    ┌──────▼──────┐
                    │ ClickHouse  │
                    │  netsentry  │
                    └─────────────┘
```

---

## 运维常用查询

```sql
-- 最近 1 小时告警
SELECT * FROM netsentry.alert_logs
WHERE timestamp > now() - INTERVAL 1 HOUR
ORDER BY timestamp DESC LIMIT 100;

-- 探针健康趋势（最近 30 分钟）
SELECT timestamp, status, cpu_percent, rx_packets, ipc_drops
FROM netsentry.probe_health
WHERE timestamp > now() - INTERVAL 30 MINUTE
ORDER BY timestamp;

-- 各协议流量 Top-10（按字节）
SELECT app_proto, sum(bytes_count) AS total_bytes
FROM netsentry.session_flows
WHERE timestamp > now() - INTERVAL 1 HOUR AND app_proto != ''
GROUP BY app_proto
ORDER BY total_bytes DESC LIMIT 10;

-- 流特征中重传率最高的连接
SELECT src_ip, dst_ip, dst_port, up_rexmt_data_pkts, down_rexmt_data_pkts
FROM netsentry.flow_features
WHERE timestamp > now() - INTERVAL 1 HOUR
ORDER BY (up_rexmt_data_pkts + down_rexmt_data_pkts) DESC
LIMIT 20;

-- 数据库健康：各表占用空间
SELECT table, sum(rows) AS rows, formatReadableSize(sum(bytes)) AS size
FROM system.parts
WHERE database = 'netsentry' AND active = 1
GROUP BY table ORDER BY sum(bytes) DESC;

-- ClickHouse 自身状态
SELECT version(), uptime() AS uptime_seconds;
```

---

## 迁移与升级

1. 新增列：在 `clickhouse.sql` 末尾加 `ALTER TABLE ... ADD COLUMN IF NOT EXISTS`
2. 新增表：追加 `CREATE TABLE IF NOT EXISTS`
3. 重新执行 `clickhouse-client --multiquery < schema/clickhouse.sql`

**永远不要** 在此文件中使用 `DROP TABLE` 或 `ALTER TABLE ... DROP COLUMN`。
破坏性变更请通过独立的迁移脚本执行，并在 CHANGELOG 中记录。

---

## API 端点汇总

| 端点 | 方法 | 说明 |
|------|------|------|
| `/ops/health` | GET | 探针实时健康快照 |
| `/ops/health/history?since=&until=` | GET | 探针健康历史（RFC3339） |
| `/ops/database` | GET | ClickHouse 连通/表存储统计 |
| `/ops/storage` | GET | 全流量 PCAP 存储目录健康 |
| `/store/stats` | GET | Agent 写入队列计数器 |
| `/pcap/stats` | GET | PCAP 目录基础统计 |
| `/api/causal/chains` | GET | 因果链分析结果 |
| `/api/alert/rules` | GET | 告警规则列表 |
| `/api/pcap/session/:id` | GET | 按 ID 提取 PCAP 会话 |

---

## 文件清单

```
schema/
├── clickhouse.sql   # 全部 DDL（唯一 source-of-truth）
├── postgres.sql     # PostgreSQL schema（保留，M2+ 管理面使用）
└── README.md        # 本文档
```
