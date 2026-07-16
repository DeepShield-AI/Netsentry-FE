# NetSentry Roadmap

**目标**：10 Gbps 国产化商业 NDR 产品，18 个月内 GA。

> **进度标注（2026-07-10）**：勾选项 = 已实现可运行。注意实际落地顺序与原计划有偏差：
> 单探针纵切（capture + agent + 本地仪表盘）已超额完成，其中**部分原定 M2 的 capture 能力
> （L2-L4 解析、per-core 流表、SHM IPC）已提前在 M1 落地**。
> **capture/agent 深度优化 Phase 1–5（Shared-Nothing / Wire v5 / eBPF Pre-Filter / WAL Store / ColumnBatch）已全部实现并提交**。
> **新增完成（2026-07-10）**：Suricata IDS 集成、SSH/Syslog/NetBIOS 协议审计、因果推理引擎 R1-R8 全规则修复并运行。
> **新增完成（2026-07-16）**：IPC 丢包优化——异步 Flow Snapshot Worker Pool（pump 将 flow 快照移交给独立 worker goroutine）+ Go GC 调优（`GOGC=400` / `GOMEMLIMIT` 动态计算），IPC 丢包率从 21% 降至接近 0%。
> M1/M2 的集中管控线（Manager / Console 多租户 / gRPC）尚未启动。详见 `../STATUS.md`。

---

## M0 — 基线与原型（0-2 月）

**收尾 NetVisor v1.5，作为开发热身和现金流支持。**

- [x] 立项书 + 团队组建
- [x] NetSentry monorepo 骨架（v0.0.1 skeleton）
- [ ] NetVisor 架构 bug 修复（每包 goroutine、SQLite 写、告警 SQL）
- [ ] NetVisor C++ 中间层删除，Go 重写 split/pcap_parser
- [ ] NetVisor 测试 fixture 抢救到 NetSentry tests/

**交付**：NetVisor v1.5（开源版） + NetSentry 仓库基础

---

## M1 — 探针 1 Gbps Alpha（3-5 月）

**目标**：能在 1 Gbps 流量下稳定跑，内部演示。

### Probe Agent (Go)
- [x] parser / cache / intel / model / bytesize（已实现，含 TCP 重组、关联）
- [x] pipeline 重写为 bounded chan + worker pool（**不再每包 goroutine**）
- [x] 抓包：改由 Rust capture（AF_PACKET v3 + fanout）经 SHM IPC 喂入，非 gopacket
- [x] 告警引擎：内存索引 + 限流器
- [x] ClickHouse 批量写入（含历史查询 / janitor）
- [x] 进程归属：`/proc` baseline ✅ 已实现（procattr 模块）
- [x] 因果链分析引擎（causal 模块，R1-R8 规则全部运行，攻击链路自动关联）
- [x] HTTP/2 + QUIC 协议解析器
- [x] SSH / Syslog / NetBIOS 协议审计解析器
- [x] JA3/JA4 TLS 指纹提取
- [x] Suricata IDS 托管（AF_PACKET cluster 99，eve.json 告警入库）
- [x] Uplink 数据上传（WAL 断线重传 + 配置同步）
- [x] 告警规则持久化（rule_store + SQLite）
- [x] **Shared-Nothing per-pump pipeline（Phase 1）**
- [x] **WAL Tiered Store（Phase 4）**
- [x] **Wire v5 安全字段 + v1–v5 兼容解析（Phase 2 + 运行期修复）**
- [x] **SHM ring capture 重启自动恢复**
- [x] **IPC 丢包优化：异步 Flow Snapshot Worker Pool + Go GC 调优**
- [ ] gRPC API 给 Manager

### Manager (Go)
- [ ] gRPC + HTTP gateway 骨架
- [ ] 探针注册/心跳/配置下发
- [ ] 规则中心 CRUD（PostgreSQL）
- [ ] 告警接收（Kafka 消费）+ 写 ClickHouse

### Console (Vue 3)
- [x] 从 NetVisor 迁移 DashboardView / SessionsView / AlertRules
- [x] 实时流量看板
- [x] 告警列表 + 规则编辑
- [x] NetVisor 全部 80 个仪表盘页面迁移为原生 Vue 组件（无 iframe）

### 部署
- [ ] docker-compose 完整起栈
- [ ] 1G 流量发包测试床

**交付**：1 Gbps 单探针 alpha + 1-2 个灯塔客户立项 PoC

---

## M2 — 探针 5 Gbps Beta（6-9 月）

**目标**：单机 5 Gbps，多探针纳管，灯塔客户 PoC 上线。

