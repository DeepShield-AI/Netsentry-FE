# NetSentry

高性能网络流量探针，实时抓包、协议解析、告警检测、流特征提取，内置 **NetSentry 网络智能哨兵**（AI 安全分析）与可视化仪表盘。

## 代码结构

```
NetSentry/
├── config/
│   └── config.yaml            # 统一配置文件（Single Source of Truth）
│
├── probe/                     # 探针主体
│   ├── capture/               # Rust — AF_XDP/AF_PACKET 高速抓包，nDPI 协议识别，TAP 镜像，IPC 背压自适应
│   ├── agent/                 # Go  — L7 解析、告警、NetSentry 网络智能哨兵、ClickHouse 入库、REST API、Dashboard 托管
│   │   └── internal/
│   │       ├── pipeline/      #   Shared-Nothing 数据管线（per-pump IsolatedHandler，批量 flush）
│   │       ├── store/         #   WAL 分层存储（mmap 追加 → 异步批量 ClickHouse）
│   │       ├── suricata/      #   Suricata IDS 托管（TAP/AF_PACKET 模式、eve.json 入库、规则更新）
│   │       ├── analysis/      #   安全分析引擎（DNS异常/Beaconing/域名风险/攻击链/每日报告）
│   │       ├── flowfeat/      #   在线流特征提取（per-flow 113维特征实时计算）
│   │       ├── anomaly/       #   异常检测（端口扫描、流量基线突增）
│   │       ├── correlate/     #   事务关联（DNS/HTTP 配对、TCP 连接追踪、TLS 握手）
│   │       ├── alert/         #   告警引擎（规则告警 + IP/MAC 异常）
│   │       ├── uplink/        #   DeepShield 大模型对接（WAL 断线重传 + 配置同步 + LLM 推理代理）
│   │       ├── causal/        #   因果链分析（攻击链路自动关联）
│   │       ├── ipc/           #   POSIX SHM ring buffer 消费端（capture 重启自愈）
│   │       └── ml/            #   ML 推理 (HTTP/JSON REST)
│   ├── watchdog/              # Go  — 独立守护进程：进程监控、健康数据写入、自动重启、告警
│   ├── shared/                # Go  — 公共库：统一配置加载、日志（每日轮转）
│   ├── dashboard/             # Vue 3 + Element Plus + ECharts — 本地仪表盘 (agent 内置 /ui/ 路由)
│   └── flowfeat/              # C++ — 离线流特征提取 (PcapPlusPlus + FFTW3)
│
├── tool/                      # 工具集
│   ├── llm/                   #   LLM 智能体工具包 (Go module: tool schemas + API client)
│   ├── nDPI/                  #   nDPI 4.12 — 深度包协议识别库
│   ├── PcapPlusPlus/          #   PcapPlusPlus — C++ 数据包解析库
│   ├── suricata/              #   Suricata 7.0.8 — IDS 签名检测引擎（TAP/AF_PACKET 高速模式）
│   └── zeek/                  #   Zeek 7.0.3 — 深度协议分析引擎（完整源码，离线编译）
│
├── schema/                    # 数据库 DDL
│   ├── clickhouse.sql         #   ClickHouse 表结构
│   └── postgres.sql           #   PostgreSQL 表结构 (预留)
│
├── tester/
│   └── traffic-tester/        # Python — L2/L3/L7/应用层协议发包测试工具 (Flask + Scapy)
│
├── docs/                      # 项目文档 (MkDocs Material 站点)
│   ├── index.md               #   文档首页
│   ├── getting-started/       #   快速入门
│   ├── architecture/          #   架构设计 (数据流、存储、告警、NetSentry 网络智能哨兵)
│   ├── design/                #   设计专题 (PCAP存储、事务链、研究课题)
│   ├── operation/             #   运维指南
│   ├── development/           #   开发指南
│   ├── reference/             #   API 参考
│   └── roadmap.md             #   路线图 (M0-M5)
│
├── deploy/
│   └── compose/               # Docker Compose 开发依赖栈 (ClickHouse/PG/Redis/Kafka/MinIO)
│
├── rules/                     # IOC 规则目录（intel-puller 自动拉取，内容不入库）
│   ├── ip/                    #   恶意 IP 列表
│   ├── dns/                   #   恶意域名列表
│   ├── url/                   #   恶意 URL 列表
│   ├── certificate/           #   恶意证书哈希列表
│   └── suricata/              #   Suricata 规则文件
├── results/                   # 检测结果输出目录（运行时生成，内容不入库）
│   ├── suricata/              #   Suricata eve.json 输出
│   ├── alerts/                #   告警输出
│   └── ioc_hits/              #   IOC 命中记录 (JSONL)
├── log/                       # 运行日志（按天分文件夹：YYYY-MM-DD/component-HHMMSS.log）
├── mkdocs.yml                 # MkDocs 配置
├── install.sh                 # 一键安装：依赖下载 + 编译 + systemd 部署
├── start.sh                   # 启动脚本：读统一配置 → 编译 → 启动全套
├── go.work                    # Go workspace (shared + agent + watchdog)
└── Makefile                   # 顶层构建入口
```

