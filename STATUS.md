# SiteGuard Status

**Version**: 0.2.x — 单探针纵切可运行（single-probe vertical working）
**Last updated**: 2026-06-11

> 历史说明：本文件 v0.0.1（2026-05-31）记录的是"全是 doc 占位的骨架"。
> 实际进展已**远超**当时描述——单机探针链路（capture + agent + 本地仪表盘）
> 已是可运行的真实实现；落后的是 M2 起的"多探针集中管控 / 多租户 / gRPC"整条线。
> 完整迁移清单见 `/root/SiteGuard-planning/asset-migration.md`。

---

## ✅ 已完成且可运行（M0 / M1 主体）

整套探针单机闭环可一键起：

```bash
sudo bash /root/SiteGuard/start.sh
# Dashboard: http://127.0.0.1:7080/ui/
```

`start.sh` 读取 `probe/capture/configs/capture.toml` 与 `probe/agent/configs/agent.yaml`，
编译并拉起 capture(Rust) + agent(Go) + dashboard(Vue)，ClickHouse 不可用时自动降级 Noop store。

### Probe capture（Rust，可运行）— `probe/capture/src/`
- AF_PACKET + PACKET_FANOUT 多 worker 抓包（`afpacket/`, `worker.rs`）
- nDPI 应用识别（`ndpi/`）
- 流表 + 快照（`flow/`）
- 全流量 PCAP 落盘 + 段轮转 + janitor 回收（`pcap.rs`, `main.rs`）
- SHM IPC 出口（`ipc/`）、Prometheus exporter、TOML 配置（`config.rs`）

### Probe agent（Go，约 9.8k 行 internal）— `probe/agent/internal/`
- 协议解析 `parser/`、TCP 重组 `reassembly/`、关联 `correlate/`
- 流水线 `pipeline/`、IPC 读取 `ipc/`
- 告警引擎 `alert/`、异常检测 `anomaly/`、威胁情报 `intel/`
- 持久化 `store/`：ClickHouse 写入/批量/查询/历史/janitor（`clickhouse*.go`, `batcher.go`）
- 缓存 `cache/`、模型与工具 `pkg/model`, `pkg/bytesize`

### 本地仪表盘（Vue 3 + TS，可运行）— `probe/dashboard/src/`
完整页面：Overview / Alerts / Sessions / Transactions / TrafficStorage / Vpn /
Config（配置下发）/ Status / About。注意：这是**探针本地** UI，并非计划里的 `console/`。

### 数据库 schema — `schema/`
ClickHouse + Postgres 建表脚本。

---

## 🟡 进行中 / 部分完成

| 模块 | 现状 |
|---|---|
| capture AF_XDP `probe/capture/src/xdp/` | 25 行占位，仍走 AF_PACKET |
| capture eBPF `probe/capture/src/ebpf/` | 27 行占位 |

---

## ❌ 未开始（M2+ 主线）

| 计划项 | 阶段 | 现状 |
|---|---|---|
| **Manager 控制面**（探针注册/心跳/多租户/配置下发） | M2 | `manager/` 仅 ~182 行 healthcheck 骨架 |
| **gRPC IDL / proto** | M1+M2 | `proto/` 只有 README |
| **Console 多租户前端** | M1/M2 | `console/src/` 仅 2 个 .vue 骨架（实际 UI 在 probe dashboard） |
| **ML 推理服务 + 训练 pipeline** | M2 | 仅 3 个 py 骨架，无 ONNX 模型/数据集 |
| **事件触发 PCAP → 对象存储** | M3 | 现为全流量滚动落盘，非"命中告警 dump + MinIO" |
| **Trace-Agent / SOAR 自动调查** | M4 | 仓库中不存在 |

---

## ⚠️ 已知架构偏差

计划假设 **Manager（控制面）+ Console（多租户前端）** 双仓分离；实际落地为
**单探针自包含**形态——能力集中在 `probe/{capture,agent,dashboard}`，
Manager / Console / gRPC 基本未动。M1 单机能力扎实，M2 集中管控线尚未启动。

---

## 🎯 下一步建议

| 优先级 | 任务 |
|---|---|
| 🔴 | 决策：是否启动 M2 控制面（Manager + gRPC + Console），还是继续深耕单探针 |
| 🟠 | proto/ 定义 agent↔manager gRPC IDL，作为 M2 前置 |
| 🟡 | 事件触发 PCAP（M3）：复用现有全流量落盘，加告警触发的片段提取 |
| 🟡 | ML：确认训练数据集/脚本是否存在（关键风险，见迁移清单第四章） |
