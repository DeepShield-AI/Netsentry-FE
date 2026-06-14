# probe/

**SiteGuard 探针节点**——部署在被监控的网段。当前为可运行的**单探针自包含**形态。

| 进程 | 语言 | 路径 | 端口 | 状态 |
|---|---|---|---|---|
| `siteguard-capture` | Rust | `capture/` | (无 HTTP)，SHM IPC；Prometheus :9201 | ✅ 可运行（AF_PACKET v3 + nDPI） |
| `siteguard-agent` | Go | `agent/` | :7080（HTTP + `/ui/`） | ✅ 可运行 |
| `siteguard-ml` | Python | `ml/` | :7100 | 🚧 骨架（M2） |
| `siteguard` dashboard | Vue 3 | `dashboard/` | 由 agent 在 `/ui/` 托管 | ✅ 可运行 |

当前数据流（已实现）：

```
NIC → capture (AF_PACKET v3 + nDPI, L2-L4) → SHM ring → agent
        → L7 解析 / 告警 / 异常检测 / 威胁情报 → ClickHouse（可选；不可用则 Noop 内存 store）
        → 全流量 PCAP 落盘（段轮转）
        → HTTP API (:7080) → dashboard (/ui/)
```

目标数据流（M2+，尚未实现）：agent ↔ manager / ml 走 gRPC，告警经 Kafka，规则缓存用 Redis。

一键起整套：`sudo bash ../start.sh`（详见仓库根 `../INSTALL.md`、`../STATUS.md`）。

详见 `../docs/ARCHITECTURE.md`。
