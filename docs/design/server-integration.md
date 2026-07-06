# SiteGuard ↔ DeepShield 大模型对接方案

## 目标

SiteGuard Probe 作为 DeepShield 大模型平台的一种 Agent 类型接入，复用 HTTP REST 通道（`/api/v1/*`），实现注册、心跳、配置下发、数据上报、**LLM 推理代理**。

## 架构总览

```
SiteGuard Probe                          DeepShield 大模型
┌─────────────────┐                     ┌──────────────────────┐
│  capture (Rust) │                     │  Gin HTTP (:30417)   │
│       ↓ SHM     │                     │  /api/v1/agent/*     │
│  agent (Go)     │═══ HTTP REST ══════>│  /api/v1/data/*      │
│  - IPC reader   │     X-Api-Key       │  /api/v1/probe/*     │
│  - L7 parser    │     JSON/gzip       │  /v1/chat/completions│
│  - alert engine │                     │                      │
│  - AI agent     │  ← LLM 推理代理 ──>│  LLM 推理 + 计费     │
│  - store (CH)   │                     │  MySQL + ClickHouse  │
│  - uplink       │                     │  配置/定价/速率管控  │
└─────────────────┘                     └──────────────────────┘
```

## 对接层次（5 层）

### 第 1 层：认证与注册

#### 1.1 API Key 预分配

管理员在 DeepShield Server 的 MySQL `api_keys` 表中为 SiteGuard 探针创建密钥：

```sql
INSERT INTO api_keys (user_id, org_id, team_id, key_hash, label, created_at)
VALUES (1, 1, NULL, SHA2('sk-sg-<probe-id>-001', 256), 'siteguard-probe-1', NOW());
```

SiteGuard 配置文件中填写：

```yaml
# config/config.yaml 新增 section
deepshield:
  server_url: "http://<deepshield-ip>:30417"
  api_key: "sk-sg-<probe-id>-001"
  # 上报间隔
  heartbeat_interval_s: 10
  metrics_interval_s: 60
  # 数据批量上报
  batch_rows: 5000
  flush_interval_s: 5
```

#### 1.2 注册流程

```
SiteGuard Agent 启动
  │
  ├─ 读取 config.yaml → deepshield.server_url + api_key
  │
  ├─ POST /api/v1/agent/register
  │   Header: X-Api-Key: sk-sg-<probe-id>-001
  │   Body:
  │   {
  │     "hostname": "probe-hostname",
  │     "ctrl_ip": "<本机主IP>",
  │     "ctrl_mac": "<主网卡MAC>",
  │     "arch": "x86_64",
  │     "os": "linux",
  │     "kernel_version": "5.15.0-...",
  │     "process_name": "siteguard-agent",
  │     "revision": "0.1.0",
  │     "cpu_num": 8,
  │     "memory_size": 17179869184,
  │     "boot_time": 1719600000,
  │     "type": 100          ← 新增 Agent 类型：VTAP_TYPE_SITEGUARD
  │   }
  │
  ├─ Response:
  │   {
  │     "agent_id": 42,
  │     "name": "probe-hostname",
  │     "lcuuid": "sg-xxxx-xxxx"
  │   }
  │
  └─ 保存 agent_id → 后续所有请求带 X-Agent-Id: 42
```

**Server 端改动**：`deepshield_lifecycle.go` 的 `RegisterRequest` 已支持 `type` 字段，无需改动。注册逻辑复用现有 `handleRegister`，自动创建 `vtap` 记录并分配 analyzer IP。

### 第 2 层：心跳保活

```
每 10s:
  POST /api/v1/agent/heartbeat
  Header: X-Api-Key, X-Agent-Id: 42
  Body:
  {
    "agent_id": 42,
    "state": 1,              ← 1=normal, 2=degraded, 3=critical
    "exceptions": 0          ← 位图：bit0=capture_down, bit1=ch_down, ...
  }

  Response:
  {
    "server_time": 1719600060,
    "config_changed": false   ← true 时 Agent 拉取新配置
  }
```