## 安装部署

### 前置条件

- Linux (Ubuntu 20.04+ / CentOS 8+ / Debian 11+)
- root 权限 (需要 `CAP_NET_RAW`)
- 网卡已 UP

### 一键安装 (推荐)

```bash
git clone <repo-url> NetSentry && cd NetSentry
sudo bash install.sh --yes          # 安装全部依赖 + 编译 + 部署 systemd 服务
```

国内服务器：

```bash
sudo bash install.sh --yes --cn     # 自动使用国内镜像 (Go/Rust/npm/GitHub)
```

安装脚本自动完成：

| 步骤 | 内容 |
|------|------|
| 1 | 系统构建工具 (gcc, cmake, pkg-config, ...) |
| 2 | Go 1.24+ |
| 3 | Rust stable |
| 4 | Node.js 18+ |
| 5 | nDPI 4.12 (从 `tool/nDPI` 编译) |
| 6 | ClickHouse (可选，`--skip-clickhouse` 跳过) |
| 7 | PcapPlusPlus (从 `tool/PcapPlusPlus` 编译) |
| 8 | Zeek 7.0.3 (从 `tool/zeek/src` 编译，可选 `--skip-zeek` 跳过) |
| 9 | 编译 capture + agent + watchdog + flowfeat + dashboard |
| 10 | 创建 systemd 服务并启动 |

完成后访问 **http://\<IP\>:7080/ui/**

### 硬件感知自动调优

安装后运行 `--tune` 自动检测本机硬件并生成匹配的配置参数，避免 IPC 速率不匹配导致丢包：

```bash
# 检测硬件，打印推荐配置
agent --config config/config.yaml --tune

# 检测并直接写入配置文件
agent --config config/config.yaml --tune --apply

# JSON 输出（适合脚本集成）
agent --config config/config.yaml --tune --tune-json
```

自动调优检测项与对应策略：

| 检测项 | 数据来源 | 调优参数 |
|--------|----------|----------|
| NIC 链路速率 | `/sys/class/net/<iface>/speed` + `ethtool` | `ring_capacity`, `block_count`, `ipc_backpressure_threshold` |
| RSS 队列数 | `ethtool -l` + sysfs | `workers` |
| CPU 核数 | `runtime.NumCPU()` | `workers` |
| SHM 可用空间 | `statfs(/dev/shm)` | `ring_capacity` 上限约束 |
| 数据盘可用空间 | `statfs(pcap.dir)` | `pcap.max_disk_mb` |

各速率档位推荐值示例：

| 网卡速率 | ring_capacity | SHM/worker | block_count | flow_table |
|----------|---------------|------------|-------------|------------|
| 1 Gbps | 16K–32K | 32–64 MB | 32 | 16K |
| 10 Gbps | 131K | 256 MB | 160 | 256K |
| 25 Gbps | 262K | 512 MB | 400 | 512K |
| 40 Gbps | 131K (32w) | 256 MB | 512 | 512K |

### 常用命令

```bash
# 安装参数
sudo bash install.sh --help
sudo bash install.sh --check           # 仅检查环境，不安装
sudo bash install.sh --skip-clickhouse  # 不装 ClickHouse
sudo bash install.sh --skip-ndpi        # 不装 nDPI
sudo bash install.sh --skip-zeek        # 不装 Zeek

# 服务管理
systemctl status netsentry
systemctl restart netsentry
systemctl stop netsentry
journalctl -u netsentry -f              # 实时日志

# 手动启动 (前台，开发调试用)
sudo bash start.sh
sudo bash start.sh --iface eth0        # 指定网卡
sudo bash start.sh --listen :8080      # 指定监听端口
sudo bash start.sh --no-clickhouse     # 不连 ClickHouse
```

### 配置文件

系统使用**单一配置文件** `config/config.yaml`，所有组件从此文件读取参数：

```yaml
# config/config.yaml 主要 section：
global:       # tenant_id, probe_id, log_level, log_dir
network:      # iface, agent_listen(:7080), watchdog_listen(:7090)
capture:      # AF_XDP/AF_PACKET 参数、worker、流表、背压阈值
ipc:          # SHM 目录、ring 容量、ring 槽大小
pcap:         # 全流量存储开关、目录、段轮转、保留策略
clickhouse:   # 端点、库名、批量写入、行数保留
agent:        # 内存环大小、告警 TTL、流过滤
suricata:     # IDS 检测模式 (tap/af_packet/pcap)、TAP 设备、规则更新
flowfeat:     # 流特征抽取（数值向量 → ML）
flowfeat_online: # 在线流特征（per-flow 113维实时提取）
analysis:     # 安全分析引擎（DNS异常/Beaconing/域名风险/攻击链/每日报告）
zeek:         # 深度协议分析（conn/dns/http/ssl/files → 审计）
watchdog:     # 进程监控、重启策略、系统告警阈值
dashboard:    # 前端构建产物目录
deepshield:    # DeepShield 大模型对接 (数据上传、断线重传、配置同步)
llm:          # NetSentry 网络智能哨兵 (统一连接 DeepShield 大模型，uplink 模式)
```

