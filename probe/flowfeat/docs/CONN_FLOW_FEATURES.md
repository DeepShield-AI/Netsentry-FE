# 流特征统计功能说明

## 概述

本项目已成功实现了基于Zeek conn.log格式的流特征统计功能。该功能能够跟踪网络连接的状态、历史和行为特征，并输出符合Zeek conn.log格式的JSON数据。

## 功能特性

### 1. 连接状态跟踪 (conn_state)

支持以下连接状态：

- **S0**: 连接尝试，无响应
- **S1**: 连接已建立，未终止
- **SF**: 正常建立和终止
- **REJ**: 连接尝试被拒绝
- **S2**: 连接已建立，发起方尝试关闭
- **S3**: 连接已建立，响应方尝试关闭
- **RSTO**: 连接已建立，发起方中止
- **RSTR**: 响应方发送RST
- **RSTOS0**: 发起方发送SYN后发送RST
- **RSTRH**: 响应方发送SYN-ACK后发送RST
- **SH**: 发起方发送SYN后发送FIN
- **SHR**: 响应方发送SYN-ACK后发送FIN
- **OTH**: 未看到SYN，仅中流流量

### 2. 连接历史跟踪 (history)

记录连接的状态历史，使用以下字母：

- **s**: SYN（无ACK位）
- **h**: SYN+ACK（握手）
- **a**: 纯ACK
- **d**: 带有效载荷的数据包
- **f**: 带FIN位的数据包
- **r**: 带RST位的数据包
- **c**: 校验和错误的数据包
- **g**: 内容间隙
- **t**: 重传有效载荷的数据包
- **w**: 零窗口通告的数据包
- **i**: 不一致的数据包
- **q**: 多标志数据包
- **^**: 连接方向被Zeek启发式翻转
- **x**: 连接分析部分（如超出限制）

大写字母表示来自发起方，小写字母表示来自响应方。

### 3. 流统计信息

- **ts**: 时间戳
- **uid**: 唯一连接ID
- **id.orig_h**: 源IP地址
- **id.orig_p**: 源端口
- **id.resp_h**: 目标IP地址
- **id.resp_p**: 目标端口
- **proto**: 协议类型
- **service**: 服务类型（自动检测）
- **duration**: 连接持续时间
- **orig_bytes**: 源字节数
- **resp_bytes**: 响应字节数
- **missed_bytes**: 丢失字节数
- **orig_pkts**: 源数据包数
- **orig_ip_bytes**: 源IP字节数
- **resp_pkts**: 响应数据包数
- **resp_ip_bytes**: 响应IP字节数
- **ip_proto**: IP协议号

## 使用方法

### 基本用法

```bash
# 分析pcap文件并生成流特征统计
./pcap_parser -i dataset/http_test.pcap -j -o output_dir
```

### 输出文件

流特征统计结果保存在 `output_dir/[protocol]/conn.log` 文件中，格式为JSON。

### 示例输出

```json
{
  "ts": 1756285566.180225,
  "uid": "C00000000IhXbNf0DRf",
  "id.orig_h": "192.168.1.100",
  "id.orig_p": 12345,
  "id.resp_h": "192.168.1.10",
  "id.resp_p": 80,
  "proto": "TCP",
  "service": "http",
  "duration": 0.800000,
  "orig_bytes": 0,
  "resp_bytes": 0,
  "conn_state": "S1",
  "missed_bytes": 0,
  "history": "ShAa",
  "orig_pkts": 3,
  "orig_ip_bytes": 162,
  "resp_pkts": 3,
  "resp_ip_bytes": 162,
  "ip_proto": 6
}
```

## 技术实现

### 核心组件

1. **ConnectionTracker**: 连接跟踪器，负责维护连接状态和统计信息
2. **LoggerManager**: 日志管理器，负责输出流特征数据
3. **PacketDispatcher**: 数据包分发器，集成流特征统计功能

### 文件结构

- `include/ConnectionTracker.h`: 连接跟踪器头文件
- `src/ConnectionTracker.cpp`: 连接跟踪器实现
- `include/LoggerManager.h`: 日志管理器头文件（已更新）
- `src/LoggerManager.cpp`: 日志管理器实现（已更新）
- `src/PacketDispatcher.cpp`: 数据包分发器（已更新）
- `main.cpp`: 主程序（已更新）

## 支持的协议

- TCP
- UDP  
- ICMP

## 服务类型自动检测

系统会自动检测以下服务类型：

- HTTP (端口80)
- HTTPS/SSL (端口443)
- SSH (端口22)
- FTP (端口21)
- SMTP (端口25)
- DNS (端口53)
- DHCP (端口67/68)
- NTP (端口123)
- SNMP (端口161/162)
- Telnet (端口23)
- RDP (端口3389)
- IMAP (端口143)
- POP3 (端口110)
- IMAPS (端口993)
- POP3S (端口995)

## 注意事项

1. 流特征统计仅对TCP、UDP和ICMP协议生效
2. 连接ID使用随机生成，确保唯一性
3. 时间戳使用微秒精度
4. 连接历史记录遵循Zeek的规范
5. 服务类型检测基于目标端口号

## 扩展性

该实现具有良好的扩展性，可以轻松添加：
- 新的连接状态类型
- 新的历史记录标志
- 新的服务类型检测
- 新的协议支持
