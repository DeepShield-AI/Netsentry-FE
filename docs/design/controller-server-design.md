# NetSentry 控制器方案 — 基于 DeepShield-Server 实现

> 状态：**方案设计 + 可行性分析**（2026-07-10）
> 结论：✅ 可行。在现有 deepshield-gateway 基础上扩展 NetSentry Controller 模块，
> 复用其 Go 技术栈、数据库、鉴权、计费能力，避免从零建设独立 Manager 服务。

---

## 1. 需求回顾

NetSentry 架构中 M2 目标的 **Manager（控制面）** 需要：

| 能力 | 说明 |
|------|------|
| 探针注册 | 探针首次上线时注册，分配 agent_id |
| 心跳保活 | 30s 周期心跳，判活/状态收集 |
| 配置下发 | 告警规则、上传策略、BPF 过滤器、FlowFeat 开关 |
| 数据接收 | 探针上传的 DNS/HTTP/TLS/告警等元数据（按策略过滤） |
| 规则中心 | 多探针统一规则 CRUD + 版本管理 |
| LLM 代理 | 探针侧 NetSentry 哨兵的推理请求转发到大模型 |
| Token 计费 | 按探针/租户计量 LLM 使用 |
| 多租户 | tenant_id 隔离，RBAC |
| 健康总览 | 跨探针健康聚合仪表盘 |

---

## 2. 现有资产盘点

### 2.1 探针侧（已实现，`internal/uplink/`）

| 组件 | 功能 | 接口 |
|------|------|------|
| `Heartbeat` | 注册 + 30s 心跳 | `POST /api/v1/agent/register`<br>`POST /api/v1/agent/heartbeat` |
| `ConfigSync` | 服务端推配置热更新 | `GET /api/v1/agent/config?agent_id=N` |
| `Batcher` + WAL | 按策略上传数据 | `POST /api/v1/data/push` |
| `Client` | HTTP 上传 + gzip + WAL 重试 | 带 `X-Api-Key` 鉴权 |
| `PolicyConfig` | 按表控制 full/none/summary/sample | 服务端可热更新 |
| `PricingConfig` | Token 定价（服务端心跳推送） | 心跳响应携带 |

**关键发现**：探针侧的 Uplink 协议已完整实现，接口定义明确。
Server 只需实现对应的 4 个 HTTP 端点即可完成闭环。

### 2.2 DeepShield-Gateway（`/root/deepshield-gateway/`）

| 能力 | 现状 |
|------|------|
| Go + HTTP 服务 | ✅ 已有，8080 端口，nginx + HTTPS |
| API Key 鉴权 | ✅ 已有（SQLite user store + API key 管理） |
| ClickHouse 连接 | ✅ 已有（config.ClickHouse） |
| SQLite 数据库 | ✅ 已有（用户/key/billing） |
| LLM Provider 路由 | ✅ 已有（多模型 proxy，/v1/chat/completions） |
| Token 计费 | ✅ 已有（prepaid balance, markup, billing） |
| 分组 & 权限 | ✅ 已有（groups, allowed_models） |
| Tracing | ✅ 已有（span 收集） |
| 内容过滤 | ✅ 已有（敏感词） |
| Dashboard 鉴权 | ✅ 已有 |
| 域名 | ✅ api.deepshields.com |

### 2.3 ZeroTrace-Server（DeepFlow fork，参考架构）

| 组件 | 功能 | 可参考点 |
|------|------|----------|
| Controller | agent 注册/心跳/配置下发 | gRPC 协议设计、agent 状态机 |
| Ingester | 数据摄入 pipeline | 批量写入 ClickHouse |
| Querier | 统一查询接口 | SQL → ClickHouse 查询代理 |

> ZeroTrace-Server 架构复杂度极高（265MB 二进制，深度依赖 K8s/MySQL），
> 不适合直接复用代码，但其**设计思想**（controller+ingester+querier 三合一）值得借鉴。

---

## 3. 方案：在 DeepShield-Gateway 中新增 NetSentry Controller 模块

### 3.1 架构图