通过 Dashboard `/config` 页面修改配置后会自动重启生效。
环境变量 `CONFIG=/path/to/custom.yaml` 可指定自定义配置。

### 日志

日志按天存放，文件名带启动时间戳：

```
log/
├── 2026-06-16/
│   ├── capture-221530.log
│   ├── agent-221530.log
│   └── watchdog-221530.log
└── 2026-06-17/
    └── ...
```

## API

### Agent (:7080)

#### 实时数据

| 端点 | 说明 |
|------|------|
| `GET /health` | 健康检查 |
| `GET /version` | 版本信息 |
| `GET /stats` | 实时流量统计 (pps, bps, 流数, 协议分布) |
| `GET /ndpi/named` | nDPI 协议分布 (按名称) |
| `GET /recent/dns?n=20` | 最近 DNS 解析 |
| `GET /recent/http?n=20` | 最近 HTTP 请求 |
| `GET /recent/tls?n=20` | 最近 TLS 握手 |
| `GET /recent/icmp?n=20` | 最近 ICMP 报文 |
| `GET /recent/ssh?n=20` | 最近 SSH 会话 |
| `GET /recent/syslog?n=20` | 最近 Syslog 事件 |
| `GET /recent/netbios?n=20` | 最近 NetBIOS 活动 |
| `GET /recent/alerts?n=50` | 最近告警 |
| `GET /recent/flows?n=50` | 最近流记录 |
| `GET /recent/l2events?n=50` | 最近 L2 事件 |
| `GET /recent/dns_transactions?n=20` | 最近 DNS 事务 |
| `GET /recent/http_transactions?n=20` | 最近 HTTP 事务 |

#### 历史查询 (ClickHouse)

| 端点 | 说明 |
|------|------|
| `GET /history/flows` | 历史流量查询 (时间范围 + 分页) |
| `GET /history/hunt` | 多字段过滤会话检索 (IP/端口/协议/应用/分类/进程) |
| `GET /history/dns` | DNS 会话历史 |
| `GET /history/http` | HTTP 会话历史 |
| `GET /history/tls` | TLS 会话历史 |
| `GET /history/icmp` | ICMP 会话历史 |
| `GET /history/ssh` | SSH 会话历史 |
| `GET /history/syslog` | Syslog 事件历史 |
| `GET /history/netbios` | NetBIOS 活动历史 |
| `GET /history/alerts` | 告警历史 |
| `GET /history/flow-features` | 流特征历史 |
| `GET /history/dns_transactions` | DNS 事务历史 |
| `GET /history/http_transactions` | HTTP 事务历史 |
| `GET /history/l2frames` | L2 帧历史 |
| `GET /history/l2stats` | L2 统计 |
| `GET /history/l2timeseries` | L2 时间序列 |
| `GET /history/l2conversations` | L2 会话关系 |
| `GET /insights/overview` | 概览统计聚合 |
| `GET /insights/transactions` | 事务洞察 |

#### PCAP 全流量存储

| 端点 | 说明 |
|------|------|
| `GET /pcap/stats` | 存储状态 (文件数, 磁盘用量) |
| `GET /pcap/files` | 段文件列表 |
| `GET /pcap/extract` | 按 IP/时间范围提取 PCAP 下载 |
| `GET /pcap/session` | 按会话五元组提取 PCAP |
| `GET /pcap/sessions` | 批量会话 PCAP 提取 |
| `GET /pcap/session-by-id` | 按 session ID 提取 |
| `GET /pcap/session-federated` | 多机联合 PCAP 提取 |
| `GET /pcap/manifest` | PCAP 段索引清单 |
| `GET /pcap/session-index` | 会话 → 段映射索引 |

#### 配置与运维

| 端点 | 说明 |
|------|------|
| `GET /api/config` | 当前配置 |
| `POST /api/config` | 更新配置 (自动重启) |
| `GET /api/config/yaml` | 原始 YAML 配置 |
| `PUT /api/config/yaml` | 写入 YAML 配置 |
| `GET /ops/health` | 探针健康快照 |
| `GET /ops/health/history` | 健康历史趋势 |
| `GET /ops/database` | 数据库健康 |
| `GET /ops/storage` | 全流量存储状态 |
| `GET /store/stats` | 存储引擎统计 |

#### 安全分析引擎

| 端点 | 方法 | 说明 |
|------|------|------|
| `/analysis/status` | GET | 引擎状态（各检测器启用状态+最新结果数量） |
| `/analysis/dns-anomalies` | GET | DNS 异常检测结果（DGA集群/NXDOMAIN风暴/DNS隧道） |
| `/analysis/beaconing` | GET | Beaconing 周期性 C2 回连检测结果 |
| `/analysis/domain-risk` | GET | 域名风险评分（多信号加权：DGA/IOC/客户端/NXDOMAIN/频率/长度） |
| `/analysis/incidents` | GET | 攻击链关联结果（Kill Chain 多阶段事件） |
| `/analysis/daily-stats` | GET | 每日安全态势摘要 |
| `/analysis/run?analyzer=X` | POST | 手动触发指定分析器 |

