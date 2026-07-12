# NetSentry Probe — Dashboard

Vue 3 + Element Plus + ECharts SPA that visualises a single NetSentry probe
in real time. It talks **only** to the local probe agent's HTTP API
(`:7080` by default). Mostly read-only (live stats, sessions, transactions,
forensics); the **系统配置 / Config** page is the exception — it pushes probe
config back to the agent via `POST /api/config`.

For a fleet view across many probes, use the (forthcoming) manager UI.

## Pages

Hash-routed (`createWebHashHistory`), lazy-loaded. Current nav:

| Route                     | Purpose                                                          |
| ------------------------- | ---------------------------------------------------------------- |
| `/`                       | 重定向 → `/nv/traffic-overview`                                  |
| `/nv/pq-layer-stats`      | 分层统计 — L2/L3/L4/L7 分层视图（`?layer=` 参数切换 tab）        |
| `/vpn`                    | VPN 检测                                                         |
| `/traffic`                | 会话分析 — recent sessions                                       |
| `/traffic/forensics`      | 取证检索 — 全流量 PCAP hunt + storage                            |
| `/traffic/flow-features`  | 流特征 · lzprobe — ML 特征向量查看                               |
| `/traffic/zeek`           | Zeek 协议分析 — 总览 + conn/dns/http/ssl/files 子页面             |
| `/app/cat/:catKey`        | 应用分析 — streaming / social / email / file_transfer / web / game / cloud / finance |
| `/alerts`                 | 威胁告警                                                         |
| `/causal`                 | 因果链分析                                                        |
| `/status`                 | 系统状态                                                         |
| `/ops/uplink`             | 运维管理 — Server 对接（DeepShield uplink 状态）                 |
| `/ops/database`           | 运维管理 — 数据库健康（ClickHouse 连通性/版本/表大小）           |
| `/ops/storage`            | 运维管理 — 全流量存储状态（PCAP 磁盘用量/段文件数）             |
| `/ops/token-usage`        | 运维管理 — AI Token 用量统计                                     |
| `/chat`                   | AI 分析助手 — LLM Function Calling（SSE 流式输出）               |
| `/config`                 | 系统配置（读写 `config/config.yaml`，`POST /api/config` 下发后自动重启） |
| `/nv/*`                   | NetVisor 原生集成 — 81 个页面（详见下方）                         |

> 旧路由 `/sessions`、`/transactions`、`/protocol/*`、`/tx/*`、`/app/{file-transfer,video,chat}` 已重定向到新结构。

### NetVisor 原生页面 (`/nv/*`)

原 NetVisor 控制器的全部仪表盘页面已迁移为原生 Vue 组件，**不再使用 iframe 嵌入**，
不依赖 NetVisor 控制器进程。所有 81 个页面通过 Vue Router 懒加载：

| 分类 | 路由前缀 | 页面数 | 数据来源 |
|------|----------|--------|----------|
| 系统概况 | `/nv/traffic-overview` 等 | 7 | `/api/nv/*` 代理 + `/ndpi/named` |
| 应用分析 | `/nv/app-analysis` | 1 | `/ndpi/named`（nDPI 协议分布） |
| 安全态势 | `/nv/threat-intel` 等 | 8 | `/api/nv/api/threat-intel/*` + demo |
| 行为审计 | `/nv/http-audit` 等 | 9 | ECharts 趋势图（demo 数据） |
| 协议质量 | `/nv/pq-overview` 等 | 8 | ECharts 图表（demo 数据） |
| 流量分析 | `/nv/ta-session-traffic` 等 | 13 | ECharts + 管理占位 |
| 定向分析 | `/nv/da-virtual-link` 等 | 3 | ECharts + 管理占位 |
| 对象管理 | `/nv/om-metadata` 等 | 13 | 管理配置页（开发中） |
| 应用识别 | `/nv/ar-engine-params` 等 | 8 | 管理配置页（开发中） |
| 系统维护 | `/nv/sm-storage-overview` 等 | 11 | 管理配置页（开发中） |

组件位于 `src/views/netvisor/`，共享 API 工具在 `src/views/netvisor/api.ts`。

## Architecture

```
┌────────────────────────────────────────────────────────────┐
│ Browser (Vue 3 SPA)                                        │
│   ├── Pinia store (probe.ts)                               │
│   │     polls every 2 s:                                   │
│   │       /stats /ndpi/named /alert/limiter /store/stats   │
│   ├── ECharts: traffic trend + protocol pie                │
│   └── Element Plus: layout + tables                        │
└────────────┬───────────────────────────────────────────────┘
             │ HTTP/JSON
             ▼
┌────────────────────────────────────────────────────────────┐
│ netsentry-agent (Go)        :7080                          │
│   /stats /recent/* /ndpi /ndpi/named /alert/limiter ...    │
└────────────────────────────────────────────────────────────┘
```