**Agent 端实现**：在 `HealthCollector` 中增加 uplink goroutine，将 `HealthSnapshot.status` 映射为 state（ok→1, degraded→2, critical→3），将异常条件编码为 exceptions 位图。

**Server 端改动**：无。`handleHeartbeat` 已支持 `state` + `exceptions` 字段。

### 第 3 层：配置下发

```
当 config_changed=true 或启动时:
  GET /api/v1/agent/config?agent_id=42
  Header: X-Api-Key, X-Agent-Id: 42

  Response:
  {
    "agent_id": 42,
    "name": "probe-hostname",
    "enable": 1,
    "revision": "0.1.0",
    "config": {
      "capture": {
        "iface": "eth0",
        "snaplen": 1500,
        "sample_strategy": "all"
      },
      "alert_rules": [
        {"rule_id": 1, "name": "dns_tunneling", "type": "dns", "level": "warning", ...}
      ],
      "zeek": {"enabled": true, "interval_seconds": 300}
    }
  }
```

**Server 端新增**：在 `deepshield.go` 的 `handleConfig` 中，根据 `vtap.type == 100` 返回 SiteGuard 专属配置模板（从 `vtap_group_config` 表或硬编码默认值）。

**Agent 端实现**：新增 `internal/uplink/config.go`，拉取配置后通过原子热更新机制应用到 alert engine / capture 参数。

### 第 4 层：数据上报

SiteGuard 有两类数据需要上报：

#### 4.1 遥测指标（复用 /api/v1/data/metric）

```
每 60s:
  POST /api/v1/data/metric
  Header: X-Api-Key, X-Agent-Id: 42
  Body:
  {
    "agent_id": 42,
    "org_id": 1,
    "items": [
      {"time": 1719600000, "metric_name": "sg.pps",         "value": 12500,   "tags": {"iface": "eth0"}},
      {"time": 1719600000, "metric_name": "sg.bps",         "value": 8600000, "tags": {"iface": "eth0"}},
      {"time": 1719600000, "metric_name": "sg.packets_drop", "value": 12,      "tags": {"iface": "eth0"}},
      {"time": 1719600000, "metric_name": "sg.flows",       "value": 3400,    "tags": {}},
      {"time": 1719600000, "metric_name": "sg.alerts",      "value": 3,       "tags": {"level": "warning"}},
      {"time": 1719600000, "metric_name": "sg.cpu",         "value": 45.2,    "tags": {}},
      {"time": 1719600000, "metric_name": "sg.mem_bytes",   "value": 536870912, "tags": {}}
    ]
  }
```

**Server 端改动**：无。`handleMetric` 已支持任意 `metric_name` + `tags`，写入 ClickHouse `deepshield.metric` 表。

#### 4.2 流量日志（新增 /api/v1/probe/data）

SiteGuard 的核心数据是结构化流量会话（session_flows、dns_sessions、http_sessions 等），数据量大、schema 固定，不适合用通用 metric/trace 端点。新增专用批量上报端点：

```
POST /api/v1/probe/data
Header: X-Api-Key, X-Agent-Id: 42
Content-Encoding: gzip
Body:
{
  "agent_id": 42,
  "org_id": 1,
  "probe_id": "probe-hostname",
  "tables": {
    "session_flows": [
      {"timestamp": "2026-06-29T20:00:00.123", "src_ip": "10.0.0.1", "dst_ip": "10.0.0.2", ...},
      ...
    ],
    "dns_sessions": [...],
    "http_sessions": [...],
    "tls_sessions": [...],
    "icmp_sessions": [...],
    "alert_logs": [...],
    "dns_transactions": [...],
    "http_transactions": [...]
  }
}
```

**Server 端新增**：

1. 在 `deepshield.go` 注册路由：`g.POST("/probe/data", a.handleProbeData)`
2. 新增 `deepshield_probe.go` 实现 `handleProbeData`：
   - 解析 JSON body（支持 gzip/zstd）
   - 按 table name 分发写入 ClickHouse `siteguard.*` 库
   - 复用 `Store.insert` 模式，但目标表为 `siteguard.session_flows` 等
