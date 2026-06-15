# SiteGuard 文档

两层结构：

**顶层概览**（4 个入口文档）：
- `ARCHITECTURE.md` — 整体架构 + ADR
- `ROADMAP.md`     — M0-M5 路线图
- `DEVELOPMENT.md` — 开发者指南
- `DEPLOYMENT.md`  — 部署手册（M3 详写）

**专题子目录**（细节文档按主题归类）：
- `architecture/`  数据流、组件设计、协议、序列图
- `api/`           gRPC / HTTP API 规范，OpenAPI / proto
- `deployment/`    各形态部署详细手册
- `operation/`     运维 SOP、Watchdog 监控、故障诊断、性能调优

**关键运行时组件**：
- Agent `:7080` — 数据处理 + REST API + Dashboard 托管
- Watchdog `:7090` — 独立守护进程：进程监控、健康数据持久化、自动重启、告警

**配置与日志**：
- 统一配置：`config/config.yaml`（所有组件参数的单一来源）
- 日志目录：`log/YYYY-MM-DD/component-HHMMSS.log`（按天分文件夹）

**离线分析引擎**：
- flowfeat — 数值特征向量提取（ML 输入）
- Zeek 7.0 — 结构化协议日志（conn/dns/http/ssl/files → ClickHouse zeek_* 表）

迁移参考：`/root/SiteGuard-planning/asset-migration.md`
