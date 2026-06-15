# docs/operation/

**运维 SOP**（Standard Operating Procedures），面向客户运维 / SOC 团队。

## 当前可用

### Watchdog 自动监控

SiteGuard 包含独立 watchdog 守护进程（`probe/watchdog/`），已实现：

- **进程监控**：每 5s 检查 capture/agent 存活（`/proc` 进程名扫描 + HTTP 探测）
- **自动重启**：连续 N 次失败后自动 kill+restart，带退避间隔和最大重启次数
- **系统资源采集**：CPU / 内存 / 磁盘 / 网卡状态 / 系统 uptime
- **告警**：写日志 `log/watchdog.log` + 可选 webhook（静默期防刷）
- **健康持久化**：写 ClickHouse `probe_health` 表
- **HTTP 状态端点**：`GET :7090/status` 返回所有进程 + 系统资源 JSON

配置文件：`probe/watchdog/configs/watchdog.yaml`

### Dashboard 运维页面

- **探针健康** `/ops/health`：CPU / 内存 / 磁盘 / 网卡 / 进程状态 / uptime
- **数据库健康** `/ops/database`：ClickHouse 连通性 / 版本 / 运行时间 / 表大小
- **全流量存储** `/ops/storage`：PCAP 磁盘用量 / 段文件数 / 容量规划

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
