# docs/architecture/

架构细节文档。**顶层 `../ARCHITECTURE.md`** 给整体视图，本目录放专题：

| 待写文档 | 阶段 |
|---|---|
| `data-flow.md`              — 抓包→解析→告警→入库的完整数据流图 | M1 |
| `ipc-protocol.md`           — capture (Rust) ↔ agent (Go) 的 shm wire format | M2 |
| `flow-table-design.md`      — per-core flow table 设计 + cache 行布局 | M2 |
| `alert-engine-design.md`    — Hyperscan + DAG 规则引擎设计 | M2 |
| `multi-tenant-model.md`     — 多租户隔离与数据可见性 | M2 |
| `high-availability.md`      — Manager 双活、探针主备、CH/PG 副本 | M3 |
| `adr/`                      — Architecture Decision Records 历史 | M0+ |
