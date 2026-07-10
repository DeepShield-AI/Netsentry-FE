# NetSentry — 安装指南

一键将 NetSentry 部署到全新 Linux 主机，自动安装全部依赖、编译、部署为 systemd 服务。

## 一键安装

```bash
git clone <repo-url> NetSentry && cd NetSentry
sudo bash install.sh --yes
```

国内服务器：

```bash
sudo bash install.sh --yes --cn     # 自动使用国内镜像 (Go/Rust/npm)
```

完成后访问 **http://\<IP\>:7080/ui/**

## 安装选项

```bash
sudo bash install.sh [--yes] [--cn] [--check] [--skip-ndpi] [--skip-zeek] [--skip-suricata] [--skip-clickhouse]
```

| 参数 | 说明 |
|------|------|
| `--yes`, `-y` | 免交互，自动确认所有提示 |
| `--cn` | 强制使用国内镜像 (不指定时自动探测网络) |
| `--check` | 仅检测已安装工具链，不执行安装 |
| `--skip-ndpi` | 不编译 nDPI，capture 退化为端口号识别 |
| `--skip-zeek` | 不编译 Zeek，离线协议分析功能禁用 |
| `--skip-suricata` | 不编译 Suricata，IDS 签名检测功能禁用 |
| `--skip-clickhouse` | 不安装 ClickHouse，agent 使用内存存储 (重启后数据丢失) |

脚本幂等，可重复运行。日志输出到 `.install-logs/` 目录。

## 安装内容

| 组件 | 版本 | 安装位置 | 用途 |
|------|------|----------|------|
| 构建工具 | gcc/make/cmake/pkg-config/autotools | 系统包管理器 | 编译依赖 |
| libpcap-dev | 系统默认 | 系统包管理器 | 抓包库 |
| FFTW3 | 系统默认 | 系统包管理器 | 流特征 FFT |
| Go | ≥ 1.24.1 | `/usr/local/go` | 编译 agent + watchdog |
| Rust | stable | `~/.cargo` | 编译 capture |
| Node.js | ≥ 18 LTS | 系统路径 | 编译 dashboard |
| nDPI | 4.12 (本地源码) | `/usr/local` | 协议识别，从 `tool/nDPI` 编译 |
| PcapPlusPlus | latest (本地源码) | `/usr/local` | 流特征提取，从 `tool/PcapPlusPlus` 编译 |
| Zeek | 7.0.3 (本地完整源码) | `/opt/zeek` | 深度协议分析，从 `tool/zeek/src` 离线编译（约10-30分钟） |
| Suricata | 7.0.8 (本地完整源码) | `/opt/suricata` | 实时 IDS 签名检测，从 `tool/suricata/src` 离线编译（约10-30分钟） |
| ClickHouse | stable (可选) | systemd 服务 | 持久化存储 |

### 支持的发行版

- **Ubuntu** 20.04 / 22.04 / **24.04** ✅ (已实测)
- **Debian** 11+ (bullseye / bookworm)
- **CentOS Stream** 9 / RHEL 9 / Rocky 9 / Alibaba Cloud Linux 3
- **Arch Linux** (ClickHouse 需手动安装)

> ℹ️ 最近一次完整测试：Ubuntu 24.04 LTS (2C/8G 云服务器)，全步骤一次性通过。

## 安装步骤说明

`install.sh` 按顺序执行以下步骤：

1. **检测 OS** — 自动选择 `apt` / `dnf` / `pacman`
2. **安装系统依赖** — build-essential, libpcap-dev, cmake, libfftw3-dev 等
3. **安装 Go** — 从 go.dev (国内: golang.google.cn) 下载安装
4. **安装 Rust** — rustup 非交互安装 (国内: rsproxy.cn + TUNA crate 镜像)
5. **安装 Node.js** — NodeSource 安装 (国内: npmmirror.com 注册表)
6. **编译 nDPI 4.12** — 从 `tool/nDPI` 本地源码编译安装到 `/usr/local`
7. **安装 ClickHouse** — 可选，官方仓库安装 + 自动建表
8. **编译 PcapPlusPlus** — 从 `tool/PcapPlusPlus` 本地源码编译
9. **编译 Zeek 7.0.3** — 从 `tool/zeek/src` 完整源码离线编译到 `/opt/zeek`（约10-30分钟）
10. **编译 Suricata 7.0.8** — 从 `tool/suricata/src` 完整源码离线编译到 `/opt/suricata`（约10-30分钟）
11. **编译部署** — capture + agent + watchdog + flowfeat + dashboard → systemd 服务