### Probe Capture (Rust)
- [x] AF_XDP socket（aya 配合）— `src/xdp/` 已实现，AF_PACKET fallback
- [x] AF_PACKET source 抽象层（afpacket_source.rs）
- [x] 多核 fanout + 流哈希一致性绑核（PACKET_FANOUT_CPU + per-core worker）✅ 提前到 M1
- [x] L2-L4 解析（零拷贝手写 ETH/VLAN/v4/v6/TCP/UDP/ICMP）✅ 提前到 M1
- [x] 流表 per-core（hashbrown，惰性淘汰 + drain 快照）✅ 提前到 M1
- [x] eBPF Pre-Filter 占位代码（XDP/TC + BPF map）✅ 提前到 M1/深度优化 Phase 3
- ~~eBPF socket trace 做进程归属~~ — 已删除（旁路部署无法看到远端主机进程）
- [x] shared memory ring IPC（mmap SHM SPSC ring）✅ 提前到 M1

### Probe Agent (Go)
- [x] 切换到 Rust capture IPC 作为输入 ✅ 提前到 M1
- [x] L7 解析增强（HTTP/2、QUIC 元数据、增加 TLS extensions）✅
- ~~进程归属~~ — 已删除（旁路部署无法看到远端主机进程）
- [x] 集成 ML 推理 client（gRPC）✅
- [x] 移植 MAZU 异常检测（`internal/anomaly/`）✅ 提前到 M1
- [x] 因果链分析（causal 模块：linker + pattern + query）
- [x] Uplink 上传层（WAL + tee store + config sync）
- [x] PCAP 段索引 SQLite manifest store
- [x] SHM ring 消费者自动恢复（capture 重启后自愈）
- [x] Wire v5 FlowSnapshot 消费与 v1–v5 兼容解析
- [x] Column-Oriented Batch IPC 占位（frame type / header 定义）

### Probe ML (Python)
- [x] ML 推理 worker + gRPC client（Go 侧已实现）
- [ ] FastAPI + ONNX Runtime
- [ ] 应用分类模型上线
- [ ] 模型热更新协议

### Manager (Go)
- [ ] 多租户 + RBAC（casbin）
- [ ] 告警关联引擎（去重、状态机）
- [ ] 审计日志
- [ ] 模型仓库 + 推送

### 信创适配
- [ ] 统信 UOS 1060 兼容
- [ ] 麒麟 V10 SP3 兼容
- [ ] 鲲鹏 920 ARM64 构建

**交付**：5 Gbps beta + Manager v1 + 灯塔客户 PoC 部署

---

## M3 — 探针 10 Gbps GA（10-12 月）

**目标**：单机 10 Gbps 线速稳定，正式发布商业版。

### 性能
- [ ] capture SIMD 优化（解析、流哈希）
- [ ] cache-line align、避免 false sharing
- [ ] 批量优化（per-batch 解析、批量写）
- [ ] T-Rex 验证：单机 10G 长跑 24h，丢包率 < 0.01%

### 高可用
- [ ] 探针主备 + 自动切换
- [ ] Manager 双活 + Postgres 流复制
- [ ] ClickHouse 集群副本

### 合规与文档
- [ ] 等保 3 级材料 + 测评
- [ ] 密评 GM/T 0054
- [ ] CCRC 信息安全服务资质
- [ ] 完整运维手册、应急响应预案
- [ ] 客户案例集（3-5 个）

### 部署
- [ ] Helm Charts
- [ ] Ansible Playbooks（裸机）
- [ ] 一键安装包（rpm/deb）

**交付**：NetSentry 1.0 GA + 商业 License + 销售套件

---

## M4 — 企业级特性（13-15 月）

- [ ] SOAR 联动（SIEM/防火墙/EDR）
- [ ] 威胁情报订阅（自研 + 第三方）
- [ ] 取证回溯（事件触发 PCAP dump 到对象存储）
- [ ] 合规报表（等保、ISO 27001 模板）
- [ ] 飞腾 / 海光 国产 CPU 第二批适配
- [ ] 国产智能网卡评估（华为 SP6xx、中科驭数）

**交付**：NetSentry 1.5 + 大客户付费版

---

## M5 — 分布式与云原生（16-18 月）

- [ ] 多探针流哈希分发（横向扩展超过单机 10G）
- [ ] 云探针（VPC mirror / TAP / OVS sFlow）
- [ ] 公有云 SaaS 形态 Beta
- [ ] 与第三方 EDR/HIDS 数据融合

**交付**：NetSentry 2.0 + SaaS Beta

---

## 关键里程碑 KPI

| 时间点 | KPI |
|---|---|
| M1 末 | 1 Gbps × 24h 长跑，丢包率 < 0.1% |
| M2 末 | 5 Gbps × 24h，灯塔客户签 PoC |
| M3 末 | 10 Gbps × 24h，第一单付费客户 |
| M4 末 | 5+ 付费客户，1700 万营收 |
| M5 末 | 分布式部署能力，跨 N × 10G |
