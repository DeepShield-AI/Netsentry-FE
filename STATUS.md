# SiteGuard Status

**Version**: 0.4.x — 单探针完整部署 + 独立 Watchdog
**Last updated**: 2026-06-15

## ✅ 已完成且可运行

整套探针单机闭环一键安装部署：

```bash
sudo bash install.sh --yes      # 安装依赖 + 编译 + 部署 systemd 服务
# 国内：sudo bash install.sh --yes --cn
```

- Dashboard: **http://\<IP\>:7080/ui/**
- Watchdog status: **http://\<IP\>:7090/status**

### capture（Rust）— `probe/capture/src/`
- AF_PACKET v3 + PACKET_FANOUT 多 worker 零拷贝抓包
- nDPI 4.12 应用层协议识别（300+ 协议）
- 流表 + 快照、全流量 PCAP 落盘 + 段轮转 + janitor 回收
- SHM IPC 出口、Prometheus exporter

### agent（Go）— `probe/agent/internal/`
- 协议解析 `parser/`、TCP 重组 `reassembly/`、关联 `correlate/`
- 流水线 `pipeline/`、IPC 读取 `ipc/`
- 告警引擎 `alert/`、异常检测 `anomaly/`、威胁情报 `intel/`
- ClickHouse 持久化 `store/`
- REST API + Dashboard 托管 `/ui/`
- 运维管理 API：探针健康 `/ops/health`、数据库健康 `/ops/database`、存储状态 `/ops/storage`

### watchdog（Go）— `probe/watchdog/`
- 独立守护进程，与 capture/agent 解耦
- 进程存活监控（`/proc` 扫描 + HTTP 探测）
- 连续失败自动重启（可配退避 + 最大重启次数）
- 系统资源采集：CPU / 内存 / 磁盘 / 网卡 / uptime
- 告警通知：日志 + 可选 webhook，同类静默防刷
- 健康状态持久化到 ClickHouse `probe_health` 表
- HTTP `/status` 端点暴露实时监控数据

### flowfeat（C++）— `probe/flowfeat/`
- 离线 PCAP 流特征提取（PcapPlusPlus + FFTW3）
- 输出 Zeek-style JSON，写入 ClickHouse

### dashboard（Vue 3）— `probe/dashboard/src/`
Overview / Alerts / Sessions / Transactions / TrafficStorage / VPN /
nDPI 协议分布 / 流特征 / Config / Status /
运维管理（探针健康 / 数据库健康 / 全流量存储）

### 部署
- `install.sh`：一键安装全部依赖 + 编译 + systemd 部署
- `start.sh`：启动 capture + agent + watchdog，watchdog 失败不阻塞
- `third_party/nDPI` + `third_party/PcapPlusPlus`：预置源码，离线编译
- `--cn` 国内镜像支持

### 数据库 — `schema/`
ClickHouse + PostgreSQL DDL
