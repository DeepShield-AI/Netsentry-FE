# NetSentry 开发者指南

## 环境准备

| 工具 | 版本 | 用途 |
|---|---|---|
| Go | **1.24.1+**（`go.work` 要求） | agent + manager |
| Rust | stable（当前即需） | probe/capture 抓包 |
| Node.js | 18+ / 20 LTS | probe/dashboard + console |
| Python | 3.11+ | probe/ml（骨架）/ ml-train |
| libpcap-dev | 1.10+ (Linux) | capture 链接 |
| libndpi | ≥ 4.10（源码编） | capture `--features ndpi` |
| Docker + Compose | 24+ | 依赖栈（CH/PG/...） |
| pnpm | 8+ | console（骨架） |
| protoc | 25+ | gRPC（M2 起，当前未用） |

> 最省事的环境准备是直接跑 `sudo bash install.sh`（见 `../INSTALL.md`），它会装齐
> Go / Rust / Node / nDPI / （可选）ClickHouse 并编译 capture + agent + dashboard。

## 一次性安装

```bash
# Go (略)
# Rust
curl --proto '=https' --tlsv1.2 -sSf https://sh.rustup.rs | sh
# pnpm
npm install -g pnpm
# protoc
sudo apt install -y protobuf-compiler libpcap-dev
```

## 仓库目录速记

```
probe/capture   Rust 抓包 sidecar      ✅ 可运行（AF_PACKET v3 + nDPI + AF_XDP + source 抽象层）
probe/agent     Go 主进程            ✅ 可运行（L7 解析 / 告警 / 异常 / 情报 / 因果链 / ML / 进程归因 / Uplink / CH 入库 / PCAP）
probe/watchdog  Go 独立守护进程       ✅ 可运行（进程监控 / 自动重启 / 资源采集 / 告警）
probe/dashboard Vue 3 探针本地仪表盘   ✅ 可运行（agent 内置 /ui/ 托管，含因果链视图）
probe/ml        Python 推理服务       🚧 骨架（Go 侧 ML client/worker 已实现）
manager         Go 控制面            🚧 仅 healthcheck 骨架
console         Vue 3 多租户前端     🚧 骨架（实际 UI 在 probe/dashboard）
ml-train        Python 训练流水线     🚧 骨架 (M2+)
schema          ClickHouse + Postgres DDL
deploy          compose 依赖栈 / helm / ansible / installer
docs            文档（你正在看的这个）
scripts         维护脚本
tests           测试 + fixture
```

## 编译

```bash
make build              # 编全部
make probe-agent        # 仅 probe agent
make manager            # 仅 manager
make console            # 仅前端
make probe-capture      # Rust 抓包 sidecar（已可运行；nDPI 需 --features ndpi，见 INSTALL.md）
```

## 运行（开发态）

### 最快：整套探针一键起（推荐）

```bash
sudo bash start.sh                 # 读配置，起 capture + agent + watchdog + dashboard
# Dashboard: http://127.0.0.1:7080/ui/
# Watchdog:  http://127.0.0.1:7090/status
```

ClickHouse 不可用时 agent 自动降级到内存 Noop store（仪表盘照常，重启不持久化）。

### 回环冒烟（无需真实网卡流量）

```bash
sudo bash probe/scripts/local-smoke.sh   # 自造 DNS/HTTP/ICMP/TLS 流量，验证整条链路
```

### 仪表盘前端热更新（dev server）

```bash
cd probe/dashboard && npm install && npm run dev   # → http://localhost:5173，/api 代理到 :7080
```

### 集中管控组件（M2 目标，目前仅 healthcheck 骨架）

```bash
docker compose -f deploy/compose/docker-compose.yml up -d   # 依赖栈 CH/PG/Redis/Kafka/MinIO
./bin/netsentry-manager --config manager/configs/manager.yaml &   # :7090（骨架）
cd console && pnpm dev                                            # :5173（骨架）
```

## 健康检查

```bash
curl http://localhost:7080/health   # probe agent（可运行）
curl http://localhost:7080/stats    # 实时统计
curl http://localhost:7080/ops/health  # 探针健康快照
curl http://localhost:7080/api/causal/chains  # 因果链分析
curl http://localhost:7080/api/alert/rules   # 告警规则
curl http://localhost:7090/status   # watchdog 状态（可运行）
curl http://localhost:7090/health   # manager（骨架，注意：manager 端口规划后续调整）
curl http://localhost:7100/health   # ml server（骨架，需手动起）
```

## 编码约定

### Go
- 包名小写无下划线
- 公开标识符必须有文档注释（包级、类型、导出函数）
- 错误处理：`fmt.Errorf("xxx: %w", err)`
- 不要在 hot path 上 `fmt.Sprintf` / `time.Now`
- 不要在 hot path spawn goroutine（参考 NetVisor 反例）

### Rust
- `cargo fmt` + `cargo clippy --all-targets -- -D warnings` 必过
- 不要 unsafe 除非有明确理由（性能 benchmark 证明）
- 优先 `tokio` 而非 `std::thread`

### Python
- `ruff check . --fix` 必过
- 类型注解强制（`mypy --strict`）
- 不要在生产服务里用 `print`，统一 `logging`

### TypeScript
- `tsc --noEmit` 必过
- Vue 组件 `<script setup lang="ts">`
- 不要 `any`，需要时用 `unknown` + 类型守卫

## 测试

```bash
# Go
cd probe/agent && go test -race ./...
cd manager && go test -race ./...

# Rust
cd probe/capture && cargo test

# Python
cd probe/ml && pytest

# Vue（M1+）
cd console && pnpm test
```

## 提交

约定式 commit：

```
feat(probe/agent): add bounded-channel pipeline worker pool
fix(manager): handle nil probe in heartbeat handler
docs(roadmap): adjust M2 dates
perf(parser): zero-copy DNS name parsing
```

scope 用模块路径（`probe/agent` / `manager` / `console` / `docs` 等）。

## 贡献流程

1. 从 `main` 切出 `feature/xxx` 或 `fix/xxx`
2. 改完跑本地测试
3. 提 MR，至少 1 reviewer + CI 通过
4. squash merge 回 main

## 资源

- 架构：`docs/architecture/overview.md`
- Agent：`docs/architecture/agent.md`
- 路线图：`docs/roadmap.md`
- 智能层设计：`docs/design/intelligence-layer.md`
- Server 集成：`docs/design/server-integration.md`
- 因果链设计：`docs/design/transaction-causal-chain.md`
- 流量测试工具：`docs/development/traffic-tester.md`
- ClickHouse Schema：`docs/reference/schema.md`
- 部署：`deploy/README.md`
