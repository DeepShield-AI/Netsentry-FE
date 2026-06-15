# probe/

**SiteGuard 探针节点**——部署在被监控的网段。当前为可运行的**单探针自包含**形态。

| 进程 | 语言 | 路径 | 端口 | 状态 |
|---|---|---|---|---|
| `siteguard-capture` | Rust | `capture/` | SHM IPC；Prometheus :9201 | ✅ 可运行（AF_PACKET v3 + nDPI） |
| `siteguard-agent` | Go | `agent/` | :7080（HTTP + `/ui/`） | ✅ 可运行 |
| `siteguard-watchdog` | Go | `watchdog/` | :7090（HTTP `/status`） | ✅ 可运行（进程监控 + 自动重启） |
| dashboard | Vue 3 | `dashboard/` | 由 agent 在 `/ui/` 托管 | ✅ 可运行 |
| flowfeat | C++ | `flowfeat/` | CLI 工具 | ✅ 可运行 |

当前数据流（已实现）：

```
NIC → capture (AF_PACKET v3 + nDPI, L2-L4) → SHM ring → agent
        → L7 解析 / 告警 / 异常检测 / 威胁情报 → ClickHouse（可选；不可用则 Noop 内存 store）
        → 全流量 PCAP 落盘（段轮转）
        → HTTP API (:7080) → dashboard (/ui/)

watchdog（独立进程）→ 监控 capture/agent 存活 → 异常自动重启 + 告警 + 资源采集
```

ML 推理服务规划见仓库根 `../ml/`。

一键起整套：`sudo bash ../start.sh`（详见仓库根 `../INSTALL.md`）。

详见 `../docs/ARCHITECTURE.md`。
