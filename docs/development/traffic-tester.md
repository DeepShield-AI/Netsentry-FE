# SiteGuard Traffic Tester

多层协议发包测试工具，用于验证 SiteGuard 探针的协议解析能力。支持 **L2 链路层**、**L3 网络层**、**L7 协议层** 和 **应用层** 四个层级的协议模拟。

## 功能

### L2 链路层 (13 种)
- **ARP**: Request / Reply / Gratuitous / Probe / Spoof
- **RARP**: 反向地址解析
- **LLDP**: 链路发现协议
- **STP**: 生成树协议 BPDU
- **802.1Q VLAN**: 单层 / Q-in-Q 双层标记
- **EAPOL**: 802.1X 认证启动
- **Broadcast Storm**: 广播风暴模拟
- **MAC Flood**: CAM 表溢出攻击模拟

### L3 网络层 (30 种)
- **ICMP**: Echo / Unreachable / Redirect / Timestamp
- **ICMPv6**: Echo / Neighbor Solicitation / Router Advertisement
- **IGMP**: Query / Report / Leave
- **IP**: 分片 / 重叠分片 / TTL 扫描 / 源路由
- **DHCP**: Discover / Offer / Request / Ack
- **OSPF / VRRP / GRE / ESP / AH**: 路由与隧道协议

### L7 协议层
- **DNS**: 查询 / 响应 / 多记录类型
- **HTTP**: GET / POST / 各种状态码
- **TLS**: Client Hello / SNI / JA3 指纹
- **QUIC**: Initial 包 / 连接迁移

### 应用层 (22 种)

| 分类 | 协议 | 端口 | 说明 |
|------|------|------|------|
| 邮件 | SMTP, POP3, IMAP | 25, 110, 143 | 协议命令序列模拟 |
| 远程访问 | SSH, Telnet, RDP, VNC | 22, 23, 3389, 5900 | 握手 banner + 载荷 |
| 文件传输 | FTP | 21 | USER/PASS/RETR/QUIT 命令 |
| 数据库 | MySQL, PostgreSQL, Redis, MongoDB | 3306, 5432, 6379, 27017 | 握手包 + 查询模拟 |
| 消息队列 | MQTT, AMQP | 1883, 5672 | CONNECT/PUBLISH 模拟 |
| VoIP | SIP | 5060 | INVITE/REGISTER 模拟 |
| 网络管理 | NTP, SNMP | 123, 161 | UDP 协议 |
| 流媒体 | RTSP, HTTP-Video | 554, 80 | HLS/DASH 模拟 |
| 认证目录 | Kerberos, LDAP | 88, 389 | AS-REQ / Bind 模拟 |

> **TCP 流模式**：所有 TCP 应用层协议采用 SYN → PSH/ACK(data) → FIN/ACK 三包模式，
> 确保通过 agent 流过滤器（`TCPMinPackets=3`）并被 nDPI 正确分类。

## 部署

```bash
# 安装依赖
pip3 install -r requirements.txt

# 启动 (需要 root 权限发送原始帧)
sudo python3 app.py --port 8900 --iface eth0
```

## API

```bash
# 单协议发包
curl -X POST http://localhost:8900/api/generate \
  -H "Content-Type: application/json" \
  -d '{"protocol": "SMTP", "count": 10}'

# L2 全套测试
curl -X POST http://localhost:8900/api/suite/l2

# L3 全套测试
curl -X POST http://localhost:8900/api/suite/l3

# L7 全套测试
curl -X POST http://localhost:8900/api/suite/l7

# 应用层全套测试
curl -X POST http://localhost:8900/api/suite/app

# 批量测试
curl -X POST http://localhost:8900/api/batch \
  -H "Content-Type: application/json" \
  -d '{"tests": [{"protocol": "ARP-Request", "count": 5}, {"protocol": "SMTP", "count": 5}]}'
```

## 验证探针检测

发包后可通过 ClickHouse 查询验证探针是否正确识别协议：

```bash
# 查询最近 5 分钟检测到的应用层协议
clickhouse-client --query "
SELECT dst_port, session_type, app_proto, count() as flows, sum(packet_count) as pkts
FROM siteguard.session_flows
WHERE timestamp >= now() - 300
  AND dst_port IN (25,110,143,21,22,23,3389,5900,3306,5432,6379,27017,1883,5672,5060,123,161,554,88,389,80)
GROUP BY dst_port, session_type, app_proto
ORDER BY dst_port
"
```

也可通过 agent API 查看协议分布：
```bash
curl http://localhost:7080/ndpi/named | python3 -m json.tool
```

## Systemd Service

```ini
[Unit]
Description=SiteGuard Traffic Tester
After=network.target

[Service]
Type=simple
ExecStart=/usr/bin/python3 /opt/traffic-tester/app.py --port 8900 --iface eth0
Restart=always
RestartSec=3

[Install]
WantedBy=multi-user.target
```