3. ClickHouse 建库：在 Server 初始化时执行 `schema/clickhouse.sql`（已存在）

**Agent 端新增**：`internal/uplink/uplink.go`

```go
type Uplink struct {
    serverURL string
    apiKey    string
    agentID   int
    client    *http.Client
    
    // 各表的批量缓冲队列（复用 store.Batcher 模式）
    batches map[string]*Batcher  // key: table name
}

// PushSessionFlow / PushDNS / PushHTTP / ... 
// 拦截 store.Store 的 Push* 调用，同时写入本地 CH 和 uplink 队列
```

**关键设计**：uplink 是 **旁路** 不是替代。Agent 仍然写本地 ClickHouse（低延迟、本地查询），同时异步批量上报到 Server（集中存储、跨探针查询）。通过 `store.Store` 接口的多写者模式实现：

```go
// 新增 TeeStore：同时写本地 CH + uplink
type TeeStore struct {
    local  store.Store    // 原有 ClickHouse store
    uplink *Uplink        // 新增 HTTP uplink
}
```

#### 4.3 健康快照（复用 /api/v1/data/event）

```
每 5s（与本地 HealthCollector 同步）:
  POST /api/v1/data/event
  Body:
  {
    "agent_id": 42,
    "org_id": 1,
    "items": [
      {
        "time": 1719600000,
        "event_type": "health",
        "message": "degraded: capture_worker_restarted",
        "attributes": {
          "status": "degraded",
          "capture_alive": true,
          "rx_packets": 1250000,
          "ipc_drops": 3,
          "worker_restarts": 1,
          "cpu_percent": 45.2,
          "mem_used_bytes": 536870912,
          "disk_free_bytes": 10737418240
        }
      }
    ]
  }
```

**Server 端改动**：无。`handleEvent` 已支持任意 `event_type` + `attributes`。

### 第 5 层：告警上报（复用 /api/v1/data/event）

```
实时（告警触发时立即上报）:
  POST /api/v1/data/event
  Body:
  {
    "agent_id": 42,
    "org_id": 1,
    "items": [
      {
        "time": 1719600000,
        "event_type": "alert",
        "message": "DNS tunneling detected: suspicious-domain.com",
        "attributes": {
          "rule_id": 1,
          "rule_name": "dns_tunneling",
          "rule_type": "dns",
          "alert_level": "warning",
          "src_ip": "10.0.0.1",
          "dst_ip": "8.8.8.8",
          "protocol": "DNS",
          "domain": "suspicious-domain.com",
          "flow_hash": 1234567890
        }
      }
    ]
  }
```

**Server 端改动**：无。`handleEvent` 已支持。

## Server 端改动清单

| 文件 | 改动 | 工作量 |
|------|------|--------|
| `controller/http/router/agent/deepshield.go` | 新增 `/probe/data` 路由 | 1 行 |
| `controller/http/router/agent/deepshield_probe.go` | **新文件**：handleProbeData + ClickHouse 写入 | ~150 行 |
| `controller/http/router/agent/deepshield_lifecycle.go` | `RegisterRequest.Type` 支持 100 | 0（已支持 int） |
| `controller/http/router/agent/deepshield_clickhouse.go` | 新增 `siteguard.*` 表的 insert 方法 | ~80 行 |
| `controller/config/config.go` | 新增 `siteguard_database` 配置项 | ~5 行 |
| `schema/clickhouse.sql` | 复用 SiteGuard 已有 schema | 0（直接导入） |

## Agent 端改动清单

| 文件 | 改动 | 工作量 |
|------|------|--------|
| `probe/agent/internal/uplink/uplink.go` | **新文件**：HTTP uplink 客户端 | ~200 行 |
| `probe/agent/internal/uplink/batcher.go` | **新文件**：按表批量缓冲 | ~100 行 |
| `probe/agent/internal/uplink/tee_store.go` | **新文件**：TeeStore 多写者 | ~80 行 |
| `probe/agent/internal/uplink/heartbeat.go` | **新文件**：心跳 + 配置拉取 | ~120 行 |
| `probe/agent/cmd/agent/config.go` | 新增 `DeepShield` config section | ~15 行 |
| `probe/agent/cmd/agent/main.go` | 初始化 uplink，包装 store 为 TeeStore | ~20 行 |
| `probe/agent/cmd/agent/health_handlers.go` | HealthCollector 增加 uplink 心跳 | ~30 行 |
| `config/config.yaml` | 新增 `deepshield:` section | ~10 行 |

