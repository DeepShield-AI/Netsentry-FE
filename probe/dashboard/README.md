# SiteGuard Probe — Dashboard

Vue 3 + Element Plus + ECharts SPA that visualises a single SiteGuard probe
in real time. It talks **only** to the local probe agent's HTTP API
(`:7080` by default). Mostly read-only (live stats, sessions, transactions,
forensics); the **系统配置 / Config** page is the exception — it pushes probe
config back to the agent via `POST /api/config`.

For a fleet view across many probes, use the (forthcoming) manager UI.

## Pages

Hash-routed (`createWebHashHistory`), lazy-loaded. Current nav:

| Route                     | Purpose                                                          |
| ------------------------- | ---------------------------------------------------------------- |
| `/`                       | 系统总览 — KPI cards, traffic trend, protocol breakdown          |
| `/protocol/{link,network,transport,application}` | 协议解析 — L2 / L3 / L4 / L7 分层视图     |
| `/tx/{dns,http,https,ssh,mail,database}` | 事务查看 — per-protocol transaction tables        |
| `/vpn`                    | VPN 检测                                                         |
| `/traffic`                | 全流量分析 — recent sessions                                     |
| `/traffic/forensics`      | 取证检索 — 全流量 PCAP hunt + storage                            |
| `/traffic/zeek`           | Zeek 协议分析 — 总览 + conn/dns/http/ssl/files 子页面             |
| `/app/{file-transfer,video,chat}` | 应用识别 — 文件传输 / 视频 / 聊天                         |
| `/alerts`                 | 威胁告警                                                         |
| `/status`                 | 系统状态                                                         |
| `/config`                 | 系统配置（读写 `config/config.yaml`，`POST /api/config` 下发后自动重启） |
| `/ops/health`             | 运维管理 — 探针健康（CPU/内存/磁盘/网卡/进程状态/ClickHouse 状态） |
| `/ops/database`           | 运维管理 — 数据库健康（ClickHouse 连通性/版本/表大小）           |
| `/ops/storage`            | 运维管理 — 全流量存储状态（PCAP 磁盘用量/段文件数）             |

> 旧路由 `/sessions`、`/transactions` 已重定向到新结构。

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
│ siteguard-agent (Go)        :7080                          │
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
bin/siteguard-agent --listen :7080 --ui-dir probe/dashboard/dist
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
│   ├── app/*.vue               应用识别（文件/视频/聊天）
│   ├── SessionsView.vue        全流量分析
│   ├── ForensicsView.vue       取证检索（PCAP hunt + storage）
│   ├── VpnView.vue             VPN 检测
│   ├── AlertsView.vue          威胁告警
│   ├── OpsHealthView.vue       运维 — 探针健康
│   ├── OpsDbHealthView.vue     运维 — 数据库健康
│   ├── OpsStorageHealthView.vue 运维 — 全流量存储
│   ├── StatusView.vue          系统状态
│   ├── ConfigView.vue          系统配置（下发）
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