```
┌────────────────────────────────────────────────────────────────────┐
│  DeepShield-Gateway (api.deepshields.com)                          │
│                                                                     │
│  ┌─────────────────┐  ┌─────────────────┐  ┌──────────────────┐  │
│  │  现有: LLM Proxy│  │ 现有: Billing   │  │ 现有: Dashboard  │  │
│  │  /v1/chat/*     │  │ /billing/*      │  │ /dashboard/*     │  │
│  └─────────────────┘  └─────────────────┘  └──────────────────┘  │
│                                                                     │
│  ┌─────────────────────────────────────────────────────────────┐  │
│  │  新增: NetSentry Controller Module                           │  │
│  │                                                               │  │
│  │  /api/v1/agent/register     探针注册                         │  │
│  │  /api/v1/agent/heartbeat    心跳保活 + 配置变更通知          │  │
│  │  /api/v1/agent/config       配置拉取（规则/策略/过滤器）     │  │
│  │  /api/v1/data/push          数据接收（告警/DNS/HTTP/TLS）    │  │
│  │                                                               │  │
│  │  /api/v1/probes             探针列表/详情（给 Console）      │  │
│  │  /api/v1/rules              规则中心 CRUD                    │  │
│  │  /api/v1/probes/:id/health  探针健康聚合                     │  │
│  └─────────────────────────────────────────────────────────────┘  │
│                                                                     │
│  ┌────────────┐  ┌────────────────┐  ┌─────────────────────────┐ │
│  │  SQLite    │  │ ClickHouse     │  │ LLM Providers           │ │
│  │  (users,   │  │ (探针上传数据)  │  │ (Qwen/DeepSeek/...)     │ │
│  │  probes,   │  │                │  │                          │ │
│  │  rules)    │  │                │  │                          │ │
│  └────────────┘  └────────────────┘  └─────────────────────────┘ │
└────────────────────────────────────────────────────────────────────┘
         ▲                    ▲
         │ HTTPS              │ HTTPS (gzip)
         │                    │
┌────────┴─────────┐  ┌──────┴────────────────────────────────────┐
│ 管理员 Console   │  │ NetSentry Probe (N 个)                    │
│ (Vue 3, 浏览器)  │  │   Uplink: register → heartbeat → push    │
└──────────────────┘  │   LLM 代理: /v1/chat/completions          │
                      └───────────────────────────────────────────┘
```

### 3.2 模块划分（Gateway 内新增 package）

```
src/
├── handler/
│   ├── chat.go            # 现有: LLM proxy
│   ├── ...
│   └── netsentry/         # 新增: NetSentry Controller
│       ├── register.go    # POST /api/v1/agent/register
│       ├── heartbeat.go   # POST /api/v1/agent/heartbeat
│       ├── config.go      # GET  /api/v1/agent/config
│       ├── data_push.go   # POST /api/v1/data/push
│       ├── probes.go      # GET  /api/v1/probes (管理面)
│       └── rules.go       # CRUD /api/v1/rules  (管理面)
├── database/
│   ├── ...
│   └── probe_store.go     # 新增: 探针/规则 SQLite 表
└── config/
    └── config.go          # 新增: NetSentryConfig section
```

### 3.3 数据存储设计

#### SQLite（配置面，低频）

```sql
-- 探针注册表
CREATE TABLE probes (
    agent_id     INTEGER PRIMARY KEY AUTOINCREMENT,
    tenant_id    TEXT NOT NULL DEFAULT 'default',
    probe_id     TEXT NOT NULL UNIQUE,     -- 探针自生成的 UUID
    hostname     TEXT,
    ctrl_ip      TEXT,
    ctrl_mac     TEXT,
    api_key      TEXT NOT NULL,            -- 关联 gateway 的 API key
    state        INTEGER DEFAULT 1,        -- 0=disabled, 1=normal
    config_ver   INTEGER DEFAULT 0,
    last_heartbeat_at DATETIME,
    created_at   DATETIME DEFAULT CURRENT_TIMESTAMP
);

-- 告警规则表
CREATE TABLE alert_rules (
    id           INTEGER PRIMARY KEY AUTOINCREMENT,
    tenant_id    TEXT NOT NULL,
    name         TEXT NOT NULL,
    rule_type    TEXT NOT NULL,
    condition    TEXT NOT NULL,             -- JSON: {field, op, value}
    alert_level  TEXT DEFAULT 'warning',
    target_probes TEXT DEFAULT '[]',        -- JSON array of agent_ids, [] = all
    enabled      INTEGER DEFAULT 1,
    version      INTEGER DEFAULT 1,
    created_at   DATETIME DEFAULT CURRENT_TIMESTAMP,
    updated_at   DATETIME DEFAULT CURRENT_TIMESTAMP
);

-- 上传策略表
CREATE TABLE upload_policies (
    tenant_id    TEXT NOT NULL,
    table_name   TEXT NOT NULL,
    mode         TEXT NOT NULL DEFAULT 'none',  -- full/none/summary/sample_10
    PRIMARY KEY (tenant_id, table_name)
);
```

