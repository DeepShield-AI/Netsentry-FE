# probe/

**SiteGuard 探针节点**——部署在被监控的网段。当前为可运行的**单探针自包含**形态。

## 组件

| 进程 | 语言 | 路径 | 端口 | 状态 |
|---|---|---|---|---|
| `siteguard-capture` | Rust | `capture/` | SHM IPC；Prometheus :9201 | ✅ 可运行（AF_PACKET v3 + nDPI） |
| `siteguard-agent` | Go | `agent/` | :7080（HTTP + `/ui/`） | ✅ 可运行（NetSentry 网络智能哨兵 + 130+ 视图组件） |
| `siteguard-watchdog` | Go | `watchdog/` | :7090（HTTP `/status`） | ✅ 可运行（进程监控 + 健康持久化 + 自动重启） |
| shared | Go | `shared/` | — | 公共库：统一配置加载 + 日志轮转 |
| dashboard | Vue 3 | `dashboard/` | 由 agent 在 `/ui/` 托管 | ✅ 可运行 |
| flowfeat | C++ | `flowfeat/` | CLI 工具 | ✅ 可运行 |

## 配置

所有组件共享 **`../config/config.yaml`**（统一配置文件）。启动时自动检测格式并解析。

## 数据流

```
NIC → capture (AF_PACKET v3 + nDPI 4.12, L2-L4) → SHM ring → agent
        → L7 解析 / 告警 / 异常检测 / 威胁情报 / 因果链 / ML 推理 → ClickHouse（可选；不可用则 Noop 内存 store）
        → 全流量 PCAP 落盘（段轮转 + .idx 偏移索引）
        → NetSentry 网络智能哨兵（16 工具）→ DeepShield 大模型（统一推理）
        → Uplink（WAL 断线重传 + 配置同步 + Token 定价心跳）
        → HTTP API (:7080) → dashboard (/ui/, 130+ 组件含 80 NetVisor 原生页面)

封存 PCAP 段 → flowfeat（数值特征向量）→ ClickHouse flow_features 表
            → Zeek 7.0.3（结构化协议日志）→ ClickHouse zeek_* 表 → Dashboard /traffic/zeek/

watchdog（独立进程）→ 监控 capture/agent 存活
        → 自动重启 + 告警
        → 刮取 agent /stats 数据 → 写入 ClickHouse probe_health 表
        → 系统资源采集（CPU/内存/磁盘/网卡）
```

## 日志

日志统一写入 `../log/YYYY-MM-DD/component-HHMMSS.log`（按天分文件夹，文件名带时间戳）。

## 相关文档

- 一键起整套：`sudo bash ../start.sh`（详见 `../INSTALL.md`）
- ML 推理服务：`../ml/`
- 架构设计：`../docs/ARCHITECTURE.md`