> 详细参数和返回值见 [API 参考文档](docs/API.md#安全分析-api)

#### 威胁分析

| 端点 | 说明 |
|------|------|
| `GET /alert/rules` | 告警规则列表 |
| `POST /alert/rules` | 告警规则管理 (增删改) |
| `GET /causal/chain` | 因果链查询 |
| `GET /causal/patterns` | 攻击模式库 |
| `GET /causal/match` | 模式匹配 |

#### NetSentry 网络智能哨兵

| 端点 | 说明 |
|------|------|
| `POST /api/chat` | AI 对话 (SSE 流式, LLM Function Calling) |
| `GET /api/chat/history` | 聊天历史 (多会话, 按用户) |
| `POST /api/chat/history` | 保存聊天历史 |
| `DELETE /api/chat/history` | 清除聊天历史 |
| `GET /api/chat/audit` | Token 用量审计 (按用户/API Key 统计) |

#### DeepShield Uplink

| 端点 | 说明 |
|------|------|
| `GET /api/uplink/status` | 上传连接状态 |
| `POST /api/uplink/connect` | 连接到 DeepShield 大模型 |
| `POST /api/uplink/disconnect` | 断开连接 |
| `GET /api/config/sync/status` | 配置同步状态 |
| `POST /api/config/sync/trigger` | 手动触发配置同步 |
| `POST /api/query` | 透传查询 (Server → Probe 拉取) |

### Watchdog (:7090)

| 端点 | 说明 |
|------|------|
| `GET /status` | 进程存活 + 系统资源 JSON |

## Dashboard

Dashboard 为 Vue 3 + Element Plus SPA，通过 agent 内置的 `/ui/` 路由托管。

### 页面结构

| 模块 | 页面 | 功能 |
|------|------|------|
| **概览** | 系统概览 | 流量速率、协议分布、Top IP/端口、AI 建议卡片 |
| **流量分析** | 会话列表 | 五元组会话表，行展开详情 |
| | 全流量取证 | Arkime 风格多 Tab (统计/SPI视图/SPI图/连接图/Hunt) |
| **协议分层** | 链路层/网络层/传输层/应用层 | 各层协议解析详情 |
| **事务关联** | DNS/HTTP/TLS/ICMP/SSH/Syslog/NetBIOS | 事务配对、响应延迟、重传分析 |
| | 邮件/数据库/金融/游戏/... | 14 类应用事务深度分析 |
| **Zeek 分析** | 概览/连接/DNS/HTTP/SSL/文件 | Zeek 离线分析结果展示 |
| **应用观测** | 按应用分类浏览 | Web/流媒体/社交/文件传输/... |
| **威胁告警** | 告警列表 | 规则告警 + 异常检测 |
| | 因果链 | 攻击路径可视化 |
| **流特征** | 特征向量 | ML 特征展示、FFT 频谱 |
| **运维管理** | Server 对接 | DeepShield 上传状态、连接/断开 |
| | 数据库健康 | ClickHouse 表大小、行数、插入速率 |
| | 全流量存储 | PCAP 段文件、磁盘用量、保留策略 |
| | Token 用量 | LLM Token 消耗统计（按用户、API Key 分组） |
| | 配置管理 | YAML 编辑器、热重载 |
| **AI 分析** | 智能助手 | 多会话聊天、可折叠侧边栏、思考过程展示、图表渲染 |
| **NetVisor 集成** | 80 原生页面 | 流量/安全/审计/协议质量/流量分析/管理配置（无 iframe，独立运行） |

### 取证分析

`/ui/#/traffic/forensics` 参考 Arkime 设计风格：

| Tab | 功能 |
|------|------|
| **统计** | 协议分布、Top IP/端口、流量趋势、告警概览 |
| **SPI 视图** | 单字段值的时间分布柱状图 |
| **SPI 图** | per-value sparkline：每个字段值独立一行，显示会话数/字节数 + 时间直方图 |
| **连接** | 力导向图可视化源-目的连接关系，节点按角色着色，支持拖拽和缩放 |
| **Hunt** | 多字段过滤会话检索，支持 PCAP 提取 |

SPI 图支持字段选择（应用协议/端口/IP/分类/主机/协议/进程）、Top N 调节、时间范围预设（1h/6h/24h/7d/30d）。

### AI 分析助手

多会话对话界面，支持：

- **多对话管理** — 创建、切换、删除独立对话，历史按用户持久化
- **可折叠侧边栏** — 对话列表折叠后聊天区域自动扩展
- **实时思考过程** — SSE 流式展示工具调用进度（调用中/结果预览）
- **内联图表渲染** — LLM 通过 `render_chart` 工具生成 ECharts 可视化
- **Token 用量追踪** — 每条消息显示 token 消耗，运维页面按用户/API Key 统计

## 技术栈

| 组件 | 技术 | 说明 |
|------|------|------|
| **capture** | Rust + AF_XDP + AF_PACKET v3 | 零拷贝抓包，多线程 worker，TAP 镜像，IPC 背压自适应 |
| **agent** | Go + net/http + Shared-Nothing | L7 解析、告警引擎、WAL 存储、Suricata 托管、REST API、自动调优 |
| **watchdog** | Go | 独立守护进程：进程监控、自动重启、资源采集、健康数据写入 ClickHouse、告警 |
| **dashboard** | Vue 3 + Element Plus + Vite | SPA，agent 内置托管，130+ 视图组件（含 80 个 NetVisor 原生页面） |
| **flowfeat** | C++ + PcapPlusPlus + FFTW3 | 离线 PCAP 流特征提取 (Zeek-style JSON) |
| **协议识别** | nDPI 4.12 | 300+ 应用层协议，Rust FFI 调用 |
| **深度分析** | Zeek 7.0.3 | 离线 PCAP 段协议分析（conn/dns/http/ssl/files） |
| **安全分析引擎** | Go + ClickHouse | 5 分析器周期执行：DNS 异常/Beaconing/域名风险/攻击链/每日报告，结果入库 |
| **在线流特征** | Go | per-flow 113 维特征实时提取（Welford/TDigest/FFT），无 PCAP 依赖 |
| **因果链分析** | Go | 攻击链路自动关联（横向移动检测，R1-R8 规则引擎） |
| **异常检测** | Go | 端口扫描检测、流量基线突增检测（可解释规则，非黑盒 ML） |
| **事务关联** | Go | DNS/HTTP 请求-响应配对、TCP 连接追踪、TLS 握手时延关联 |
| **ML 推理** | Go + gRPC | 流特征异常检测，在线推理 |
| **进程归因** | Go + /proc | 流量 → 进程 PID/名称自动映射 |
| **Suricata IDS** | C (托管子进程) | 实时 IDS 签名检测（TAP 镜像 + AF_PACKET workers 多线程，5-8 Gbps） |
| **存储** | ClickHouse | 列式存储，行数保留策略，流量日志 + 流特征 + Zeek 日志 + 告警 |
| **IPC** | POSIX SHM + SPSC ring buffer | capture → agent 零拷贝传输，背压降级 + 热恢复 |
| **NetSentry 网络智能哨兵** | Go + LLM Function Calling | 自然语言安全分析：16 工具三层架构（SQL自由查询/快捷工具/PCAP深度分析），统一连接 DeepShield 大模型 |
| **Uplink** | Go + WAL + gzip | 探针 → DeepShield 大模型，数据上传、断线重传、配置/定价心跳、LLM 推理代理 |
| **PCAP 联邦** | Go | 多机 PCAP 提取：协调节点扇出到对等探针，合并下载 |
| **自动调优** | Go | 硬件感知配置生成（NIC速率/CPU/SHM/磁盘 → 最优参数） |

## NetSentry 网络智能哨兵 (AI Agent)

内置安全分析智能体，统一连接 **DeepShield 大模型**，通过 LLM Function Calling 自动调用 **16 个工具函数**（三层架构）：

| 层次 | 工具 | 说明 |
|------|------|------|
| 快捷查询 | `query_sessions` | 按 IP/端口/协议/进程过滤网络会话 |
| 快捷查询 | `query_dns` / `query_http` | DNS/HTTP 会话历史 |
| 快捷查询 | `query_alerts` | 安全告警查询 |
| 快捷查询 | `get_top_talkers` | 流量 Top N 排名 |
| 快捷查询 | `get_protocol_stats` | nDPI 协议分布 |
| 快捷查询 | `get_traffic_stats` | 实时流量统计 |
| 快捷查询 | `get_risk_flows` | nDPI 风险流量 |
| **SQL 自由查询** | `query_clickhouse` | **LLM 自写只读 SQL，覆盖任意分析需求** |
| SQL 自由查询 | `list_tables` | ClickHouse 表结构（供 LLM 参考写 SQL）|
| SQL 自由查询 | `list_pcap_segments` | PCAP 段文件列表 |
| PCAP 深度 | `analyze_pcap_tshark` | tshark 包级协议解析 |
| PCAP 深度 | `analyze_pcap_flowfeat` | PcapPlusPlus 流特征提取 |
| PCAP 深度 | `analyze_pcap_zeek` | Zeek 协议语义分析 |
| 深度分析 | `execute_code` | Python 沙箱（数据处理/计算，30s 超时）|
| 可视化 | `render_chart` | 生成 ECharts 图表（前端内联渲染） |

**核心设计**：`query_clickhouse` 让 LLM 直接写 SQL 查 ClickHouse，一个工具覆盖无限查询场景（如按国家分组、时间段统计、多表 JOIN 等），无需为每种需求单独开发工具。

智能体自动选择工具层次和组合，最多 8 轮工具调用后输出 Markdown 格式分析报告。

**对话功能**：

- SSE 流式输出，实时展示思考过程和工具调用进度
- 多会话管理 — 独立对话线程，服务端 JSON 持久化
- Token 消耗审计 — 按用户和 API Key 分组统计，定价由 DeepShield 大模型心跳下发
- 速率限制 — 默认 30 RPM，由 DeepShield 大模型集中管控

配置：
```yaml
# config/config.yaml
llm:
  uplink_mode: true
  # DeepShield 大模型集中管控：推理、定价、速率限制
  # 探针无需配置模型端点或密钥
```

详见 [NetSentry 网络智能哨兵文档](docs/architecture/ai-agent.md) 和 [AI 能力与计费](docs/AI.md)。

## 安全分析引擎

内置多层安全分析引擎，周期性从 ClickHouse 读取流量/告警/IOC 数据，进行自动化威胁检测：

| 分析器 | 周期 | 功能 |
|--------|------|------|
| **DNS 异常检测** | 5 分钟 | DGA 域名集群识别、NXDOMAIN 风暴检测、DNS 隧道检测 |
| **Beaconing 检测** | 1 小时 | 周期性 C2 回连识别（连接间隔统计 + 抖动率评分） |
| **域名风险评分** | 1 小时 | 6 信号加权评分（DGA/IOC/客户端分布/NXDOMAIN/频率/长度） |
| **攻击链关联** | 30 分钟 | Kill Chain 多源 BFS 关联（告警+IOC+检测事件→多阶段事件链） |
| **每日安全报告** | 每天 02:00 UTC | 流量/告警/IOC/Suricata 聚合 + 风险评分 + Top 实体 |

所有超参数通过 `config.yaml` 的 `analysis:` 节配置，包括检测阈值、权重、查询上限等。

结果持久化到 4 张 ClickHouse 表：
- `security_events` — 所有检测事件
- `domain_risk_scores` — 域名风险评分
- `incident_chains` — 关联攻击链
- `security_daily_stats` — 每日态势摘要

配置示例：
```yaml
analysis:
  enabled: true
  dns_anomaly:
    enabled: true
    interval_seconds: 300
    dga_threshold: 0.7
    critical_threshold: 0.8
  beaconing:
    enabled: true
    min_connections: 20
    max_jitter: 0.1
    emit_threshold: 0.5
  domain_risk:
    enabled: true
    weight_dga: 0.25
    weight_ioc: 0.20
  correlator:
    enabled: true
    min_stages: 3
  daily_report:
    enabled: true
    hour: 2
```

## DeepShield 大模型对接 (Uplink)

探针统一连接 **DeepShield 大模型**，实现：

- **LLM 推理代理** — NetSentry 网络智能哨兵的所有 LLM 请求统一通过 DeepShield 大模型推理
- **Token 定价心跳** — 倍率、基准价格、速率限制由 DeepShield 大模型下发
- **数据上传** — 按表配置上传策略 (`full` / `summary` / `sample_N` / `none`)，gzip 压缩
- **断线重传** — 磁盘 WAL 缓冲，失败批次自动指数退避重试
- **心跳注册** — 探针自动注册，定期心跳
- **配置同步** — 推送配置变更，探针热更新
- **数据拉取** — 可反向查询探针数据 (`/api/query`)
- **Dashboard 管控** — 运维页面一键连接/断开，状态实时监控

```yaml
# config/config.yaml
deepshield:
  enabled: true
  server_url: http://172.19.108.186:30417
  api_key: sk-sg-probe-001
  upload_policy:
    alert_logs: full
    session_flows: summary
    l2_frames: none
```

## Suricata TAP 高速检测

AF_XDP 模式下数据包被重定向到用户态，不经过内核 AF_PACKET 路径。为让 Suricata 获得实时流量，采用 **TAP 镜像**方案：

```
NIC (eth0) → AF_XDP 零拷贝 → netsentry-capture worker
  ├─→ SHM ring → agent (流分析/nDPI/告警)
  └─→ write(TAP fd) → nstap0 (MTU 9000) → Suricata AF_PACKET workers (多线程 IDS)
```

**优势**：

| 指标 | TAP 模式 (mode: tap) | PCAP 离线模式 (mode: pcap) |
|------|---------------------|---------------------------|
| 延迟 | < 1ms | 15-30s |
| 吞吐 | 5-8 Gbps (8核) | 受限于磁盘 I/O |
| Suricata 模式 | AF_PACKET workers (多线程) | 单线程读文件 |
| 规则命中 | 实时告警 | 延迟告警 |

配置：

```yaml
# config/config.yaml
suricata:
  enabled: true
  mode: tap           # 推荐：实时高速检测
  tap_device: nstap0  # TAP 设备名（capture 自动创建）
```

capture 侧配置（start.sh 自动生成）：

```toml
[tap_mirror]
enabled = true
device = "nstap0"
```

## IOC 威胁情报匹配

探针内置 **intel-puller**，定期从 DeepShield 服务端拉取 IOC 指标库（恶意 IP / 域名 / URL / 证书哈希），在 agent 端进行 **O(1) 本地匹配**。

### 匹配流程

```
DeepShield Server → intel-puller (5min 拉取) → 本地 map 索引
                                                    ↓
capture (nDPI) → FlowSnapshot (IP/Host/URL/CertHash) → Dispatcher.checkIOCMatches
                                                    ↓
                                           MatchAll (单次 RLock, 5 项查找)
                                                    ↓
                                     命中 → emitAlert + writeIOCHit (JSONL)
```

### 匹配类型

| 类型 | 数据来源 | 查找方法 |
|------|----------|----------|
| **源/目的 IP** | 五元组 SrcIP / DstIP | `MatchAll` → map lookup |
| **域名** | nDPI host_server_name (DNS query / TLS SNI / HTTP Host) | `MatchAll` → map lookup |
| **URL** | nDPI HTTP URL | `MatchAll` → map lookup |
| **证书哈希** | TLS cert SHA1 | `MatchAll` → map lookup |

### 性能

- **单次匹配开销**：37ns（100k IOC 索引，含 5 项 map 查找 + 1 次 RLock）
- **调用频率**：每个 flow snapshot 一次（非每包），典型 3.3k snapshots/s → 0.12ms/s
- **IOC 命中后**：emitAlert（经 RateLimiter 去重）+ JSONL 写入 `results/ioc_hits/`
- **与 IOC 数量无关**：map 查找为 O(1)，100k 与 1M IOC 索引开销相同

### 输出目录

```
results/
├── suricata/              # Suricata eve.json（实时 IDS 告警）
├── alerts/                # 告警输出
└── ioc_hits/              # IOC 命中记录 (ioc_hits.jsonl, 每行一条 JSON)
```

`rules/` 目录由 intel-puller 自动拉取填充，包含拉取的 IOC 列表和生成的 Suricata 规则：

```
rules/
├── ip/                    # 恶意 IP 列表 (ds-malicious-ips.list)
├── dns/                   # 恶意域名列表 (ds-malicious-domains.list)
├── url/                   # 恶意 URL 列表 (ds-malicious-urls.list)
├── certificate/           # 恶意证书哈希列表 (ds-malicious-hashes.list)
└── suricata/              # 生成的 Suricata 规则 (ds-ioc.rules, sslbl.rules)
```

配置：

```yaml
# config/config.yaml
deepshield:
  enabled: true
  server_url: http://<deepshield-server>:30417
  api_key: sk-sg-probe-001
```

## 性能

| 维度 | 指标 | 说明 |
|------|------|------|
| capture 单核（无 nDPI） | ~7-8 Mpps | AF_XDP + 手写 L2-L4 解析 |
| capture 单核（含 nDPI 均摊） | ~6 Mpps | 流表 upsert ~30 ns + nDPI 前 N 包 ~200 ns |
| agent 混合流量 | ~25-40 Mpps (≈60-96 Gbps) | Shared-Nothing per-pump pipeline，典型 300B 均包 |
| TAP 镜像吞吐 | 5-8 Gbps (8核) | 内核 TAP 队列写入 |
| IPC 开销 | ~30 ns/pkt | mmap SHM SPSC ring |
| 10G 小包线速 | 14.88 Mpps | 约 2-3 capture 核即可扛住 |
| 端到端告警延迟 | < 1s | 告警引擎内存索引 |
| Suricata IDS 延迟 | < 1ms | TAP 模式 vs PCAP 模式 15-30s |

**关键优化技术**：

- **Shared-Nothing Pipeline** — 每 SHM pump 独立 `IsolatedHandler`，本地缓冲 flow 快照后批量 flush，消除跨核锁争抢
- **异步 Flow Snapshot Worker Pool** — pump 将 flow 快照批量移交给独立 worker goroutine 处理（`OnFlowSnapshot` 中的 `*model.Flow` 构建与聚合），pump 不因 GC mark-assist 停顿而停止排空 ring，消除周期性 IPC 丢包尖峰
- **Go GC 调优** — `GOGC=400` 放宽 GC 阈值至 4×（减少 GC 次数）；`GOMEMLIMIT` 按物理内存 40% 动态计算（下限 4GiB），避免堆触及软上限导致近乎持续 GC；SHM ring 为 off-heap mmap，不计入 `GOMEMLIMIT`
- **Wire v5 安全字段** — FlowSnapshot 直接携带 JA3/JA3S/DNS/HTTP/TLS 字段，`parse_level: 0` 仍具安全检测能力
- **WAL Tiered Store** — mmap 追加 WAL segment + 异步批量 flush 到 ClickHouse，ClickHouse 不可用时本地降级
- **计数器批量刷新** — 每 pump 本地累加，每 4096 包刷一次 atomic（降 4096× 跨核争抢）
- **零分配包解析** — 手写字节级 L4/L7 parser 替代 gopacket + bufio

## IPC 背压与高速网卡

capture 与 agent 通过 POSIX SHM SPSC ring buffer 通信。针对高速网卡 (10G+) 的优化：

- **自适应背压** — IPC 连续丢帧超过阈值时切换到 first-packet-only 采样模式，丢帧恢复后自动还原
- **异步 Flow Snapshot 处理** — pump 将 flow 快照批量移交给独立 worker goroutine（`handlerPool.StartAsync`），避免 `OnFlowSnapshot` 中的重分配（`*model.Flow` 构建）在 pump goroutine 上触发 GC mark-assist 导致 ring 排空停顿。worker 数量按 `GOMAXPROCS/8`（4–16）自动配置，channel 深度 1024 批次，满时安全阀回退同步处理
- **Go GC 调优** — `start.sh` 动态设置 `GOGC=400` + `GOMEMLIMIT`（物理内存 40%，下限 4GiB），减少 GC 频率，避免纯自旋 pump 占满核心时触发周期性 GC-assist 停顿 → ring 堆满丢包
- **内层心跳** — worker 在帧处理内循环每 8192 帧更新一次心跳，消除高流量场景下的假卡死误报
- **Watchdog** — supervisor 线程每 2 秒检测 worker 心跳，卡死自动重启（最多 N 次）
- **崩溃恢复** — ring 的 `drop_count` 在崩溃后保留（累计 gauge），`write_idx/read_idx` 重置
- **自动调优** — `--tune` 根据 NIC 速率自动计算 ring 容量、block_count 等参数

> **IPC 丢包优化效果**：经上述异步 worker pool + GC 调优后，IPC 丢包率从 21% 降至接近 0%，偶发性突发丢包（原最高 5.3%）已消除。

## PCAP 全流量存储

capture 将完整数据包写入 PCAP 段文件，支持：

- **段轮转** — 按大小 (`segment_mb`) 或时间 (`segment_seconds`) 自动轮转
- **磁盘保护** — 总大小超过 `max_disk_mb` 时按最旧优先删除
- **保留策略** — 按天自动清理过期段文件 (`pcap.retention_days`，默认 3 天)
- **压缩归档** — 封口后可选 zstd 压缩
- **会话提取** — 按五元组 + 时间范围提取对应包，支持下载
- **多机联邦** — 跨探针 PCAP 提取，协调节点扇出到对等探针合并

## 测试工具

### Traffic Tester

多层协议发包工具，用于验证探针协议解析能力。支持 L2 / L3 / L7 / 应用层四个层级的协议模拟。

```bash
cd tester/traffic-tester
pip3 install -r requirements.txt
sudo python3 app.py --port 8900 --iface eth0
```

支持 **13 种 L2 协议**（ARP/LLDP/STP/VLAN/EAPOL/广播风暴/MAC Flood 等）、**30 种 L3 协议**（ICMP/ICMPv6/IGMP/IP 分片/DHCP 等）、**L7 协议**（DNS/HTTP/TLS/QUIC 等）和 **22 种应用层协议**：

| 分类 | 协议 | 端口 |
|------|------|------|
| 邮件 | SMTP, POP3, IMAP | 25, 110, 143 |
| 远程访问 | SSH, Telnet, RDP, VNC | 22, 23, 3389, 5900 |
| 文件传输 | FTP | 21 |
| 数据库 | MySQL, PostgreSQL, Redis, MongoDB | 3306, 5432, 6379, 27017 |
| 消息队列 | MQTT, AMQP | 1883, 5672 |
| VoIP | SIP | 5060 |
| 网络管理 | NTP, SNMP | 123, 161 |
| 流媒体 | RTSP, HTTP-Video (HLS/DASH) | 554, 80 |
| 认证目录 | Kerberos, LDAP | 88, 389 |

TCP 流采用 SYN → PSH/ACK(data) → FIN/ACK 三包模式，确保通过 agent 流过滤（`TCPMinPackets=3`）并被 nDPI 正确分类。

提供 Web UI 和 REST API：

```bash
curl -X POST http://localhost:8900/api/generate -H "Content-Type: application/json" \
  -d '{"protocol": "SMTP", "count": 10}'
curl -X POST http://localhost:8900/api/suite/l2    # L2 全套测试
curl -X POST http://localhost:8900/api/suite/l3    # L3 全套测试
curl -X POST http://localhost:8900/api/suite/l7    # L7 全套测试
curl -X POST http://localhost:8900/api/suite/app   # 应用层全套测试
```

## 文档

项目使用 [MkDocs Material](https://squidfunk.github.io/mkdocs-material/) 构建文档站点。

```bash
# 本地预览
pip install -r docs/requirements.txt
mkdocs serve                          # http://127.0.0.1:8000

# 构建静态站点
mkdocs build                          # 输出到 site/
```

文档结构：

| 章节 | 内容 |
|------|------|
| [快速入门](docs/getting-started/) | 安装、配置、首次使用 |
| [架构设计](docs/architecture/) | 数据流、存储方案、告警引擎、NetSentry 网络智能哨兵 |
| [设计专题](docs/design/) | PCAP 全流量存储、事务链索引、研究课题 |
| [运维指南](docs/operation/) | 部署、监控、故障排查 |
| [开发指南](docs/development/) | 编译、测试、代码规范 |
| [API 参考](docs/API.md) | REST API 完整文档（参数、返回值、示例） |
| [API 参考 (旧)](docs/reference/) | 协议与 Schema 参考 |
| [路线图](docs/roadmap.md) | M0-M5 里程碑规划 |

## License

见 [LICENSE](LICENSE)。