#### ClickHouse（数据面，高频）

探针上传的数据直接写入 **同一个 ClickHouse 实例**的 `netsentry` 库，
表结构与探针本地一致（`session_flows`, `dns_sessions`, `alert_logs` 等），
仅增加 `probe_id` 字段区分来源。

---

## 4. 核心接口实现（伪代码）

### 4.1 注册

```go
func (h *NetsentryHandler) Register(w http.ResponseWriter, r *http.Request) {
    // 1. 验证 X-Api-Key（复用 gateway 现有鉴权）
    // 2. 解析 {hostname, ctrl_ip, ctrl_mac, type}
    // 3. INSERT INTO probes (...) ON CONFLICT(probe_id) DO UPDATE
    // 4. 返回 {agent_id, name, lcuuid}
}
```

### 4.2 心跳

```go
func (h *NetsentryHandler) Heartbeat(w http.ResponseWriter, r *http.Request) {
    // 1. 验证 agent_id 有效
    // 2. 更新 last_heartbeat_at
    // 3. 检查 config_ver > probe.last_applied_ver → config_changed=true
    // 4. 返回 {server_time, config_changed, llm_endpoint, pricing}
    //    llm_endpoint 即本 gateway 的 /v1/chat/completions（已有）
}
```

### 4.3 配置拉取

```go
func (h *NetsentryHandler) GetConfig(w http.ResponseWriter, r *http.Request) {
    // 1. 根据 agent_id 查 tenant_id
    // 2. SELECT alert_rules WHERE tenant_id=? AND (target_probes='[]' OR contains(target_probes, agent_id))
    // 3. SELECT upload_policies WHERE tenant_id=?
    // 4. 返回 {alert_rules, upload_policy, capture_filter, version}
}
```

### 4.4 数据接收

```go
func (h *NetsentryHandler) DataPush(w http.ResponseWriter, r *http.Request) {
    // 1. 验证 agent_id
    // 2. 解压 gzip body → JSON {table, rows[]}
    // 3. 按 table 写入 ClickHouse（批量 INSERT）
    // 4. 返回 {accepted: len(rows)}
}
```

---

## 5. 可行性分析

### 5.1 优势（为什么用 Gateway 而非独立 Manager）

| 维度 | 独立 Manager | 复用 Gateway |
|------|-------------|-------------|
| **开发量** | 全新 Go 服务（~5000 行）+ 部署 + 运维 | 新增 ~1500 行（handler + store）|
| **鉴权** | 需新建用户体系 | ✅ 复用现有 API Key + SQLite user store |
| **LLM 代理** | 需独立连 vLLM/DeepSeek | ✅ 直接用 Gateway 现有 Provider 路由 |
| **Token 计费** | 需重新实现 | ✅ 复用 Billing 模块（prepaid + markup） |
| **域名/证书** | 需新申请 | ✅ 复用 api.deepshields.com |
| **ClickHouse** | 需新连接配置 | ✅ 复用现有 ClickHouse 连接 |
| **部署** | 多一个 systemd 服务 | 零新增，随 gateway 重编部署 |
| **监控** | 需新建 | ✅ 复用 monitoring 的 gateway 面板 |
| **多租户** | 需新建 | ✅ 复用 gateway 的 group/user 体系 |

### 5.2 技术可行性

