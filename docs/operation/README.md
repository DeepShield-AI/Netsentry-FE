# docs/operation/

**运维 SOP**（Standard Operating Procedures），面向客户运维 / SOC 团队。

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