## 数据流路径

```
capture (Rust)
  ↓ SHM ring
agent IPC reader
  ↓
pipeline dispatcher
  ├─→ alert engine ──→ store.PushAlert()
  ├─→ L7 parser ────→ store.PushDNS/HTTP/TLS/ICMP()
  ├─→ flow snapshot ─→ store.PushFlow()
  │
  ↓ (TeeStore 拦截)
  ├──→ local ClickHouse (siteguard.* 库)     ← 本地查询、Dashboard
  └──→ uplink batcher ──→ HTTP POST /probe/data  ← 集中存储、跨探针查询
                         HTTP POST /data/metric   ← 指标
                         HTTP POST /data/event    ← 告警 + 健康
```

## Agent 类型常量

```go
// deepshield-server: controller/trisolaris/vtap/vtap_discovery.go
const VTAP_TYPE_SITEGUARD = 100  // SiteGuard 网络流量探针
```

此类型不在 DeepFlow 的资源匹配链中（`registerVTapByHost` 等），注册时直接使用 HTTP REST 路径的 `handleRegister`，不走 gRPC 资源匹配。

## 断网容错

- **本地优先**：Agent 本地 ClickHouse 始终写入，断网不影响本地分析
- **uplink 退避**：HTTP 失败时指数退避（1s → 2s → 4s → ... → 60s 上限）
- **缓冲上限**：uplink batcher 每表最多缓冲 50000 行，溢出时丢弃最旧行并计数
- **配置缓存**：拉取的配置持久化到 `/var/lib/siteguard/uplink_config.json`，断网时用上次配置

## 部署步骤

### Server 端

1. 在 ClickHouse 执行 `schema/clickhouse.sql` 创建 `siteguard` 库
2. 在 MySQL `api_keys` 表插入 SiteGuard 探针的 API Key
3. 重新编译 deepshield-server（新增 `deepshield_probe.go`）
4. 部署到服务器

### Agent 端

1. 更新 `config/config.yaml`，填写 `deepshield.server_url` + `api_key`
2. 重新编译 agent（新增 `internal/uplink/` 包）
3. 重启 siteguard 服务

### 验证

```bash
# 1. 检查注册
curl -H "X-Api-Key: sk-sg-xxx" http://<server>:30417/api/v1/agent/register \
  -d '{"hostname":"test","ctrl_ip":"10.0.0.1","ctrl_mac":"aa:bb:cc:dd:ee:ff"}'

# 2. 检查心跳
curl -H "X-Api-Key: sk-sg-xxx" http://<server>:30417/api/v1/agent/heartbeat \
  -d '{"agent_id":42,"state":1}'

# 3. 检查数据上报
curl -H "X-Api-Key: sk-sg-xxx" http://<server>:30417/api/v1/probe/data \
  -d '{"agent_id":42,"org_id":1,"tables":{"alert_logs":[{...}]}}'

# 4. 在 Server 端 ClickHouse 查询
clickhouse-client -q "SELECT * FROM siteguard.alert_logs WHERE probe_id='test' ORDER BY timestamp DESC LIMIT 10"
```

## 后续扩展

- **配置热更新**：Server 主动推送配置变更（通过 long-poll `/agent/remote_exec/poll`）
- **告警规则下发**：Server 管理告警规则，通过 `/agent/config` 下发给 Agent
- **多探针联邦**：Server 作为多 SiteGuard 探针的汇聚点，支持跨探针流量关联查询
- **PCAP 联邦**：Server 可代理 PCAP 提取请求到指定探针的 `/pcap/extract` 端点
