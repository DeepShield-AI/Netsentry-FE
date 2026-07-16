# docs/operation/

**运维 SOP**（Standard Operating Procedures），面向客户运维 / SOC 团队。

## 当前可用

### Watchdog 自动监控

NetSentry 包含独立 watchdog 守护进程（`probe/watchdog/`），已实现：

- **进程监控**：每 5s 检查 capture/agent/clickhouse 存活（进程名扫描 + HTTP 探测 + systemd 状态）
- **自动重启**：连续 N 次失败后自动 kill+restart，带退避间隔和最大重启次数
- **系统资源采集**：CPU / 内存 / 磁盘 / 网卡状态 / 系统 uptime
- **Agent 指标刮取**：从 agent `/stats` + `/store/stats` 获取 pipeline 和持久化指标
- **健康持久化**：唯一写入 ClickHouse `probe_health` 表的组件（含 ClickHouse 自身存活状态）
- **告警**：写日志 `log/YYYY-MM-DD/watchdog-alert.log` + 可选 webhook（静默期防刷）
- **HTTP 状态端点**：`GET :7090/status` 返回所有进程 + 系统资源 + agent stats JSON

配置：统一配置文件 `config/config.yaml` 中的 `watchdog:` section

### Dashboard 运维页面

- **探针健康** `/ops/health`：CPU / 内存 / 磁盘 / 网卡 / 进程状态 / uptime
- **数据库健康** `/ops/database`：ClickHouse 连通性 / 版本 / 运行时间 / 表大小
- **全流量存储** `/ops/storage`：PCAP 磁盘用量 / 段文件数 / 容量规划
- **因果链分析** `/api/causal/chains`：攻击链路关联结果
- **告警规则管理** `/api/alert/rules`：规则 CRUD
- **PCAP 会话提取** `/api/pcap/session/:id`：按 ID 提取全流量会话

## 已实现的高级功能

### 因果链分析

Agent 内置因果链分析引擎（`internal/causal/`），自动关联网络会话中的攻击链路：

- **链路关联**：基于五元组、时间窗口、进程归因关联跨会话行为
- **模式匹配**：识别横向移动、端口扫描、数据外传等攻击模式
- **API**：`GET /api/causal/chains` 查询关联结果

### ML 推理

Agent 集成 ML 推理 client（`internal/ml/`），支持流特征异常检测：

- 流特征向量提取 → gRPC 推理 → 异常评分
- 与 ClickHouse `flow_features` 表联动

### IPC 丢包排查

生产环境中如遇 IPC 丢包，按以下步骤排查：

1. **检查 agent debug 端点**：`curl http://127.0.0.1:7080/debug/packet-drops` 查看 IPC 丢包统计
2. **确认异步 worker pool 启用**：agent 启动日志应包含 `pipeline: async flow-snapshot workers` 行。若未启用，检查 `main.go` 中 `hPool.StartAsync` 调用
3. **确认 GC 配置**：`start.sh` 启动日志应包含 `Go GC: GOGC=400 GOMEMLIMIT=...` 行。`GOMEMLIMIT` 按物理内存 40% 动态计算（下限 4GiB）
4. **确认采样配置**：`config.yaml` 中 `sample_strategy: all` + `poll_idle_us: 0` 确保全量纯自旋消费
5. **检查 Go GC 日志**：临时设置 `GODEBUG=gctrace=1`（`start.sh` 可选）观察 GC 频率与 mark-assist 时长
6. **Prometheus 指标**：`curl http://127.0.0.1:9201/metrics | grep netsentry_capture_ipc` 查看 capture 侧 IPC 丢包计数

> 经异步 flow snapshot worker pool + Go GC 调优后，IPC 丢包率从 21% 降至接近 0%。

### Uplink 数据上传

Agent 内置 Uplink 模块（`internal/uplink/`），负责探针 → Server 数据上传：

- **WAL 断线重传**：网络中断时写入 WAL，恢复后重传
- **Tee Store**：上传同时本地保留副本
- **配置同步**：从 Server 拉取配置更新
- **心跳**：定期上报探针健康状态

### 进程归因

Agent 通过 `/proc` baseline 实现流量 → 进程映射（`internal/procattr/`）：

- 扫描 `/proc/net/tcp` + `/proc/<pid>/fd` 关联 socket → PID
- 流量记录附带 `process_pid` / `process_name` / `process_exe` 字段

## 计划文档（M3 GA 起填充）

| 文档 | 内容 |
|---|---|
| `daily-checklist.md`        日常巡检清单（健康、容量、告警） |
| `incident-response.md`      告警响应流程：分级 / 升级 / 关闭 |
| `troubleshooting.md`        故障排查树（探针掉线、丢包、CH 写慢、告警延迟） |
| `performance-tuning.md`     生产环境性能调优 |
| `capacity-planning.md`      容量规划：何时扩容、扩容步骤 |
| `log-management.md`         日志收集、归档、查询 |
| `alert-rule-cookbook.md`    告警规则示例集 + 调优建议 |
| `ml-model-rotation.md`      ML 模型滚动更新流程 |
| `compliance-report.md`      合规报表导出（等保 / ISO 27001） |
| `forensics.md`              取证流程（事件触发 PCAP dump 检索） |
| `runbook-*.md`              特定故障 runbook |

## 内容标准

- 每篇文档**开头一段 5 行内**说清"什么时候用这篇"
- 命令 + 截图，不要纯文字描述
- 提供**判断标准**：什么算正常 / 什么算异常
- 末尾"升级链路"：本人解决不了找谁
