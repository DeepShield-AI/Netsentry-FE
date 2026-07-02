# SiteGuard

高性能网络流量探针，实时抓包、协议解析、告警检测、流特征提取，配套本地仪表盘。

## 代码结构

```
SiteGuard/
├── config/
│   └── config.yaml            # 统一配置文件（Single Source of Truth）
│
├── probe/                     # 探针主体
│   ├── capture/               # Rust — AF_PACKET v3 高速抓包，nDPI 协议识别
│   ├── agent/                 # Go  — L7 解析、告警、ClickHouse 入库、REST API、Dashboard 托管
│   │   └── internal/
│   │       ├── anomaly/       #   异常检测（端口扫描、流量基线突增）
│   │       ├── correlate/     #   事务关联（DNS/HTTP 配对、TCP 连接追踪、TLS 握手）
│   │       └── alert/         #   告警引擎（规则告警 + IP/MAC 异常）
│   ├── watchdog/              # Go  — 独立守护进程：进程监控、健康数据写入、自动重启、告警
│   ├── shared/                # Go  — 公共库：统一配置加载、日志（每日轮转）
│   ├── dashboard/             # Vue 3 + Element Plus + ECharts — 本地仪表盘 (agent 内置 /ui/ 路由)
│   └── flowfeat/              # C++ — 离线流特征提取 (PcapPlusPlus + FFTW3)
│
├── tool/                      # 工具集
│   ├── llm/                   #   LLM 智能体工具包 (Go module: tool schemas + API client)
│   ├── nDPI/                  #   nDPI 4.12 — 深度包协议识别库
│   ├── PcapPlusPlus/          #   PcapPlusPlus — C++ 数据包解析库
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
│   ├── architecture/          #   架构设计 (数据流、存储、告警)
│   ├── design/                #   设计专题 (PCAP存储、事务链、研究课题)
│   ├── operation/             #   运维指南
│   ├── development/           #   开发指南
│   ├── reference/             #   API 参考
│   └── roadmap.md             #   路线图 (M0-M5)
│
├── deploy/
│   └── compose/               # Docker Compose 开发依赖栈 (ClickHouse/PG/Redis/Kafka/MinIO)
│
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
git clone <repo-url> SiteGuard && cd SiteGuard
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

### 常用命令

```bash
# 安装参数
sudo bash install.sh --help
sudo bash install.sh --check           # 仅检查环境，不安装
sudo bash install.sh --skip-clickhouse  # 不装 ClickHouse
sudo bash install.sh --skip-ndpi        # 不装 nDPI
sudo bash install.sh --skip-zeek        # 不装 Zeek

# 服务管理
systemctl status siteguard
systemctl restart siteguard
systemctl stop siteguard
journalctl -u siteguard -f              # 实时日志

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
capture:      # AF_PACKET 参数、worker、流表
ipc:          # SHM 目录、ring 容量
pcap:         # 全流量存储开关、目录、段轮转
clickhouse:   # 端点、库名、批量写入、行数保留
agent:        # 内存环大小、告警 TTL
flowfeat:     # 流特征抽取（数值向量 → ML）
zeek:         # 深度协议分析（conn/dns/http/ssl/files → 审计）
watchdog:     # 进程监控、重启策略、系统告警阈值
dashboard:    # 前端构建产物目录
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

| 端点 | 说明 |
|------|------|
| `GET /stats` | 实时流量统计 |
| `GET /recent/dns?n=20` | 最近 DNS 解析 |
| `GET /recent/alerts?n=50` | 最近告警 |
| `GET /ndpi/named` | nDPI 协议分布 |
| `GET /history/flow-features?limit=50` | 流特征历史 |
| `GET /ops/health` | 探针健康快照 |
| `GET /ops/database` | 数据库健康 |
| `GET /ops/storage` | 全流量存储状态 |
| `GET /api/config` | 当前配置 |
| `POST /api/config` | 更新配置 (自动重启) |
| `GET /api/causal/chains` | 因果链分析 |
| `GET /api/alert/rules` | 告警规则管理 |
| `GET /api/pcap/session/:id` | 按 ID 提取 PCAP 会话 |
| `GET /history/hunt` | 多字段过滤会话检索 (支持 IP/端口/协议/应用/分类/进程) |
| `GET /history/flows` | 历史流量查询 (时间范围 + 分页) |
| `GET /history/dns-sessions` | DNS 会话历史 |
| `GET /history/http-sessions` | HTTP 会话历史 |
| `GET /history/tls-sessions` | TLS 会话历史 |
| `GET /history/icmp-sessions` | ICMP 会话历史 |
| `GET /history/alerts` | 告警历史查询 |
| `POST /api/chat` | AI 智能体对话（LLM Function Calling）|
| `GET /ui/` | Dashboard 页面 |

