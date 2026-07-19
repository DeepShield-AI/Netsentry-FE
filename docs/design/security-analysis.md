# NetSentry 安全分析引擎设计

> 状态：**已实现** — 2026-07-19  
> 作者：AI Copilot  
> 范围：基于 ClickHouse 多表数据 + 本地结果文件的安全分析体系  
> 实现：`probe/agent/internal/analysis/` (11 文件, ~2500 行)  
> API 文档：[docs/API.md](../API.md#安全分析-api)

---

## 1. 数据基础

### 1.1 当前可用数据源

| 数据源 | 表/文件 | 量级 | 实时性 | 说明 |
|--------|---------|------|--------|------|
| **会话流** | `session_flows` | ~5M 行 | 秒级 | 五元组+字节数+nDPI 协议+方向 |
| **DNS 事务** | `dns_transactions` | ~2.2M | 秒级 | 请求-响应配对、域名、RCode |
| **HTTP 事务** | `http_transactions` | ~2.1M | 秒级 | 方法+路径+Host+UA+状态码 |
| **TLS 会话** | `tls_sessions` | ~1M | 秒级 | SNI+JA3+证书摘要+TLS版本 |
| **SSH 会话** | `ssh_sessions` | ~78K | 秒级 | 认证信息 |
| **告警日志** | `alert_logs` | ~1M | 秒级 | 内置规则+异常检测触发 |
| **IOC 命中** | `ioc_hits` | 持续增长 | 分钟级 | 威胁情报匹配结果 |
| **Suricata 事件** | `suricata_events` | ~121K | 分钟级 | IDS 签名检测（eve.json 入库） |
| **因果链** | `causal_edges` | ~3.9M | 秒级 | DNS→Connect→HTTP 等因果关系 |
| **IOC 指标库** | `iocs_local` | ~760K | 5 分钟 | 本地 IOC 索引（IP/域名/哈希） |
| **流特征** | `flow_features` | 按需 | 批量 | lzprobe 提取的 per-connection 特征向量 |
| **流量聚合** | `traffic_metrics_1m` | ~3.4K | 分钟级 | 每分钟 bps/pps/连接数 |
| **探针健康** | `probe_health` | ~48K | 30 秒 | 系统资源指标 |

### 1.2 已有的本地分析能力

| 模块 | 功能 | 位置 |
|------|------|------|
| **端口扫描检测** | 滑动窗口+阈值 | `anomaly/portscan.go` |
| **流量基线** | EWMA+突刺检测 | `anomaly/volumebaseline.go` |
| **DGA 评分** | 熵+字符统计 | `feature/dns.go` |
| **可疑路径检测** | HTTP 路径模式匹配 | `feature/http.go` |
| **因果链分析** | DAG 遍历+模式匹配 | `causal/linker.go` + `pattern.go` |
| **主机/域名画像** | 5 分钟窗口聚合 | `feature/profile.go` |
| **IOC 匹配** | O(1) 哈希查找 | `pipeline/dispatcher.go` |

---

## 2. 分析引擎整体架构

```
                        ┌────────────────────────────┐
                        │     Analysis Scheduler      │
                        │  (周期调度 + 事件驱动)       │
                        └──────────┬─────────────────┘
                                   │
        ┌──────────────┬───────────┼───────────┬──────────────┐
        ▼              ▼           ▼           ▼              ▼
  ┌──────────┐  ┌──────────┐ ┌──────────┐ ┌──────────┐ ┌──────────┐
  │  L1 实时  │  │ L2 短窗口│ │ L3 离线  │ │ L4 关联  │ │ L5 报告  │
  │  告警     │  │ 统计异常 │ │ 基线偏离 │ │ 攻击链   │ │ 态势感知 │
  │ (秒级)   │  │ (分钟级) │ │ (小时级) │ │ (按需)   │ │ (日级)   │
  └────┬─────┘  └────┬─────┘ └────┬─────┘ └────┬─────┘ └────┬─────┘
       │              │           │             │             │
       └──────────────┴───────────┴─────────────┴─────────────┘
                                  │
                        ┌─────────▼──────────┐
                        │   ClickHouse 查询   │
                        │  + 结果文件读取      │
                        └────────────────────┘
```

---

## 3. 五层分析设计

### L1：实时告警（秒级，已有）

现有引擎直接产生的事件，无需额外查询。

| 分析项 | 输入 | 现状 | 改进方向 |
|--------|------|------|----------|
| IOC 命中 | `ioc_hits` | ✅ 已实现 | 增加情报源可信度加权 |
| Suricata 签名 | `suricata_events` | ✅ 已实现 | 降噪：聚合同源同签名告警 |
| 端口扫描 | `session_flows` | ✅ 已实现 | 增加垂直扫描 vs 水平扫描分类 |
| 流量突刺 | `traffic_metrics_1m` | ✅ 已实现 | 增加按 IP 分解 |

### L2：短窗口统计异常（5 分钟窗口）

基于 `ProfileAggregator` 的主机/域名画像，扩展以下分析：

#### A2-1. DNS 异常检测

```
输入: dns_transactions (5 分钟窗口)
分析:
  - DGA 集群检测：同一客户端 5 分钟内 DGA_score > 0.7 的域名数 ≥ N
  - DNS 隧道特征：同一 2LD 下查询量 > Q 且 query_name 平均长度 > L
  - NXDOMAIN 风暴：同一客户端 NXDOMAIN 比率 > 50% 且总查询 > 100
  - 新出现域名：首次在本探针出现的域名（需维护 Bloom Filter）
输出: dns_anomaly 事件 → alert_logs
```

#### A2-2. HTTP 异常检测

```
输入: http_transactions (5 分钟窗口)
分析:
  - Web Shell 探测：同一源 IP 大量 4xx/5xx + 可疑路径 (/.env, /wp-admin, /shell.php...)
  - 数据外泄指标：单会话上行 > 下行且总量 > 阈值
  - Beaconing 检测：同一 Host 的请求间隔标准差极小（周期性回连）
  - 异常 User-Agent：UA 为空、或含攻击工具特征（sqlmap/nmap/curl/python-requests）
输出: http_anomaly 事件 → alert_logs
```

#### A2-3. TLS 异常检测

```
输入: tls_sessions (5 分钟窗口)
分析:
  - 自签名证书连接：cert_self_signed = 1 的新外部连接
  - JA3 指纹聚类：少见的 JA3 哈希（已知恶意工具的 JA3 签名）
  - 证书过期：cert_not_after < now
  - SNI 与证书不匹配（需 cert_subject 字段）
  - TLS 降级：tls_version < TLS 1.2
输出: tls_anomaly 事件 → alert_logs
```

### L3：离线基线偏离（小时/天级）

跨越更长时间窗口的统计分析，需要历史基线：

#### A3-1. 主机行为基线

```
输入: host_profiles (若干天的窗口聚合)
方法:
  1. 对每个内部 IP 计算滑动 7 天基线：
     - avg_flows, avg_dns_queries, avg_unique_domains, avg_bytes_up/down
  2. 当日 / 当前小时值偏离基线 > 3σ 时产生异常
  3. 特殊关注：
     - 首次出现的内部 IP（新设备上线）
     - 非工作时间段（凌晨 2-5 点）的异常活动
     - 突然改变访问模式的主机
输出: host_baseline_deviation 事件
```

#### A3-2. 域名信誉评估

```
输入: domain_profiles + dns_transactions + iocs_local
方法:
  1. 域名风险评分 = Σ(权重 × 特征):
     - DGA 评分 (0-1)                    权重 0.25
     - 域名年龄（新注册域名更可疑）        权重 0.15
     - 客户端分布异常度                    权重 0.15
     - IOC 关联度                         权重 0.20
     - 解析 IP 地理分布异常度              权重 0.10
     - 是否使用 CDN/云托管                 权重 0.05
     - NXDOMAIN 比率                      权重 0.10
  2. 评分 > 阈值 → 标记为可疑域名
  3. 可疑域名列表定期导出供人工审核
输出: domain_risk_scores 表
```

#### A3-3. 流量模式聚类

```
输入: flow_features (由 lzprobe 提取)
方法:
  1. 特征向量标准化
  2. 使用 Mini-Batch K-Means 或 DBSCAN 聚类
  3. 孤立点(outlier)标记为异常流量
  4. 已知协议/应用的流量特征模板比对
输出: flow_clusters + anomalous_flows
```

### L4：多源关联 — 攻击链重建（按需 + 自动触发）

**核心思想**：单一告警可能是噪声，多个弱信号的时序关联 = 强信号。

#### A4-1. Kill Chain 阶段映射

```
将所有检测事件映射到 Cyber Kill Chain / MITRE ATT&CK 阶段：

侦查 (Recon):
  - 端口扫描 (portscan)
  - DNS 枚举 (大量子域名查询)
  - HTTP 目录遍历 (4xx 序列)

投递 (Delivery):
  - IOC 命中 (已知恶意 IP/域名)
  - 可疑下载 (大文件 + 可疑域名 + 非标端口)

利用 (Exploitation):
  - Suricata 签名命中 (CVE exploit 相关规则)
  - 异常 HTTP 请求 (Web Shell/SQLi/XSS 模式)

安装 (Installation):
  - DNS 回连到新出现的域名
  - TLS 连接到自签名证书服务器

C2 通信:
  - Beaconing 检测 (周期性回连)
  - DNS 隧道
  - 非标端口 TLS

横向移动:
  - 内部 IP 间大量 SSH 会话
  - 内部端口扫描
  - 内部 IP 异常流量突增

数据外泄:
  - 异常上行流量
  - DNS 外带 (长查询名 + 大量子域名)
  - 大文件到外部 IP
```

#### A4-2. 自动关联规则

```
输入: alert_logs + ioc_hits + suricata_events + causal_edges
触发: 任一 L1/L2 告警产生时
方法:
  1. 以告警涉及的 IP 为锚点，在 causal_edges 中 BFS 展开
  2. 搜集同一 IP 在前后 T 时间内的所有告警
  3. 按 Kill Chain 阶段排序
  4. 若覆盖 ≥ 3 个阶段 → 升级为 "疑似攻击链" 高优先级事件
  5. 生成包含时间线 + 涉及 IP/域名/端口 的关联报告

评分:
  incident_score = Σ(stage_weight × alert_severity × ioc_confidence)
  stage_weight: Recon=1, Delivery=2, Exploit=3, Install=4, C2=5, LateralMove=4, Exfil=5
```

#### A4-3. 预定义场景检测

| 场景 | 组合条件 | 优先级 |
|------|----------|--------|
| **C2 通信** | Beaconing + (IOC 命中 ∨ 自签名 TLS) | 高 |
| **DGA 僵尸网络** | DGA 集群 + NXDOMAIN 风暴 + 已知 IOC | 高 |
| **SSH 暴力破解** | 同源 IP 大量 SSH 会话 + 认证失败 | 中 |
| **Web 攻击** | 目录扫描 + Suricata 签名 + 可疑路径 | 高 |
| **DNS 隧道** | 高频查询 + 长域名 + 低解析 IP 数 | 高 |
| **数据外泄** | 异常上行 + 非标端口 + 新域名 | 高 |
| **挖矿活动** | Stratum 协议 ∨ 已知矿池域名 + 持续连接 | 中 |
| **内部横向** | 内部端口扫描 + 内部 SSH + 流量突增 | 高 |

### L5：态势感知报告（日级）

#### A5-1. 每日安全摘要

```
输出格式: JSON + Markdown (可选 PDF)
内容:
  ├── 概览
  │   ├── 总流量 / 总连接数 / 活跃 IP 数
  │   ├── 告警总数及分级分布
  │   └── 与昨日/上周同期对比
  ├── Top-N 威胁
  │   ├── Top 10 告警来源 IP
  │   ├── Top 10 被攻击目标 IP
  │   ├── Top 10 可疑域名
  │   └── Top 5 IOC 命中指标
  ├── 攻击链事件
  │   └── L4 关联产生的疑似攻击链摘要
  ├── 异常主机
  │   └── 基线偏离最大的 N 个内部主机
  ├── 协议分布变化
  │   └── 与基线对比的协议占比变化
  └── 建议操作
      └── 基于优先级排序的待处理事件清单
```

#### A5-2. 周期性统计指标

```
存储表: security_daily_stats
字段:
  - date, total_flows, total_bytes, unique_src_ips, unique_dst_ips
  - alert_count_by_severity (info/warning/critical)
  - ioc_hit_count, suricata_event_count
  - top_attacked_ips (Array), top_threat_domains (Array)
  - risk_score (当日综合风险评分 0-100)
用途: Dashboard 上的趋势图、周报/月报生成
```

---

## 4. 实现路径建议

### Phase 1 — 基础统计分析（优先级高，工作量小）

| 序号 | 任务 | 输入 | 产出 |
|------|------|------|------|
| P1-1 | DNS 异常检测（DGA 集群 + NXDOMAIN 风暴 + DNS 隧道） | `dns_transactions` | `alert_logs` |
| P1-2 | Beaconing 检测（等间隔回连） | `session_flows` | `alert_logs` |
| P1-3 | 每日安全摘要生成 | 全表查询 | `security_daily_stats` + JSON |
| P1-4 | Suricata 告警降噪（同源聚合） | `suricata_events` | 聚合后的精简告警 |

### Phase 2 — 关联分析（优先级高，工作量中）

| 序号 | 任务 | 输入 | 产出 |
|------|------|------|------|
| P2-1 | Kill Chain 阶段标注 | `alert_logs` + `ioc_hits` + `suricata_events` | 标注后的告警 |
| P2-2 | 自动关联引擎（BFS + 多源融合） | `causal_edges` + 多表告警 | 攻击链事件 |
| P2-3 | 预定义场景检测（8 个场景） | 组合查询 | 高置信度告警 |
| P2-4 | 域名风险评分 | `domain_profiles` + `iocs_local` | `domain_risk_scores` |

### Phase 3 — 基线与 ML（优先级中，工作量大）

| 序号 | 任务 | 输入 | 产出 |
|------|------|------|------|
| P3-1 | 主机行为基线（7 天 EWMA） | `host_profiles` | 基线偏离告警 |
| P3-2 | 流量模式聚类 | `flow_features` | 异常流量标记 |
| P3-3 | 自适应阈值（替代硬编码阈值） | 历史告警 | 动态阈值参数 |

### Phase 4 — 报告与可视化（优先级低，工作量中）

| 序号 | 任务 | 输入 | 产出 |
|------|------|------|------|
| P4-1 | 攻击链可视化（DAG 时间线） | 关联事件 | Dashboard 组件 |
| P4-2 | 周报/月报自动生成 | `security_daily_stats` | PDF/Markdown |
| P4-3 | 威胁态势大屏 | 多表实时查询 | Dashboard 页面 |

---

## 5. 分析查询示例（ClickHouse SQL）

### 5.1 DGA 集群检测

```sql
-- 5 分钟内同一客户端 DGA 高分域名数 ≥ 5
SELECT src_ip, count(DISTINCT domain) as dga_domains,
       groupArray(domain) as domains
FROM netsentry.dns_transactions
WHERE timestamp > now() - INTERVAL 5 MINUTE
  AND domain != ''
  -- DGA scoring would be a UDF or pre-computed column
GROUP BY src_ip
HAVING dga_domains >= 5
```

### 5.2 Beaconing 检测

```sql
-- 同一目标 IP 的连接间隔标准差 < 2 秒，且连接次数 > 20
WITH intervals AS (
    SELECT src_ip, dst_ip, dst_port,
           timestamp - lagInFrame(timestamp) OVER (
               PARTITION BY src_ip, dst_ip, dst_port
               ORDER BY timestamp
           ) AS gap_seconds
    FROM netsentry.session_flows
    WHERE timestamp > now() - INTERVAL 1 HOUR
      AND src_ip NOT LIKE '10.%'  -- 排除内部
)
SELECT src_ip, dst_ip, dst_port,
       count() as conn_count,
       avg(gap_seconds) as avg_gap,
       stddevPop(gap_seconds) as gap_stddev
FROM intervals
WHERE gap_seconds > 0
GROUP BY src_ip, dst_ip, dst_port
HAVING conn_count > 20 AND gap_stddev < 2
```

### 5.3 多阶段关联

```sql
-- 同一源 IP 同时出现 IOC 命中 + Suricata 告警 + 端口扫描告警
WITH
    ioc_ips AS (SELECT DISTINCT src_ip FROM netsentry.ioc_hits
                WHERE timestamp > now() - INTERVAL 1 HOUR),
    suri_ips AS (SELECT DISTINCT src_ip FROM netsentry.suricata_events
                 WHERE timestamp > now() - INTERVAL 1 HOUR
                   AND alert_severity <= 2),
    alert_ips AS (SELECT DISTINCT src_ip FROM netsentry.alert_logs
                  WHERE timestamp > now() - INTERVAL 1 HOUR
                    AND rule_name LIKE '%scan%')
SELECT src_ip, 'multi_stage_threat' as threat_type
FROM ioc_ips
WHERE src_ip IN (SELECT src_ip FROM suri_ips)
   OR src_ip IN (SELECT src_ip FROM alert_ips)
```

---

## 6. 新增表设计

### security_daily_stats

```sql
CREATE TABLE IF NOT EXISTS netsentry.security_daily_stats (
    tenant_id        LowCardinality(String),
    probe_id         LowCardinality(String),
    date             Date,
    total_flows      UInt64,
    total_bytes      UInt64,
    unique_src_ips   UInt32,
    unique_dst_ips   UInt32,
    alert_info       UInt32,
    alert_warning    UInt32,
    alert_critical   UInt32,
    ioc_hit_count    UInt32,
    suricata_count   UInt32,
    top_src_ips      Array(String),
    top_dst_ips      Array(String),
    top_domains      Array(String),
    risk_score       Float32
) ENGINE = ReplacingMergeTree
PARTITION BY (tenant_id, toYYYYMM(date))
ORDER BY (tenant_id, probe_id, date)
```

### domain_risk_scores

```sql
CREATE TABLE IF NOT EXISTS netsentry.domain_risk_scores (
    tenant_id        LowCardinality(String),
    probe_id         LowCardinality(String),
    timestamp        DateTime,
    domain           String,
    risk_score       Float32,
    dga_score        Float32,
    ioc_matched      UInt8,
    client_count     UInt32,
    query_count      UInt32,
    factors          String  -- JSON: 评分因素明细
) ENGINE = ReplacingMergeTree(timestamp)
PARTITION BY (tenant_id, toYYYYMM(timestamp))
ORDER BY (tenant_id, probe_id, domain)
```

### incident_chains

```sql
CREATE TABLE IF NOT EXISTS netsentry.incident_chains (
    tenant_id        LowCardinality(String),
    probe_id         LowCardinality(String),
    incident_id      UInt64,
    created_at       DateTime64(3),
    updated_at       DateTime64(3),
    severity         LowCardinality(String),  -- low/medium/high/critical
    score            Float32,
    kill_chain_stages Array(String),
    involved_src_ips  Array(String),
    involved_dst_ips  Array(String),
    involved_domains  Array(String),
    alert_ids         Array(UInt64),
    summary           String
) ENGINE = ReplacingMergeTree(updated_at)
PARTITION BY (tenant_id, toYYYYMM(created_at))
ORDER BY (tenant_id, probe_id, incident_id)
```

---

## 7. 代码组织建议

```
probe/agent/internal/
├── analysis/                    # 新增：分析引擎
│   ├── scheduler.go             # 调度器：管理所有分析任务的定时执行
│   ├── dns_anomaly.go           # A2-1: DNS 异常检测
│   ├── http_anomaly.go          # A2-2: HTTP 异常检测
│   ├── tls_anomaly.go           # A2-3: TLS 异常检测
│   ├── beaconing.go             # A2-2: Beaconing 检测
│   ├── host_baseline.go         # A3-1: 主机行为基线
│   ├── domain_risk.go           # A3-2: 域名风险评分
│   ├── correlator.go            # A4-2: 多源关联引擎
│   ├── killchain.go             # A4-1: Kill Chain 映射
│   ├── scenarios.go             # A4-3: 预定义场景
│   ├── daily_report.go          # A5-1: 每日摘要
│   └── analysis_test.go
├── anomaly/                     # 已有：保持现有端口扫描+流量基线
├── causal/                      # 已有：因果链（L4 直接复用）
├── feature/                     # 已有：特征提取+画像聚合
└── results/                     # 已有：文件入库+清理
```

---

## 8. 配置设计

```yaml
# config.yaml 新增
analysis:
    enabled: true

    # 各分析模块独立开关
    dns_anomaly:
        enabled: true
        interval_seconds: 300          # 5 分钟
        dga_threshold: 0.7
        dga_cluster_min: 5
        nxdomain_ratio_threshold: 0.5
        tunnel_query_threshold: 200

    http_anomaly:
        enabled: true
        interval_seconds: 300
        webshell_4xx_threshold: 20
        exfil_bytes_threshold: 10485760  # 10 MB

    beaconing:
        enabled: true
        interval_seconds: 3600         # 1 小时
        min_connections: 20
        max_stddev_seconds: 2.0

    host_baseline:
        enabled: true
        interval_seconds: 3600
        baseline_days: 7
        sigma_threshold: 3.0

    domain_risk:
        enabled: true
        interval_seconds: 3600

    correlator:
        enabled: true
        lookback_seconds: 3600
        min_stages: 3                  # 覆盖 ≥3 个 Kill Chain 阶段才升级

    daily_report:
        enabled: true
        hour: 2                        # 每天凌晨 2 点生成
        output_dir: results/reports
```

---

## 9. 优先级排序

```
建议的实现顺序（投入产出比）:

1. ★★★ Beaconing 检测      — C2 通信是最高威胁，查询逻辑相对简单
2. ★★★ DNS 异常检测         — DGA/隧道 是常见 APT 手段，数据已就绪
3. ★★☆ 每日安全摘要         — 提供整体态势，管理层可见价值
4. ★★☆ Suricata 告警聚合    — 大幅降噪，提升现有告警可用性
5. ★★☆ 域名风险评分         — 复用已有 DGA 评分 + IOC 库
6. ★★★ 多源关联引擎         — 核心竞争力，但依赖 1-4 先产出事件
7. ★☆☆ 主机行为基线         — 需要积累足够历史数据
8. ★☆☆ 流量聚类             — 需要 ML 模型，工作量最大
```
