# SiteGuard

高性能网络流量探针，实时抓包、协议解析、告警检测、流特征提取，配套本地仪表盘。

## 代码结构

```
SiteGuard/
├── probe/                     # 探针主体
│   ├── capture/               # Rust — AF_PACKET v3 高速抓包，nDPI 协议识别
│   ├── agent/                 # Go  — L7 解析、告警、ClickHouse 入库、REST API、Dashboard 托管
│   ├── watchdog/              # Go  — 独立守护进程：监控进程存活、自动重启、系统资源采集、告警
│   ├── dashboard/             # Vue 3 + Element Plus — 本地仪表盘 (agent 内置 /ui/ 路由)
│   └── flowfeat/              # C++ — 离线流特征提取 (PcapPlusPlus + FFTW3)
│
├── third_party/               # 预置第三方源码 (离线编译，无需联网)
│   ├── nDPI/                  #   nDPI 4.12 — 深度包协议识别库
│   └── PcapPlusPlus/          #   PcapPlusPlus — C++ 数据包解析库
│
├── schema/                    # 数据库 DDL
│   ├── clickhouse.sql         #   ClickHouse 表结构
│   └── postgres.sql           #   PostgreSQL 表结构 (预留)
│
├── tools/
│   └── traffic-tester/        # Python — L2/L3 协议发包测试工具 (Flask + Scapy)
│
├── deploy/
│   └── compose/               # Docker Compose 开发依赖栈 (ClickHouse/PG/Redis/Kafka/MinIO)
│
├── install.sh                 # 一键安装：依赖下载 + 编译 + systemd 部署
├── start.sh                   # 启动脚本：读配置 → 编译 → 启动 capture + agent + watchdog
├── go.work                    # Go workspace (agent + watchdog)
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
| 5 | nDPI 4.12 (从 `third_party/nDPI` 编译) |
| 6 | ClickHouse (可选，`--skip-clickhouse` 跳过) |
| 7 | PcapPlusPlus (从 `third_party/PcapPlusPlus` 编译) |
| 8 | 编译 capture + agent + flowfeat + dashboard |
| 9 | 创建 systemd 服务并启动 |

完成后访问 **http://\<IP\>:7080/ui/**

### 常用命令

```bash
# 安装参数
sudo bash install.sh --help
sudo bash install.sh --check           # 仅检查环境，不安装
sudo bash install.sh --skip-clickhouse  # 不装 ClickHouse
sudo bash install.sh --skip-ndpi        # 不装 nDPI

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

| 文件 | 说明 |
|------|------|
| `probe/capture/configs/capture.toml` | 抓包参数：网卡、SHM、采样率、存储 |
| `probe/agent/configs/agent.yaml` | Agent 参数：监听地址、ClickHouse DSN、告警规则、流特征开关 |
| `probe/watchdog/configs/watchdog.yaml` | Watchdog：监控进程列表、重启策略、告警 webhook、ClickHouse 持久化 |

通过 Dashboard 修改配置后会自动重启。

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
| `GET /ui/` | Dashboard 页面 |

### Watchdog (:7090)

| 端点 | 说明 |
|------|------|
| `GET /status` | 进程存活 + 系统资源 JSON |

## 测试工具

### Traffic Tester

L2/L3 协议发包工具，用于验证探针协议解析能力。

```bash
cd tools/traffic-tester
pip3 install -r requirements.txt
sudo python3 app.py --port 8900 --iface eth0
```

支持 13 种 L2 协议（ARP/LLDP/STP/VLAN/EAPOL/广播风暴/MAC Flood 等）和 30 种 L3 协议（ICMP/ICMPv6/IGMP/IP 分片/DHCP 等）。

提供 Web UI 和 REST API：

```bash
curl -X POST http://localhost:8900/api/generate -H "Content-Type: application/json" \
  -d '{"protocol": "ARP-Request", "count": 10}'
curl -X POST http://localhost:8900/api/suite/l2    # L2 全套测试
curl -X POST http://localhost:8900/api/suite/l3    # L3 全套测试
```

## 技术栈

| 组件 | 技术 | 说明 |
|------|------|------|
| **capture** | Rust + AF_PACKET v3 + mmap | 零拷贝抓包，多线程 worker |
| **agent** | Go + net/http | L7 解析、告警引擎、REST API |
| **watchdog** | Go | 独立守护进程：进程监控、自动重启、资源采集、告警 |
| **dashboard** | Vue 3 + Element Plus + Vite | SPA，agent 内置托管 |
| **flowfeat** | C++ + PcapPlusPlus + FFTW3 | 离线 PCAP 流特征提取 (Zeek-style JSON) |
| **协议识别** | nDPI 4.12 | 300+ 应用层协议，Rust FFI 调用 |
| **存储** | ClickHouse | 列式存储，流量日志 + 流特征 + 告警 |
| **IPC** | POSIX SHM + ring buffer | capture → agent 零拷贝传输 |

## License

见 [LICENSE](LICENSE)。
