# Changelog

按 [Keep a Changelog](https://keepachangelog.com/) 风格记录。版本号遵循 [SemVer](https://semver.org/)。

## [Unreleased]

## [0.3.0] — 2026-06-14 — 一键安装 + 代码清理

### Added
- **third_party/nDPI** — 预置 nDPI 4.12 源码，离线编译无需联网下载
- **third_party/PcapPlusPlus** — 预置 PcapPlusPlus 源码
- **install.sh --cn** — 国内镜像支持 (Go/Rust/npm/GitHub)
- **install.sh** — 自动部署为 systemd 服务 + ClickHouse 建表
- **flowfeat** — C++ 流特征提取组件 (PcapPlusPlus + FFTW3)

### Removed
- **manager/** — 未启动的集中控制面骨架，当前聚焦单探针
- **deploy/ansible/**, **deploy/helm/**, **deploy/installer/** — 未使用的占位目录

### Changed
- README.md / INSTALL.md / STATUS.md 全部重写，反映实际代码结构
- go.work / Makefile 移除 manager 引用

## [0.2.0] — 2026-06-11 — 单探针纵切可运行

> 从 0.0.1 的"全 doc 占位骨架"跃迁为**可一键运行的单探针闭环**。
> `sudo bash install.sh && sudo bash start.sh` → Dashboard `http://127.0.0.1:7080/ui/`。

### Added
- **install.sh** — 一键安装：系统依赖 + Go 1.24.1 + Rust + Node 20 + 源码编 nDPI(≥4.10) + 可选 ClickHouse + 编译三组件
- **start.sh** — 系统唯一启动脚本，读 `capture.toml` + `agent.yaml`，拉起 capture + agent + dashboard，ClickHouse 不可用时降级 Noop store
- **probe/capture (Rust)** — AF_PACKET v3 + PACKET_FANOUT 多 worker 抓包、nDPI 应用识别、零拷贝 L2-L4 解析、per-core 流表、全流量 PCAP 落盘 + 段轮转 + janitor、SHM IPC 出口、Prometheus exporter
- **probe/agent (Go, ~9.8k 行 internal)** — 协议解析(parser)、TCP 重组(reassembly)、关联(correlate)、流水线(pipeline)、IPC 读取(ipc)、告警引擎(alert)、异常检测(anomaly)、威胁情报(intel)、ClickHouse 写入/批量/查询/历史/janitor(store)、缓存(cache)
- **probe/agent HTTP API** — `/health` `/version` `/stats` `/recent/*` `/history/*` `/insights/*` `/pcap/*` `/ndpi*` `/alert/limiter` `/api/config`，并通过 `--ui-dir` 内置托管仪表盘于 `/ui/`
- **probe/dashboard (Vue 3 + Element Plus + ECharts)** — 系统总览 / 协议解析(链路·网络·传输·应用) / 事务(DNS·HTTP·HTTPS·SSH·邮件·数据库) / VPN 检测 / 全流量分析 + 取证检索 / 应用识别(文件·视频·聊天) / 威胁告警 / 系统状态 / 系统配置（含配置下发）

### Changed
- STATUS.md 重写为真实进度视图（✅ 可运行 / 🟡 进行中 / ❌ 未开始）

### Still skeleton (M2+)
- console（多租户前端骨架，实际 UI 在 probe/dashboard）、probe/ml（ONNX 推理骨架）、proto（仅 README）、ml-train
- capture `xdp/` `ebpf/` 仍为占位，生产路径走 AF_PACKET

## [0.0.1-skeleton] — 2026-05-31

### Added
- SiteGuard monorepo 骨架建立
- Go workspace（probe/agent 模块）
- probe/agent：cmd/agent/main.go HTTP healthcheck，internal/ 子包 10 个 doc 占位
- probe/capture：Rust crate + 5 个子模块（xdp / ebpf / parser / flow / ipc）
- probe/ml：FastAPI healthcheck，server/ + models/ 子目录
- console：Vue 3 + TS + Vite 工程，HomeView 显示组件健康
- ml-train：notebooks/ + pipelines/ 目录骨架
- schema：ClickHouse (8 表) + PostgreSQL (11 表) DDL 初稿
- deploy：compose 依赖栈
- docs：架构 / 路线图 / 开发指南 / 部署 / 运维 4 大主题
- tests：perf / integration / e2e 3 类骨架
- proto：gRPC IDL 集中目录（M1 起填充）
- scripts/bootstrap-from-netvisor.sh：NetVisor 代码自动迁移脚本

### Architecture Decisions
- ADR-001: probe = Rust + Go + Python 三进程，不强求单二进制
- ADR-002: 存储双栈 ClickHouse + PostgreSQL
- ADR-003: 抓包与解析解耦，capture 只做 L2-L4
- ADR-004: fork-style 重建而非 fork-then-evolve NetVisor

### Notes
- 此版本**仅骨架**，不携带任何 NetVisor 业务代码
- 代码迁移由 `scripts/bootstrap-from-netvisor.sh` 一次性执行
- 详见 `STATUS.md` 与 `/root/SiteGuard-planning/asset-migration.md`
