# NetSentry API 参考

> 版本：2026-07-19  
> 基础端口：Agent `:7080` / Watchdog `:7090`

---

## 目录

- [安全分析 API](#安全分析-api)
- [实时数据 API](#实时数据-api)
- [历史查询 API](#历史查询-api)
- [PCAP 全流量 API](#pcap-全流量-api)
- [配置与运维 API](#配置与运维-api)
- [威胁分析 API](#威胁分析-api)
- [AI 智能哨兵 API](#ai-智能哨兵-api)
- [DeepShield Uplink API](#deepshield-uplink-api)
- [Watchdog API](#watchdog-api)

---

## 安全分析 API

安全分析引擎提供的 API，用于查询实时检测结果和手动触发分析任务。

### `GET /analysis/status`

获取分析引擎整体状态。

**参数**：无

**返回值**：

```json
{
  "enabled": true,
  "dns_anomaly": true,
  "beaconing": true,
  "domain_risk": true,
  "correlator": true,
  "daily_report": true,
  "latest_dns_count": 12,
  "latest_beaconing_count": 3,
  "latest_domain_risk_count": 45,
  "latest_incident_count": 1,
  "has_daily_stats": true
}
```

| 字段 | 类型 | 说明 |
|------|------|------|
| `enabled` | bool | 引擎是否启用 |
| `dns_anomaly` | bool | DNS 异常检测器是否激活 |
| `beaconing` | bool | Beaconing 检测器是否激活 |
| `domain_risk` | bool | 域名风险评分器是否激活 |
| `correlator` | bool | 攻击链关联器是否激活 |
| `daily_report` | bool | 每日报告生成器是否激活 |
| `latest_*_count` | int | 各检测器最新一轮结果数量 |
| `has_daily_stats` | bool | 是否已有每日统计 |

---

### `GET /analysis/dns-anomalies`

获取最新 DNS 异常检测结果（DGA 集群 / NXDOMAIN 风暴 / DNS 隧道）。

**参数**：无

**返回值**：

```json
{
  "count": 5,
  "results": [
    {
      "client_ip": "192.168.1.100",
      "anomaly_type": "dga_cluster",
      "domain_count": 47,
      "domains": ["xk3f9a2b.com", "m7y4p1zq.net", "..."],
      "score": 0.92
    },
    {
      "client_ip": "10.0.0.5",
      "anomaly_type": "nxdomain_storm",
      "nx_ratio": 0.85,
      "total_queries": 523,
      "score": 0.78
    },
    {
      "client_ip": "172.16.0.8",
      "anomaly_type": "dns_tunnel",
      "avg_query_len": 58.3,
      "total_queries": 1200,
      "score": 0.65
    }
  ]
}
```

| 字段 | 类型 | 说明 |
|------|------|------|
| `client_ip` | string | 发起异常 DNS 查询的客户端 IP |
| `anomaly_type` | string | 异常类型：`dga_cluster` / `nxdomain_storm` / `dns_tunnel` |
| `domain_count` | int | (DGA) 该客户端的疑似 DGA 域名数 |
| `domains` | []string | (DGA) 采样域名列表 |
| `nx_ratio` | float | (NXDOMAIN) NXDOMAIN 占比 |
| `total_queries` | int | (NXDOMAIN/Tunnel) 查询总数 |
| `avg_query_len` | float | (Tunnel) 平均子域名长度 |
| `score` | float | 置信度评分 (0-1) |

---

### `GET /analysis/beaconing`

获取最新 Beaconing（周期性 C2 回连）检测结果。

**参数**：无

**返回值**：

```json
{
  "count": 2,
  "results": [
    {
      "src_ip": "192.168.1.50",
      "dst_ip": "45.33.32.156",
      "dst_port": 443,
      "conn_count": 87,
      "avg_gap_sec": 60.12,
      "stddev_sec": 0.45,
      "jitter": 0.007,
      "score": 0.95
    }
  ]
}
```

| 字段 | 类型 | 说明 |
|------|------|------|
| `src_ip` | string | 源 IP（可能被感染主机） |
| `dst_ip` | string | 目的 IP（疑似 C2 服务器） |
| `dst_port` | uint16 | 目的端口 |
| `conn_count` | int | 窗口内连接次数 |
| `avg_gap_sec` | float | 平均连接间隔（秒） |
| `stddev_sec` | float | 间隔标准差（秒） |
| `jitter` | float | 抖动率 (stddev/avg)，越低越可疑 |
| `score` | float | 置信度评分 (0-1) |

---

### `GET /analysis/domain-risk`

获取最新域名风险评分结果。

**参数**：无

**返回值**：

```json
{
  "count": 30,
  "results": [
    {
      "tenant_id": "default",
      "probe_id": "probe-01",
      "timestamp": "2026-07-19T13:00:00Z",
      "domain": "suspicious-domain.xyz",
      "risk_score": 0.87,
      "dga_score": 0.72,
      "ioc_matched": 1,
      "client_count": 1,
      "query_count": 350,
      "factors": "{\"dga_score\":0.72,\"ioc_match\":1.0,\"client_anomaly\":1.0,\"nxdomain_ratio\":0.3,\"query_frequency\":0.7,\"length_anomaly\":0.6}"
    }
  ]
}
```

| 字段 | 类型 | 说明 |
|------|------|------|
| `domain` | string | 被评估的域名 |
| `risk_score` | float | 综合风险评分 (0-1) |
| `dga_score` | float | DGA 似然评分 |
| `ioc_matched` | uint8 | 是否命中 IOC (0/1) |
| `client_count` | uint32 | 访问该域名的独立客户端数 |
| `query_count` | uint32 | 查询总次数 |
| `factors` | string | JSON：各信号得分明细 |

**风险评分权重**（可通过 `config.yaml` 调整）：

| 信号 | 默认权重 | 说明 |
|------|----------|------|
| DGA | 0.25 | 域名生成算法似然 |
| IOC | 0.20 | 威胁情报命中 |
| Client | 0.15 | 客户端分布异常（单一客户端访问更可疑） |
| NXDOMAIN | 0.10 | NXDOMAIN 响应比率 |
| Frequency | 0.15 | 查询频率异常 |
| Length | 0.15 | 域名长度异常 |

---

### `GET /analysis/incidents`

获取最新攻击链（Incident Chain）关联结果。

**参数**：无

**返回值**：

```json
{
  "count": 1,
  "results": [
    {
      "tenant_id": "default",
      "probe_id": "probe-01",
      "incident_id": 1,
      "created_at": "2026-07-19T14:30:00Z",
      "updated_at": "2026-07-19T14:30:00Z",
      "severity": "critical",
      "score": 0.82,
      "kill_chain_stages": ["recon", "delivery", "c2", "exfil"],
      "involved_src_ips": ["192.168.1.100"],
      "involved_dst_ips": ["45.33.32.156", "91.189.88.161"],
      "involved_domains": ["evil-c2.xyz", "data-drop.net"],
      "alert_ids": [],
      "summary": "Multi-stage attack from 192.168.1.100 covering 4 Kill Chain stages (recon → delivery → c2 → exfil). 12 related alerts, 2 destination IPs, 2 domains involved."
    }
  ]
}
```

| 字段 | 类型 | 说明 |
|------|------|------|
| `incident_id` | uint64 | 自增事件 ID |
| `severity` | string | 严重级别：`medium` / `high` / `critical` |
| `score` | float | 归一化评分 (0-1) |
| `kill_chain_stages` | []string | 覆盖的 Kill Chain 阶段 |
| `involved_src_ips` | []string | 涉及的源 IP |
| `involved_dst_ips` | []string | 涉及的目的 IP |
| `involved_domains` | []string | 涉及的域名 |
| `summary` | string | 自然语言摘要 |

**Kill Chain 阶段映射**：

| 阶段 | 对应行为 |
|------|----------|
| `recon` | 端口扫描、DNS 枚举 |
| `delivery` | IOC 命中、恶意下载 |
| `exploit` | 漏洞利用特征 |
| `install` | 恶意软件安装 |
| `c2` | Beaconing、C2 通信 |
| `lateral` | 横向移动 |
| `exfil` | 大量数据外传 |

---

### `GET /analysis/daily-stats`

获取最新每日安全态势摘要。

**参数**：无

**返回值**（有数据时）：

```json
{
  "tenant_id": "default",
  "probe_id": "probe-01",
  "date": "2026-07-18",
  "total_flows": 5234567,
  "total_bytes": 12345678901,
  "unique_src_ips": 1234,
  "unique_dst_ips": 8765,
  "alert_info": 120,
  "alert_warning": 15,
  "alert_critical": 3,
  "ioc_hit_count": 7,
  "suricata_count": 22,
  "top_src_ips": ["192.168.1.100", "10.0.0.5", "..."],
  "top_dst_ips": ["8.8.8.8", "1.1.1.1", "..."],
  "top_domains": ["google.com", "github.com", "..."],
  "risk_score": 65.0
}
```

**返回值**（无数据时）：

```json
{"available": false}
```

| 字段 | 类型 | 说明 |
|------|------|------|
| `date` | string | 统计日期 (YYYY-MM-DD) |
| `total_flows` | uint64 | 当日总会话数 |
| `total_bytes` | uint64 | 当日总字节数 |
| `unique_src_ips` | uint32 | 独立源 IP 数 |
| `unique_dst_ips` | uint32 | 独立目的 IP 数 |
| `alert_info/warning/critical` | uint32 | 各级别告警数 |
| `ioc_hit_count` | uint32 | IOC 命中数 |
| `suricata_count` | uint32 | Suricata 事件数 |
| `top_src_ips` | []string | Top N 源 IP |
| `top_dst_ips` | []string | Top N 目的 IP |
| `top_domains` | []string | Top N 域名 |
| `risk_score` | float | 每日风险评分 (0-100) |

**风险评分计算**：

```
risk_score = critical × weight_critical + warning × weight_warning
           + ioc_hits × weight_ioc + suricata × weight_suricata
```

默认权重：critical=10, warning=2, ioc=5, suricata=3，上限 100。

---

### `POST /analysis/run?analyzer=<name>`

手动触发指定分析器执行。

**参数**：

| 参数 | 位置 | 必填 | 说明 |
|------|------|------|------|
| `analyzer` | query | 是 | 分析器名称 |

**可选 `analyzer` 值**：

| 值 | 说明 |
|----|------|
| `dns_anomaly` | DNS 异常检测 |
| `beaconing` | Beaconing 检测 |
| `domain_risk` | 域名风险评分 |
| `correlator` | 攻击链关联 |
| `daily_report` | 每日安全报告 |

**请求示例**：

```bash
curl -X POST "http://localhost:7080/analysis/run?analyzer=beaconing"
```

**成功返回值** (200)：

```json
{
  "analyzer": "beaconing",
  "result": [
    {"src_ip": "192.168.1.50", "dst_ip": "45.33.32.156", "score": 0.95, "...": "..."}
  ]
}
```

**错误返回值** (400)：

```json
{"error": "beaconing not enabled"}
```

```json
{"error": "unknown analyzer: foo"}
```

```json
{"error": "missing analyzer param", "options": "dns_anomaly, beaconing, domain_risk, correlator, daily_report"}
```

---

## 实时数据 API

从 agent 内存缓冲获取实时数据。

### `GET /health`

健康检查。

**参数**：无  
**返回值**：`{"status": "ok", "uptime": 3600}`

### `GET /version`

版本信息。

**参数**：无  
**返回值**：`{"version": "2.0.0", "build": "..."}`

### `GET /stats`

实时流量统计。

**参数**：无  
**返回值**：

```json
{
  "pps": 125000,
  "bps": 800000000,
  "flows_active": 45000,
  "protocols": {"TCP": 75, "UDP": 20, "ICMP": 5}
}
```

### `GET /ndpi/named`

nDPI 协议分布（按名称）。

**参数**：无  
**返回值**：

```json
{"TLS.Google": 35000, "HTTP": 12000, "DNS": 8000, "QUIC": 5000, "...": "..."}
```

### `GET /recent/<type>?n=<limit>`

最近事件查询（内存 ring buffer）。

**参数**：

| 参数 | 位置 | 必填 | 默认 | 说明 |
|------|------|------|------|------|
| `n` | query | 否 | 20 | 返回条数上限 |

**可用 `<type>`**：

| 路径 | 说明 |
|------|------|
| `/recent/dns` | 最近 DNS 解析 |
| `/recent/http` | 最近 HTTP 请求 |
| `/recent/tls` | 最近 TLS 握手 |
| `/recent/icmp` | 最近 ICMP 报文 |
| `/recent/ssh` | 最近 SSH 会话 |
| `/recent/syslog` | 最近 Syslog 事件 |
| `/recent/netbios` | 最近 NetBIOS 活动 |
| `/recent/alerts` | 最近告警 |
| `/recent/flows` | 最近流记录 |
| `/recent/l2events` | 最近 L2 事件 |
| `/recent/dns_transactions` | 最近 DNS 事务 |
| `/recent/http_transactions` | 最近 HTTP 事务 |

---

## 历史查询 API

从 ClickHouse 查询持久化数据。所有历史 API 支持如下公共参数：

| 参数 | 位置 | 必填 | 默认 | 说明 |
|------|------|------|------|------|
| `from` | query | 否 | 1h ago | 起始时间 (RFC3339 或 Unix 秒) |
| `to` | query | 否 | now | 结束时间 |
| `limit` | query | 否 | 100 | 返回上限 |
| `offset` | query | 否 | 0 | 分页偏移 |

### `GET /history/flows`

历史流量（会话）查询。

**额外参数**：

| 参数 | 说明 |
|------|------|
| `src_ip` | 源 IP 过滤 |
| `dst_ip` | 目的 IP 过滤 |
| `port` | 端口过滤 |
| `protocol` | 协议过滤 (TCP/UDP/ICMP) |
| `app` | nDPI 应用名过滤 |

### `GET /history/hunt`

多字段过滤会话检索（Arkime-style Hunt）。

**额外参数**：

| 参数 | 说明 |
|------|------|
| `src_ip` | 源 IP |
| `dst_ip` | 目的 IP |
| `src_port` | 源端口 |
| `dst_port` | 目的端口 |
| `protocol` | 传输层协议 |
| `app` | 应用层协议 |
| `category` | nDPI 分类 |
| `process` | 进程名 |

### 其他历史端点

| 端点 | 说明 |
|------|------|
| `GET /history/dns` | DNS 会话历史 |
| `GET /history/http` | HTTP 会话历史 |
| `GET /history/tls` | TLS 会话历史 |
| `GET /history/icmp` | ICMP 会话历史 |
| `GET /history/ssh` | SSH 会话历史 |
| `GET /history/syslog` | Syslog 事件历史 |
| `GET /history/netbios` | NetBIOS 活动历史 |
| `GET /history/alerts` | 告警历史 |
| `GET /history/flow-features` | 流特征历史 |
| `GET /history/dns_transactions` | DNS 事务历史 |
| `GET /history/http_transactions` | HTTP 事务历史 |
| `GET /history/l2frames` | L2 帧历史 |
| `GET /history/l2stats` | L2 统计 |
| `GET /history/l2timeseries` | L2 时间序列 |
| `GET /history/l2conversations` | L2 会话关系 |
| `GET /insights/overview` | 概览统计聚合 |
| `GET /insights/transactions` | 事务洞察 |

---

## PCAP 全流量 API

### `GET /pcap/stats`

存储状态。

**参数**：无  
**返回值**：`{"files": 42, "total_bytes": 52428800000, "oldest": "...", "newest": "..."}`

### `GET /pcap/files`

段文件列表。

**参数**：

| 参数 | 说明 |
|------|------|
| `from` | 起始时间 |
| `to` | 结束时间 |

### `GET /pcap/extract`

按 IP/时间范围提取 PCAP 下载。

**参数**：

| 参数 | 必填 | 说明 |
|------|------|------|
| `ip` | 是 | 目标 IP |
| `from` | 否 | 起始时间 |
| `to` | 否 | 结束时间 |

**返回值**：`application/octet-stream` (PCAP 文件)

### `GET /pcap/session`

按五元组提取会话 PCAP。

**参数**：

| 参数 | 必填 | 说明 |
|------|------|------|
| `src_ip` | 是 | 源 IP |
| `dst_ip` | 是 | 目的 IP |
| `src_port` | 是 | 源端口 |
| `dst_port` | 是 | 目的端口 |
| `protocol` | 是 | 协议号 |
| `from` | 否 | 起始时间 |
| `to` | 否 | 结束时间 |

### 其他 PCAP 端点

| 端点 | 说明 |
|------|------|
| `GET /pcap/sessions` | 批量会话 PCAP 提取 |
| `GET /pcap/session-by-id` | 按 session ID 提取 |
| `GET /pcap/session-federated` | 多机联合 PCAP 提取 |
| `GET /pcap/manifest` | PCAP 段索引清单 |
| `GET /pcap/session-index` | 会话 → 段映射索引 |

---

## 配置与运维 API

### `GET /api/config`

获取当前配置。

**参数**：无  
**返回值**：完整 JSON 格式配置

### `POST /api/config`

更新配置（自动重启相关组件）。

**请求体**：JSON 格式配置字段  
**返回值**：`{"status": "ok", "restarted": ["analysis", "suricata"]}`

### `GET /api/config/yaml`

获取原始 YAML 配置。

**参数**：无  
**返回值**：`text/yaml`

### `PUT /api/config/yaml`

写入 YAML 配置文件。

**请求体**：`text/yaml`  
**返回值**：`{"status": "saved"}`

### 运维端点

| 端点 | 方法 | 说明 |
|------|------|------|
| `GET /ops/health` | GET | 探针健康快照 |
| `GET /ops/health/history` | GET | 健康历史趋势 |
| `GET /ops/database` | GET | 数据库健康 |
| `GET /ops/storage` | GET | 全流量存储状态 |
| `GET /store/stats` | GET | 存储引擎统计 |

---

## 威胁分析 API

### `GET /alert/rules`

获取告警规则列表。

**参数**：无  
**返回值**：规则数组

### `POST /alert/rules`

管理告警规则（增删改）。

**请求体**：

```json
{"action": "add", "rule": {"name": "...", "condition": "...", "severity": "warning"}}
```

### `GET /causal/chain`

因果链查询。

**参数**：

| 参数 | 说明 |
|------|------|
| `ip` | 起始 IP |
| `from` / `to` | 时间范围 |
| `depth` | 遍历深度 (默认 3) |

### `GET /causal/patterns`

攻击模式库。

**参数**：无

### `GET /causal/match`

模式匹配查询。

**参数**：

| 参数 | 说明 |
|------|------|
| `pattern_id` | 模式 ID |
| `from` / `to` | 时间范围 |

---

## AI 智能哨兵 API

### `POST /api/chat`

AI 对话（SSE 流式, LLM Function Calling）。

**请求体**：

```json
{
  "message": "最近24小时有哪些可疑的DNS查询？",
  "session_id": "sess-001",
  "user_id": "admin"
}
```

**返回值**：`text/event-stream` (SSE)

SSE 事件格式：

```
event: thinking
data: {"tool": "query_clickhouse", "status": "calling"}

event: content
data: {"text": "根据分析..."}

event: done
data: {"tokens_in": 1200, "tokens_out": 500}
```

### `GET /api/chat/history`

聊天历史。

**参数**：

| 参数 | 说明 |
|------|------|
| `user_id` | 用户 ID |
| `session_id` | 会话 ID（可选） |

### `POST /api/chat/history`

保存聊天历史。

### `DELETE /api/chat/history`

清除聊天历史。

**参数**：

| 参数 | 说明 |
|------|------|
| `user_id` | 用户 ID |
| `session_id` | 会话 ID（可选，不传则清全部） |

### `GET /api/chat/audit`

Token 用量审计。

**参数**：

| 参数 | 说明 |
|------|------|
| `group_by` | 分组：`user` / `api_key` |
| `from` / `to` | 时间范围 |

---

## DeepShield Uplink API

### `GET /api/uplink/status`

上传连接状态。

**参数**：无  
**返回值**：

```json
{
  "connected": true,
  "server_url": "http://...",
  "last_heartbeat": "2026-07-19T12:00:00Z",
  "pending_wal_bytes": 0
}
```

### `POST /api/uplink/connect`

连接到 DeepShield 大模型。

### `POST /api/uplink/disconnect`

断开连接。

### `GET /api/config/sync/status`

配置同步状态。

### `POST /api/config/sync/trigger`

手动触发配置同步。

### `POST /api/query`

透传查询（Server → Probe 拉取）。

**请求体**：

```json
{"query": "SELECT count() FROM netsentry.session_flows WHERE ..."}
```

---

## Watchdog API

### `GET /status` (端口 7090)

进程存活 + 系统资源。

**参数**：无  
**返回值**：

```json
{
  "processes": {
    "capture": {"pid": 1234, "status": "running", "cpu_pct": 25.0},
    "agent": {"pid": 1235, "status": "running", "cpu_pct": 12.0}
  },
  "system": {
    "cpu_usage": 45.0,
    "memory_used_pct": 62.0,
    "disk_used_pct": 40.0
  }
}
```

---

## 通用约定

### 错误响应

所有 API 在出错时返回：

```json
{"error": "error description"}
```

HTTP 状态码：

| 代码 | 含义 |
|------|------|
| 200 | 成功 |
| 400 | 请求参数错误 |
| 404 | 端点不存在 |
| 405 | 方法不允许 |
| 500 | 服务端内部错误 |

### Content-Type

- 请求：`application/json`（POST/PUT）
- 响应：`application/json`（默认）
- PCAP 下载：`application/octet-stream`
- SSE：`text/event-stream`
- YAML：`text/yaml`

### 时间格式

- 输入支持：RFC3339 (`2026-07-19T12:00:00Z`) 或 Unix 秒 (`1721390400`)
- 输出统一使用 RFC3339