### Watchdog (:7090)

| 端点 | 说明 |
|------|------|
| `GET /status` | 进程存活 + 系统资源 JSON |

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

## 技术栈

| 组件 | 技术 | 说明 |
|------|------|------|
| **capture** | Rust + AF_PACKET v3 + mmap | 零拷贝抓包，多线程 worker |
| **agent** | Go + net/http | L7 解析、告警引擎、REST API |
| **watchdog** | Go | 独立守护进程：进程监控、自动重启、资源采集、健康数据写入 ClickHouse、告警 |
| **dashboard** | Vue 3 + Element Plus + Vite | SPA，agent 内置托管 |
| **flowfeat** | C++ + PcapPlusPlus + FFTW3 | 离线 PCAP 流特征提取 (Zeek-style JSON) |
| **协议识别** | nDPI 4.12 | 300+ 应用层协议，Rust FFI 调用 |
| **深度分析** | Zeek 7.0.3 | 离线 PCAP 段协议分析（conn/dns/http/ssl/files） |
| **因果链分析** | Go | 攻击链路自动关联（横向移动检测） |
| **异常检测** | Go | 端口扫描检测、流量基线突增检测（可解释规则，非黑盒 ML） |
| **事务关联** | Go | DNS/HTTP 请求-响应配对、TCP 连接追踪、TLS 握手时延关联 |
| **ML 推理** | Go + gRPC | 流特征异常检测，在线推理 |
| **进程归因** | Go + /proc | 流量 → 进程 PID/名称自动映射 |
| **存储** | ClickHouse | 列式存储，流量日志 + 流特征 + Zeek 日志 + 告警 |
| **IPC** | POSIX SHM + ring buffer | capture → agent 零拷贝传输 |
| **AI 智能体** | Go + LLM Function Calling | 自然语言安全分析：14 工具三层架构（SQL自由查询/快捷工具/PCAP深度分析）|
| **Uplink** | Go + WAL | 探针 → Server 数据上传，断线重传，配置同步 |

## AI 智能体 (LLM Agent)

内置安全分析智能体，通过 LLM Function Calling 自动调用 **14 个工具函数**（三层架构）：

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

**核心设计**：`query_clickhouse` 让 LLM 直接写 SQL 查 ClickHouse，一个工具覆盖无限查询场景（如按国家分组、时间段统计、多表 JOIN 等），无需为每种需求单独开发工具。

智能体自动选择工具层次和组合，最多 5 轮工具调用后输出 Markdown 格式分析报告。

配置：
```yaml
# config/config.yaml
llm:
  endpoint: http://127.0.0.1:8080/v1
  model: chat/smart/fast
  api_key: ""
```

详见 [AI 智能体文档](docs/architecture/ai-agent.md)。

## Dashboard 取证分析

Dashboard 提供多 Tab 取证分析界面（`/ui/#/traffic/forensics`），参考 Arkime 设计风格：

| Tab | 功能 |
|------|------|
| **统计** | 协议分布、Top IP/端口、流量趋势、告警概览 |
| **SPI 视图** | 单字段值的时间分布柱状图 |
| **SPI 图** | Arkime 风格 per-value sparkline：每个字段值独立一行，显示会话数/字节数 + 时间直方图 |
| **连接** | 力导向图可视化源-目的连接关系，节点按角色着色（源/目的/双向），支持拖拽和缩放 |
| **Hunt** | 多字段过滤会话检索，支持 PCAP 提取 |

SPI 图支持字段选择（应用协议/端口/IP/分类/主机/协议/进程）、Top N 调节、时间范围预设（1h/6h/24h/7d/30d）。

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
| [架构设计](docs/architecture/) | 数据流、存储方案、告警引擎 |
| [设计专题](docs/design/) | PCAP 全流量存储、事务链索引、研究课题 |
| [运维指南](docs/operation/) | 部署、监控、故障排查 |
| [开发指南](docs/development/) | 编译、测试、代码规范 |
| [API 参考](docs/reference/) | REST API、配置项说明 |
| [路线图](docs/roadmap.md) | M0-M5 里程碑规划 |

## License

见 [LICENSE](LICENSE)。
