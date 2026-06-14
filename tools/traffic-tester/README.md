# SiteGuard Traffic Tester

L2/L3 协议发包测试工具，用于验证 SiteGuard 探针的协议解析能力。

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

### L3 网络层 (14 种)
- **ICMP**: Echo / Unreachable / Redirect / Timestamp
- **ICMPv6**: Echo / Neighbor Solicitation
- **IGMP**: Query / Report / Leave
- **IP**: 分片 / 重叠分片 / TTL 扫描 / 源路由
- **DHCP**: Discover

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
  -d '{"protocol": "ARP-Request", "count": 10}'

# L2 全套测试
curl -X POST http://localhost:8900/api/suite/l2

# L3 全套测试
curl -X POST http://localhost:8900/api/suite/l3

# 批量测试
curl -X POST http://localhost:8900/api/batch \
  -H "Content-Type: application/json" \
  -d '{"tests": [{"protocol": "ARP-Request", "count": 5}, {"protocol": "LLDP", "count": 5}]}'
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
