# SiteGuard 智能分析层设计

> 状态：设计草案（2026-06）
> 目标读者：SiteGuard / DeepShield-Server 开发者
> 前置文档：`server-integration.md`（传输/注册层，已实现）

## 0. 背景与问题陈述

当前 SiteGuard 已经打通"采集 → 解析 → 本地存储 → 上传 Server"的**管道层**，但停留在
传输孤立事务记录的阶段，缺少**语义化与研判能力**：

- Agent 上传的是裸 session（dns/http/tls 全量），体积大、分析价值低
- Server 端只是 ClickHouse 落库 + pull 代理，**没有任何分析逻辑**
- 检测依赖 agent 侧静态规则告警，**无基线、无上下文、无关联**

本设计引入"特征层 + 分析大脑"，把系统从 *pipe* 升级为 *brain*。

## 1. 总体架构：三层漏斗

核心原则：**确定性引擎做海量筛选，LLM 只处理少量高价值事件**。绝不把裸流量逐条喂给大模型。

```
┌──────────────────────────────────────────────────────────────────┐
│  AGENT 侧（Go）                                                     │
│                                                                    │
│  capture → L7 parse → ┌─ 本地全量留证 (ClickHouse, pull on-demand) │
│                       │                                            │
│                       └─ 特征提取层 (新增) ──┐                     │
│                          - DGA / 熵检测       │ 语义化特征(瘦身)   │
│                          - JA3 指纹规范化     │                    │
│                          - per-host/domain    │                    │
│                            实体聚合           │                    │
└───────────────────────────────────────────────┼───────────────────┘
                                                 │ uplink (HTTP/gzip)
                                                 ▼
┌──────────────────────────────────────────────────────────────────┐
│  SERVER 侧（DeepShield-Server）                                    │
│                                                                    │
│  L2/L3 特征 → ① 统计基线引擎 ──┐                                  │
│               ② IOC 知识库匹配  ├─→ 可疑事件(少量) ──┐            │
│               ③ 规则关联        ┘                     │            │
│                                                       ▼            │
│                              ④ LLM 研判层 (RAG)                    │
│                                 - 威胁情报富化                     │
│                                 - 攻击链叙事                       │
│                                 - 自然语言→SQL                     │
│                                       │                            │
│                                       ▼                            │
│                              研判报告 / 告警 / Dashboard           │
└──────────────────────────────────────────────────────────────────┘
```

漏斗的每一层把数据量降一个数量级：
`流量(10^6/天) → 特征(10^5) → 可疑事件(10^2) → LLM研判(10^1)`

---

## 2. 数据分层（替代当前的 full/none 策略）

把上传数据按**语义层级**重新组织，而不是按"原始表 full/none"。

| 层级 | 内容 | 上传策略 | 体积 | 分析用途 |
|------|------|----------|------|----------|
| **L1 安全事件** | 告警、可疑事务标记 | 全量实时 | 极小 | 直接研判 |
| **L2 元数据指纹** | 域名/SNI/JA3/证书/HTTP特征（规范化后） | 全量（瘦身） | 中 | 基线、IOC匹配 |
| **L3 行为摘要** | per-host / per-domain 实体画像 | 窗口聚合 | 小 | 基线、异常检测 |
| **L4 原始留证** | l2_frames / PCAP / 裸session | 本地，按需 pull | 大 | 取证、回溯 |

> 当前 `policy.go` 的 full/summary/sample/none 机制可以保留作为底层开关，
> 但应在其上构建"特征提取"这一语义层。

### 2.1 L2 元数据瘦身示例

当前 `dns_sessions` 全量上传，包含大量低价值字段。瘦身后只上传：

```jsonc
// dns_features（替代 dns_sessions 全量）
{
  "ts": "2026-06-30T07:20:00Z",
  "client_ip": "10.0.0.5",
  "domain": "x7k2qp9.example.com",
  "qtype": "A",
  "rcode": 0,
  "resolved_ips": ["1.2.3.4"],
  // 特征层新增
  "dga_score": 0.87,          // DGA 检测分数
  "entropy": 3.9,             // 域名字符熵
  "is_new_domain": true,      // 该客户端首次访问
  "tld": "com"
}
```

体积下降 60–80%，同时携带了**可直接用于检测的特征**。

---

## 3. Agent 侧：特征提取层

新增包 `internal/feature/`，在 TeeStore 与 uplink 之间插入特征提取。

### 3.1 DGA / 域名异常检测

- **字符熵**：Shannon entropy，DGA 域名通常熵高
- **n-gram 罕见度**：基于英文 bigram 频率表打分
- **长度/数字比例**：纯算法生成域名特征
- 输出 `dga_score ∈ [0,1]`，>阈值标记为 L1 可疑事务

实现：纯 Go，无外部依赖，单域名 <1µs。

### 3.2 JA3 / JA3S 指纹规范化

- TLS ClientHello → JA3，ServerHello → JA3S（capture 侧可能已有原始字段）
- Agent 侧维护一个**本地恶意 JA3 指纹集**（从 Server 下发），命中即标记
- 上传规范化后的 JA3 哈希 + 是否命中

### 3.3 实体画像聚合（扩展 aggregator.go）

当前 `Aggregator` 只聚合 `session_flows` 的字节/包数。扩展为**多实体聚合器**：

```go
// per-host 画像（窗口内）
type HostProfile struct {
    WindowStart   time.Time
    ClientIP      string
    UniqueDomains int      // 访问域名数
    UniqueDstIPs  int      // 外部目的 IP 数
    NewDstIPs     int      // 首次出现的目的地数
    BytesUp       uint64
    BytesDown     uint64
    TopAppProtos  []string
    AlertCount    int
}

// per-domain 画像
type DomainProfile struct {
    WindowStart  time.Time
    Domain       string
    ClientCount  int        // 多少主机访问
    FirstSeen    time.Time
    ResolvedIPs  []string
    DgaScore     float64
}
```

