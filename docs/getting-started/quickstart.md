# 快速开始

本指南带你在 5 分钟内完成 NetSentry 的首次部署和基本验证。

## 前提条件

- Linux 主机（物理机 / 虚拟机 / 云主机）
- 至少一块可以接收流量的网卡（镜像口或正常接口）
- root 权限

## 一键部署

```bash
git clone <repo-url> NetSentry && cd NetSentry
sudo bash install.sh --yes
```

!!! tip "国内服务器"
    添加 `--cn` 参数自动使用国内镜像加速安装。

## 访问仪表盘

安装完成后，浏览器打开：

```
http://<服务器IP>:7080/ui/
```

## 基本验证

### 查看实时流量

仪表盘首页会自动显示当前网络流量概览：

- **实时连接数**
- **协议分布**（HTTP / TLS / DNS / ...）
- **告警状态**

### API 快速体验

```bash
# 探针健康状态
curl -s http://127.0.0.1:7080/stats | jq .

# 最近 DNS 查询
curl -s http://127.0.0.1:7080/recent/dns?n=10 | jq .

# 最近 HTTP 请求
curl -s http://127.0.0.1:7080/recent/http?n=10 | jq .

# 告警列表
curl -s http://127.0.0.1:7080/recent/alerts?n=10 | jq .

# 全流量存储状态
curl -s http://127.0.0.1:7080/pcap/stats | jq .
```

### PCAP 取证搜索

```bash
# 按 IP 提取流量（下载 .pcap）
curl -o traffic.pcap "http://127.0.0.1:7080/pcap/extract?ip=10.0.0.5&since=1h"

# 按会话提取
curl -o session.pcap "http://127.0.0.1:7080/pcap/session?src_ip=10.0.0.5&dst_ip=8.8.8.8&proto=UDP&src_port=12345&dst_port=53"
```

## 下一步

- [架构概览](../architecture/overview.md) — 了解各组件如何协同
- [存储设计](../architecture/storage.md) — 全流量存储 + nDPI 元数据
- [运维手册](../operation/index.md) — Watchdog 自动监控
