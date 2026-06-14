# docs/deployment/

部署手册集合。**顶层 `../DEPLOYMENT.md`** 是入口索引，本目录按形态拆。

## 计划文档（M3 GA 阶段填充）

| 文档 | 受众 |
|---|---|
| `docker-compose.md`    单机开发态部署 | 开发者 / PoC |
| `kubernetes-helm.md`   K8s Helm Charts 部署 | 中大型客户 |
| `bare-metal-ansible.md` 裸机 Ansible 部署 | 政企 / 信创 |
| `installer-rpm.md`     RPM / DEB 安装包 | 离线环境 |
| `hardware-sizing.md`   硬件选型与性能估算 | 售前 |
| `network-topology.md`  旁路 vs 串接、SPAN/TAP、流量复制 | 实施 |
| `os-tuning.md`         内核参数 / IRQ 亲和 / NIC 多队列 | 实施 |
| `clickhouse-sizing.md` ClickHouse 容量规划（带宽 → 天数） | 实施 |
| `信创适配.md`          统信 / 麒麟 / 鲲鹏 / 飞腾 | 实施 |
| `upgrade-procedure.md` 版本升级流程 | 运维 |
| `backup-restore.md`    备份与恢复 | 运维 |
| `disaster-recovery.md` 灾备方案 | 大客户 |
