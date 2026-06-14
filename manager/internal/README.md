# Manager internal packages

按职责分包，每个子目录在 M1/M2 阶段陆续填充。

| 包 | 职责 | 阶段 |
|---|---|---|
| `api/` | gRPC + HTTP gateway，对 Console 和 Probe 提供接口 | M1 |
| `probe/` | 探针纳管：注册、心跳、配置下发 | M1 |
| `tenant/` | 多租户隔离、组织树 | M2 |
| `rule/` | 规则中心：告警规则、威胁情报订阅 | M1 |
| `alert/` | 告警关联引擎、去重、状态机 | M2 |
| `audit/` | 操作审计日志 | M2 |
| `ml/` | 模型仓库 + 推送 | M2 |
| `store/` | ClickHouse + Postgres 客户端 | M1 |

迁移参考：`/root/SiteGuard-planning/asset-migration.md` §2
