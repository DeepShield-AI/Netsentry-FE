# SiteGuard flowfeat (vendored lzprobe)

> **本目录是 lzprobe（LizProbe）的 vendored 副本**，作为 SiteGuard 的离线流特征
> 抽取器。下文「SiteGuard 集成」为本项目新增；其后保留上游 lzprobe 原始 README。

## SiteGuard 集成

**作用**：对 capture 落盘的全流量 PCAP 段（`/var/lib/siteguard/pcap/cap-w*.pcap`）做
离线流特征抽取，把每连接特征向量（Zeek conn 状态/历史 + 包长/IAT/RTT 分布的分位数/
偏度/峰度 + IAT 的 FFT top-10 + bulk 模式 + TCP 标志统计）写入 ClickHouse `flow_features`
表，并在 dashboard `流特征` 页（`/traffic/flow-features`）定时刷新展示。

**数据流**：
```
capture → cap-w*.pcap（已封口段）
  → agent flowfeat worker（定时全量，见 agent.yaml [flowfeat]）
      └─ 对每个新段：siteguard-flowfeat -i <seg> -j -q -o <work_dir>/out
         └─ 读取 <out>/<stem>/conn.log（每连接一行 JSON）
            └─ 按五元组算 flow_hash（与 capture/.idx 对齐）→ flow_features 表
  → GET /history/flow-features → dashboard 流特征页（自动刷新）
```

**构建**（需要 PcapPlusPlus + libpcap + libfftw3）：
```bash
cd probe/flowfeat
make PCAPPP=/opt/pcapplusplus     # PCAPPP = PcapPlusPlus 安装前缀（include/ 与 lib/）
# 产物：probe/flowfeat/siteguard-flowfeat
```
然后在 `agent.yaml` 的 `flowfeat:` 段设 `enabled: true` 与 `bin_path` 指向该二进制。

**超参数**（`agent.yaml [flowfeat]`，worker 通过环境变量/参数传给二进制）：
- `interval_seconds` — 全量批处理周期
- `max_segments_per_tick` — 每周期处理段数上限（0=全量）
- `udp_timeout_s` — UDP 流空闲超时（经 `SITEGUARD_FF_UDP_TIMEOUT` 传入，作用于 ConnectionTracker）
- `conn_timeout_s` — 连接清理超时（`SITEGUARD_FF_CONN_TIMEOUT`）
- `fft_top_n` — IAT FFT top-N（`SITEGUARD_FF_FFT_TOPN`；**当前抽取器固定为 10**）

**与上游的差异**（vendored 修改）：
- `Makefile`：PcapPlusPlus 路径改为可覆盖的 `PCAPPP` 变量；目标改名 `siteguard-flowfeat`
- `main.cpp`：读取 `SITEGUARD_FF_*` 环境变量；UDP 流超时经 `LoggerManager::setUDPFlowTimeout` 生效
- `LoggerManager`：新增 `setUDPFlowTimeout` 透传到内部 `ConnectionTracker`

特征 JSON 的完整字段见 `docs/CONN_FLOW_FEATURES.md` 与 `src/LoggerManager.cpp` 的
`logConnFlowJSON`；`flow_features` 表结构见 `schema/clickhouse.sql`。

---

# LizProbe - Network Protocol Parser

A comprehensive network packet analysis tool that provides multi-dimensional feature extraction and protocol analysis capabilities.

## Overview

LizProbe is designed to generate multi-dimensional feature vectors for network traffic analysis, supporting custom cross-features. 

## Features

- **Multi-Protocol Support**: TCP, UDP, VXLAN, VLAN, WiFi, GRE, HTTP, DNS, TLS, ARP, ICMP
- **Deep Packet Inspection**: TLS handshake analysis, HTTP header parsing, DNS query analysis
- **Custom Cross-Features**: Protocol behavior + context logic fusion
- **Flexible Output Formats**: JSON and structured log outputs
- **Statistics and Analytics**: Comprehensive packet and protocol statistics

## System Requirements

- **Operating System**: Linux (Ubuntu 20.04+ recommended)
- **Compiler**: GCC 7.0+ with C++17 support
- **Dependencies**: 
  - PcapPlusPlus library
  - libpcap
  - pthread
  - libfftw3