The agent ships a permissive CORS middleware (read-only GETs only) so the
SPA can run from a different origin during development. In production it
is served by the agent itself at `/ui/`.

## Quick start (dev)

Requires Node.js ≥ 18.

```bash
cd probe/dashboard
npm install
npm run dev          # → http://localhost:5173
```

Vite proxies `/api/*` to `http://127.0.0.1:7080`, so make sure the agent
is running locally. Easiest:

```bash
# in another terminal
cd probe
bash scripts/local-smoke.sh   # boots capture + agent + lo traffic
```

Then open http://localhost:5173 — KPI cards should fill in within ~2 s.

### Pointing at a remote probe

```bash
VITE_AGENT_BASE=http://probe-1.lan:7080 npm run dev
```

## Production build

```bash
npm run build        # → dist/
```

The output is a static SPA with `base: '/ui/'`, served by the Go agent when
started with `--ui-dir`:

```bash
bin/netsentry-agent --listen :7080 --ui-dir probe/dashboard/dist
# → http://127.0.0.1:7080/ui/
```

`start.sh` already wires this up. To preview the static build standalone:

```bash
npm run preview
```

## Layout

```
src/
├── api/
│   ├── client.ts       Thin fetch wrapper around agent endpoints
│   └── types.ts        Hand-written mirrors of agent JSON shapes
├── components/
│   ├── ConnectionBadge.vue
│   └── StatCard.vue
├── router/index.ts     Hash-history; see Pages table above
├── stores/probe.ts     Pinia store: 2s polling driver + rolling history
├── utils/format.ts     Bytes / rate / IP / ellipsis helpers
├── views/
│   ├── OverviewView.vue        系统总览
│   ├── protocol/*.vue          协议解析（链路/网络/传输/应用）
│   ├── tx/*.vue                事务（DNS/HTTP/HTTPS/SSH/邮件/数据库）
│   ├── app/AppObserveView.vue  应用分析（/app/cat/:catKey）
│   ├── SessionsView.vue        会话分析
│   ├── ForensicsView.vue       取证检索（PCAP hunt + storage）
│   ├── FlowFeaturesView.vue    流特征 · lzprobe
│   ├── VpnView.vue             VPN 检测
│   ├── AlertsView.vue          威胁告警
│   ├── CausalChainView.vue     因果链分析
│   ├── UplinkView.vue          运维 — Server 对接
│   ├── OpsDbHealthView.vue     运维 — 数据库健康
│   ├── OpsStorageHealthView.vue 运维 — 全流量存储
│   ├── OpsTokenUsageView.vue   运维 — Token 用量
│   ├── ChatView.vue            AI 分析助手
│   ├── StatusView.vue          系统状态
│   ├── ConfigView.vue          系统配置（下发）
│   ├── netvisor/               NetVisor 原生集成（81 页面）
│   │   ├── api.ts              共享 API 工具 (nvGet/nvPost/格式化)
│   │   ├── TrafficOverviewView.vue   流量概况
│   │   ├── AppAnalysisView.vue       应用分析（/ndpi/named）
│   │   ├── PqOverviewView.vue        质量概况（ECharts）
│   │   ├── PqKeyProtocolsView.vue    重点协议（ECharts）
│   │   ├── ThreatIntelView.vue       威胁情报
│   │   ├── SystemAlertsView.vue      系统告警
│   │   ├── Http*AuditView.vue        行为审计（9 页面）
│   │   ├── Sm*.vue / Om*.vue / Ar*.vue  管理配置（32 页面）
│   │   └── ...                 其余页面
│   └── AboutView.vue
├── App.vue             Sidebar + topbar shell
└── main.ts             Bootstrap (Pinia / Router / Element Plus)
```

## Adding a new endpoint to the UI

1. Add a Go handler in `probe/agent/cmd/agent/main.go` and register on `mux`.
2. Mirror the JSON shape in `src/api/types.ts`.
3. Add a method to the `api` object in `src/api/client.ts`.
4. Either consume it in the Pinia store (for live polling) or call it ad-hoc
   from a view (for on-demand fetches like `/recent/*`).

## Conventions

- All numeric formatting goes through `src/utils/format.ts` — keep it there
  so units stay consistent across views.
- Charts use the `echarts/core` à la carte API (see `OverviewView.vue`)
  to avoid pulling the full ECharts bundle.
- Pinia store uses `shallowRef` for object snapshots since we replace them
  whole on each refresh — no need for deep reactivity overhead.
