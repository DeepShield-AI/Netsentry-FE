# NetSentry 文档

<div class="grid cards" markdown>

-   :material-rocket-launch:{ .lg .middle } __快速入门__

    ---

    安装部署、快速开始、Docker 环境搭建

    [:octicons-arrow-right-24: 安装部署](getting-started/installation.md)

-   :material-cog:{ .lg .middle } __架构设计__

    ---

    整体架构、探针组件、数据流设计

    [:octicons-arrow-right-24: 架构概览](architecture/overview.md)

-   :material-file-document:{ .lg .middle } __设计专题__

    ---

    PCAP 存储、多级索引、Transaction 因果链

    [:octicons-arrow-right-24: 设计专题](design/pcap-storage.md)

-   :material-wrench:{ .lg .middle } __开发者指南__

    ---

    开发环境搭建、编译运行、测试

    [:octicons-arrow-right-24: 开发指南](development/guide.md)

</div>

---

## 项目概览

**NetSentry** 是一个面向 10 Gbps 国产化商业 NDR（网络检测与响应）产品，已完成 capture/agent 深度优化 Phase 1–6，具备：

- **高性能抓包**：Rust AF_PACKET v3 + nDPI 协议识别 + Wire v5 安全字段前置
- **全流量存储**：PCAP 段文件 + .idx 偏移索引 + 多机联邦提取
- **WAL 分层存储**：mmap 追加 WAL segment + 异步批量 flush 到 ClickHouse
- **实时分析**：L7 协议解析、告警引擎、异常检测、威胁情报匹配
- **因果链分析**：攻击链路自动关联，横向移动检测
- **NetSentry 网络智能哨兵**：16 工具 + LLM Function Calling，统一连接 DeepShield 大模型，SSE 流式输出，Token 审计计费
- **ML 推理**：流特征异常检测，在线推理
- **进程归因**：流量 → 进程 PID/名称自动映射（/proc baseline）
- **Uplink**：探针 → DeepShield 大模型，WAL 断线重传，配置/定价心跳同步
- **持久化**：ClickHouse 批量写入 + 历史查询 + janitor 清理
- **可视化仪表盘**：Vue 3 单页应用，130+ 组件含 80 个 NetVisor 原生页面

## 架构总览

```
NIC → capture (Rust, AF_PACKET v3 + nDPI 4.12 + Wire v5 安全字段) → SHM ring → agent (Go)
       → L7 解析 / 告警 / 异常检测 / 威胁情报 / 因果链 / ML 推理 → WAL Store → ClickHouse
       → 全流量 PCAP 落盘（段轮转 + .idx 偏移索引）
       → NetSentry 网络智能哨兵 (16 工具) → DeepShield 大模型
       → Uplink（WAL 断线重传 + 配置/定价心跳）
       → HTTP API (:7080) → Dashboard (/ui/, 130+ 组件)

capture 侧：AF_PACKET v3 + eBPF Pre-Filter 占位代码 + Agent-Embedded Capture FFI 接口
agent 侧：Shared-Nothing per-pump pipeline + SHM ring 自动恢复（capture 重启自愈）
watchdog（独立进程）→ 进程监控 + 自动重启 + 健康持久化
```

## 关键运行时组件

| 组件 | 端口 | 职责 |
|------|------|------|
| `netsentry-capture` | SHM IPC | 高速抓包 + nDPI + Wire v5 安全字段 + eBPF 占位 + Embedded FFI + PCAP 写盘 |
| `netsentry-agent` | `:7080` | Shared-Nothing Pipeline + WAL Store + SHM 自动恢复 + L7 解析 + 告警 + NetSentry 网络智能哨兵 + ClickHouse + REST API + Dashboard |
| `netsentry-watchdog` | `:7090` | 进程监控 + 自动重启 + 健康持久化 |

## 文档结构

| 章节 | 内容 |
|------|------|
| [快速入门](getting-started/installation.md) | 安装部署、一键起 |
| [架构设计](architecture/overview.md) | 整体形态、组件设计 |
| [设计专题](design/pcap-storage.md) | 深度技术方案 |
| [开发者指南](development/guide.md) | 编译运行、贡献指南 |
| [运维手册](operation/index.md) | 日常运维 SOP |
| [研究课题](design/research-topics.md) | DPU 卸载、全流量索引、AF_XDP 等前沿课题 |
| [路线图](roadmap.md) | M0-M5 里程碑 |