| 检查点 | 结论 |
|--------|------|
| **探针 Uplink 协议** | ✅ 已定义并实现，HTTP JSON，无需修改探针代码 |
| **Gateway 路由扩展** | ✅ 只需新增 handler + 注册路由，无侵入 |
| **ClickHouse 写入** | ✅ gateway 已有 ClickHouse 连接（config.ClickHouse），可直接复用 |
| **并发安全** | ✅ SQLite for 配置面（低 QPS），ClickHouse for 数据面（批量写入） |
| **性能** | ✅ 100 个探针 × 30s 心跳 = 3.3 QPS；数据推送峰值 ~50 req/s（每探针 2s 一批）|
| **安全** | ✅ API Key 隔离 tenant；HTTPS 传输加密 |

### 5.3 风险与对策

| 风险 | 概率 | 影响 | 对策 |
|------|------|------|------|
| Gateway 重启导致探针短暂失联 | 低 | 低（探针 WAL 缓存，不丢数据） | 心跳超时容忍 60s |
| 数据推送量大导致 Gateway 内存压力 | 中 | 中 | 限制 body 大小 10MB；异步批写 ClickHouse |
| SQLite 并发写冲突（注册/心跳） | 低 | 低 | WAL mode + 单 goroutine serialized 写 |
| 与现有 LLM 流量竞争 CPU/带宽 | 低 | 低 | 探针数据轻量（JSON, gzip ~80% 压缩率）|

### 5.4 不需要的东西（M2 简化）

| 原设计 | 决定 | 理由 |
|--------|------|------|
| PostgreSQL | ❌ 不需要 | SQLite 足够应对 <1000 探针的配置面 |
| Kafka | ❌ 不需要 | 告警直接写 ClickHouse，Console 查 ClickHouse |
| Redis | ❌ 不需要 | 规则缓存用 Go 内存 map，30s 刷新 |
| gRPC | ❌ 不需要 | HTTP JSON 已满足（探针侧已实现 HTTP） |
| Helm/K8s | ❌ 不需要 | 单机 systemd 即可 |

---

## 6. 实现路径

| 阶段 | 内容 | 工时 |
|------|------|------|
| **P1** | probe_store.go (SQLite 表) + register + heartbeat | 1 天 |
| **P2** | config 拉取 + 规则 CRUD API | 1 天 |
| **P3** | data_push → ClickHouse 批写 | 1 天 |
| **P4** | Console 管理页（探针列表 + 规则编辑 + 健康总览） | 2 天 |
| **P5** | 探针侧 Uplink 指向 Gateway URL，端到端验证 | 0.5 天 |

**总工时：~5.5 人天**，远低于独立 Manager 的 ~15 人天。

---

## 7. 配置示例

Gateway `config.yaml` 新增：

```yaml
netsentry:
  enabled: true
  # 探针数据写入的 ClickHouse 库（复用 gateway 现有连接）
  database: netsentry
  # 探针注册/规则/策略的 SQLite 文件
  probe_db_path: /root/deepshield-gateway/data/probes.db
  # 允许的最大 body 大小（数据推送）
  max_push_body_mb: 10
  # 心跳超时判定（超过此时间无心跳则标记 offline）
  heartbeat_timeout: 90s
  # LLM 代理地址（推送给探针的 llm_endpoint）
  llm_endpoint: "https://api.deepshields.com/v1/chat/completions"
```

探针侧 `config/config.yaml` 的 uplink 配置（已有）：

```yaml
uplink:
  server_url: "https://api.deepshields.com"
  api_key: "sk-ds-probe-001"
```

---

## 8. 结论

**推荐方案**：在 `deepshield-gateway` 中新增 `handler/netsentry/` 包实现 Controller。

核心理由：
1. **探针侧 Uplink 协议已完整实现** — Server 只需 4 个 HTTP 端点
2. **Gateway 已有全部基础设施** — 鉴权/计费/ClickHouse/LLM/HTTPS/监控
3. **5.5 天 vs 15 天** — 开发量节省 60%+
4. **零新增部署组件** — 无需 PostgreSQL/Kafka/Redis/新服务
5. **LLM 代理天然闭环** — 探针哨兵请求直接走 Gateway provider routing

唯一约束：当探针规模超过 ~500 台时，需要评估 Gateway 单机是否足够
（此时可拆分为独立服务，但接口不变，探针无需改动）。