## Installation

### Prerequisites

1. **Install PcapPlusPlus**:
   ```bash
   # Download and install PcapPlusPlus
   wget https://github.com/seladb/PcapPlusPlus/releases/download/v25.05/pcapplusplus-25.05-ubuntu-22.04-gcc-11.4.0-x86_64.tar.gz
   tar -xzf pcapplusplus-25.05-ubuntu-22.04-gcc-11.4.0-x86_64.tar.gz
   sudo mv pcapplusplus-25.05-ubuntu-22.04-gcc-11.4.0-x86_64 /root/Documents/
   ```

2. **Install system dependencies**:
   ```bash
   sudo apt-get update
   sudo apt-get install build-essential libpcap-dev libfftw3-dev
   ```

### Compilation

1. **Clone the repository**:
   ```bash
   git clone <repository-url>
   cd lizprobe
   ```

2. **Build the project**:
   ```bash
   make clean
   make
   ```

3. **Verify installation**:
   ```bash
   ./pcap_parser --help
   ```

## Usage

### Basic Usage

```bash
# Analyze a PCAP file with default settings
./pcap_parser -i dataset/http_test.pcap

# Analyze with verbose output and JSON format
./pcap_parser -i dataset/dns_test.pcap -v -j

# Analyze with custom output directory
./pcap_parser -i input.pcap -o custom_output
```

### Advanced Usage

```bash
# Filter by protocol
./pcap_parser -i input.pcap -p tcp

# Apply BPF filter
./pcap_parser -i input.pcap -f "tcp port 80"

# Limit packet processing
./pcap_parser -i input.pcap -m 1000

# Combine multiple options
./pcap_parser -i input.pcap -p tcp -f "port 443" -m 500 -v -j -s
```

### Command Line Options

| Option | Long Option | Description |
|--------|-------------|-------------|
| `-i` | `--input_file` | Input PCAP file to analyze (required) |
| `-o` | `--output_dir` | Output directory for logs (default: logs) |
| `-f` | `--filter` | BPF filter expression |
| `-p` | `--protocol` | Filter by specific protocol |
| `-m` | `--max_packets` | Maximum number of packets to process |
| `-v` | `--verbose` | Enable verbose output |
| `-q` | `--quiet` | Suppress normal output |
| `-s` | `--statistics` | Show packet statistics |
| `-j` | `--json` | Output results in JSON format |
| `-h` | `--help` | Show help message |
| `-V` | `--version` | Show version information |

### Supported Protocols

- **Transport Layer**: TCP, UDP
- **Network Layer**: IPv4, IPv6, ICMP, ARP
- **Tunneling**: VXLAN, VLAN, GRE
- **Application Layer**: HTTP, DNS, TLS, DHCP, SMTP, FTP, NTP
- **Wireless**: 802.11 (WiFi)

## Examples

### HTTP Traffic Analysis

```bash
# Analyze HTTP traffic with detailed output
./pcap_parser -i dataset/http_test.pcap -v -j -s

# Filter only HTTP traffic
./pcap_parser -i mixed_traffic.pcap -f "tcp port 80" -p tcp
```

### DNS Analysis

```bash
# Analyze DNS queries and responses
./pcap_parser -i dataset/dns_test.pcap -v -j

# Filter DNS traffic
./pcap_parser -i mixed_traffic.pcap -f "udp port 53" -p udp
```

### TLS/SSL Analysis

```bash
# Analyze TLS handshakes and certificates
./pcap_parser -i dataset/ssl_test.pcap -v -j -s

# Filter HTTPS traffic
./pcap_parser -i mixed_traffic.pcap -f "tcp port 443" -p tcp
```

## Project Structure

```
lizprobe/
├── src/                     # Source code
│   ├── utils/              # Utility classes
│   ├── parsers/            # Protocol parsers
│   └── *.cpp               # Core components
├── include/                # Header files
│   ├── utils/              # Utility headers
│   ├── parsers/            # Parser headers
│   └── *.h                 # Core headers
├── dataset/                # Test PCAP files
├── logs/                   # Output directory
├── build/                  # Build artifacts
├── main.cpp                # Main entry point
├── Makefile                # Build configuration
└── README.md               # This file
```