## 服务管理

安装完成后 NetSentry 以 systemd 服务运行，开机自启。

```bash
systemctl status netsentry       # 查看状态
systemctl restart netsentry      # 重启
systemctl stop netsentry         # 停止
journalctl -u netsentry -f       # 实时日志
```

手动前台启动 (开发调试)：

```bash
sudo bash start.sh
sudo bash start.sh --iface eth0        # 指定网卡
sudo bash start.sh --listen :8080      # 指定端口
sudo bash start.sh --no-clickhouse     # 不连 ClickHouse
```

## 配置文件

| 文件 | 说明 |
|------|------|
| `config/config.yaml` | **统一配置文件**（Single Source of Truth）：网卡、IPC、ClickHouse、Agent、Watchdog、FlowFeat 等全部参数 |

通过 Dashboard 页面修改配置后会自动重启生效。

## 验证安装

```bash
# 服务状态
systemctl is-active netsentry

# API 测试
curl -s http://127.0.0.1:7080/stats | jq .
curl -s http://127.0.0.1:7080/recent/dns?n=5 | jq .
curl -s http://127.0.0.1:7080/ops/health | jq .
curl -s http://127.0.0.1:7080/suricata/status | jq .

# Watchdog 状态
curl -s http://127.0.0.1:7090/status | jq .

# 编译产物
ls -lh probe/capture/target/release/netsentry-capture \
       bin/netsentry-agent \
       bin/netsentry-watchdog \
       probe/flowfeat/netsentry-flowfeat \
       probe/dashboard/dist/index.html
```

## 卸载

```bash
# 停止并禁用服务
sudo systemctl stop netsentry
sudo systemctl disable netsentry
sudo rm /etc/systemd/system/netsentry.service

# 清除编译产物
sudo rm -rf bin probe/capture/target probe/watchdog/watchdog probe/dashboard/{dist,node_modules}

# 清除 ClickHouse (可选)
sudo systemctl stop clickhouse-server
sudo apt-get purge -y clickhouse-server clickhouse-common-static

# 清除工具链 (可选)
sudo rm -rf /usr/local/go /usr/local/src/nDPI /usr/local/src/PcapPlusPlus
rustup self uninstall
```

## 常见问题

### Zeek 编译太慢 / 内存不足

Zeek 编译需要约 2GB 内存和 10-30 分钟时间。如果机器资源不足，可跳过：

```bash
sudo bash install.sh --yes --skip-zeek
```

Zeek 只影响离线 PCAP 深度协议分析功能，其他组件正常工作。

### `cargo build` 报 `package 'libndpi' not found`

```bash
sudo ldconfig
pkg-config --modversion libndpi     # 应输出 4.12
# 若仍找不到：
export PKG_CONFIG_PATH=/usr/local/lib/pkgconfig:$PKG_CONFIG_PATH
```

### 权限不足：`permission denied (raw socket)`

需要 root 运行，或手动授权：

```bash
sudo setcap cap_net_raw,cap_net_admin+eip probe/capture/target/release/netsentry-capture
```

### 云服务器无法访问 Dashboard

需要在云厂商安全组中放行 TCP 7080 端口。或使用 SSH 端口转发：

```bash
ssh -L 7080:127.0.0.1:7080 root@<公网IP>
# 本地浏览器打开 http://127.0.0.1:7080/ui/
```

### Go 版本不符：`go.work requires go >= 1.24.1`

```bash
hash -r
export PATH=/usr/local/go/bin:$PATH
go version      # 应为 go1.24.1+
```

### 安装日志查看

每个步骤的详细日志在 `.install-logs/` 目录下：

```bash
ls .install-logs/
# 02-apt-install.log  05-node-install.log  07-ch-update.log
# 06-ndpi-build.log   08-pcappp-build.log  09-zeek-build.log  10-suricata-build.log
# build-dashboard.log ...
```