这是 Server 端**基线检测的数据基础**。

---

## 4. Server 侧：统计基线引擎

确定性、可解释、不依赖 LLM。处理 L2/L3 特征，产出"可疑事件"。

### 4.1 基线异常检测（无监督）

- **EWMA / 滑动分位数**：per-host 上行字节、域名数的时序基线，偏离 N 倍标准差告警
- **首次出现（first-seen）**：新域名、新外部 IP、新 JA3 → 低权重信号
- **节律检测**：固定周期外联（C2 beacon 特征）— 对 per-host 的连接时间间隔做方差分析

### 4.2 IOC 知识库匹配（见第 6 节）

### 4.3 规则关联

把分散信号按实体聚合成事件：
`同一 host 在 5 分钟内：DGA域名 + 自签TLS + 周期外联 → 高可信 C2 事件`

---

## 5. Server 侧：LLM 研判层

> **边界原则**：LLM 不做检测，只做**语义增强**。输入永远是"少量已筛选事件 + 结构化上下文"，
> 不是裸流量。

### 5.1 适用场景（该用 LLM）

1. **告警研判 / triage**：把一条事件 + 上下文（host 历史、域名情报）组织成中文研判结论
2. **攻击链叙事**：把多个关联告警串成 killchain 故事
3. **自然语言查询**：用户问"过去24小时哪些主机访问了陌生境外IP" → 生成 ClickHouse SQL
4. **报告生成**：周期性安全态势摘要

### 5.2 不适用场景（不该用 LLM）

- ❌ 逐 session / 逐包判定（统计任务，烧钱且不准）
- ❌ 替代基线/规则做检测（幻觉风险，不可复现）
- ❌ 实时阻断决策（延迟不可控）

### 5.3 研判 Prompt 结构（RAG）

```
[系统] 你是网络安全分析师，基于以下结构化证据给出研判结论...
[检索] 从 IOC 知识库召回相关情报（域名/IP/JA3/CVE）
[证据] 事件JSON + host画像 + domain画像 + 命中的IOC
[输出] { verdict, confidence, reasoning, recommended_action }
```

复用 DeepShield 已有的 LLM 网关（gateway → vLLM）。

---

## 6. IOC 知识库（威胁情报）

### 6.1 数据模型

```
ioc_indicators (ClickHouse 或 SQLite)
  - type: domain | ip | ja3 | url | hash | cve
  - value: 指纹值
  - threat_type: c2 | phishing | malware | scanner ...
  - source: 情报源
  - confidence: 0-100
  - first_seen / last_seen / expires_at
  - description (用于向量化)
```

### 6.2 匹配方式（两条路径）

1. **精确匹配**（主路径）：domain/ip/ja3 哈希直接查表，O(1)，确定性
2. **向量检索**（增强）：把 description 向量化，对"相似威胁"做语义召回，喂给 LLM 做 RAG

> 注意：IOC 匹配主要靠**精确匹配**，向量检索是给 LLM 研判提供"相似案例"上下文，
> 不是检测主力。

### 6.3 情报来源

- 开源：abuse.ch（恶意 JA3/URLhaus）、AlienVault OTX、阿里云威胁情报
- 内部：历史告警沉淀的本地 IOC
- 复用 DeepShield 的 ClickHouse（8.130.22.141）存储

---

## 7. 分阶段实施路线

| 阶段 | 内容 | 状态 | 实现文件 |
|------|------|------|----------|
| **P1** ✅ | Agent 特征提取层（DGA/熵/JA3规范化） | **已完成** | `agent/internal/feature/{dns,tls,http}.go` |
| **P2** ✅ | Agent 实体画像聚合（host/domain profile） | **已完成** | `agent/internal/feature/profile.go` |
| **P3** ✅ | Server 统计基线引擎（EWMA/first-seen/beacon） | **已完成** | `server/.../deepshield_baseline.go` |
| **P4** ✅ | IOC 知识库（abuse.ch JA3/URLhaus/Feodo/ThreatFox） | **已完成** | `server/.../deepshield_ioc.go` |
| **P5** ✅ | LLM 研判层（triage + 攻击链 + NL2SQL） | **已完成** | `server/.../deepshield_llm.go` |
| **P6** ✅ | 向量检索 RAG（相似威胁召回） | **已完成** | `server/.../deepshield_rag.go` |

### 实施记录

- **2026-06-30**: P1~P6 全部实现并部署验证
- P1: dns/tls/http_features 表上传，DGA 评分 22% 瘦身
- P2: host_profiles(120行) + domain_profiles(72行) 每 5 分钟窗口聚合
- P3: EWMA 基线(26 条) + first-seen 检测(143 告警) + beacon 检测
- P4: 15k+ URLhaus 域名/URL + Feodo C2 IP 导入，12 IOC 命中
- P5: LLM triage + NL2SQL（需配置 OpenAI 兼容端点）
- P6: 441 条历史威胁向量化，相似威胁召回 + RAG 增强研判

---

## 8. 关键设计决策记录

1. **LLM 不碰裸流量** — 三层漏斗，LLM 只处理 10^1 级事件
2. **检测靠确定性引擎** — 统计基线 + 精确 IOC 匹配，可解释可复现
3. **向量检索仅做 RAG 上下文** — 不做检测主力
4. **Agent 做特征，Server 做关联** — 特征提取下沉到 agent 降低带宽，关联/基线集中在 server
5. **本地全量留证不变** — L4 保持本地 + pull，取证能力不丢失
