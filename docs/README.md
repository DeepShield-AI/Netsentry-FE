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
- Watchdog `:7090` — 独立守护进程：进程监控、自动重启、资源采集、告警

迁移参考：`/root/SiteGuard-planning/asset-migration.md`
