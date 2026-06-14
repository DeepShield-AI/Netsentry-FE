# SiteGuard 部署手册（占位）

完整版本将在 **M3 GA 阶段**编写，内容覆盖：

- 硬件选型建议（10G NIC、CPU、内存、SSD）
- 网络拓扑（旁路 vs 串接、SPAN/TAP、VLAN）
- 操作系统调优（内核参数、网卡多队列、IRQ 亲和）
- ClickHouse 集群容量规划（带宽 → 存储天数）
- Postgres HA 配置
- Kafka 配置
- 探针安装（systemd / Docker / Helm）
- Manager 高可用部署
- 备份与恢复
- 升级流程
- 故障诊断手册

短期（M0-M2 阶段）参见：`deploy/README.md`。
