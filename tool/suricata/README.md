# Suricata IDS — NetSentry 集成

Suricata 是一个高性能的网络入侵检测系统 (IDS)，由 OISF 维护。
NetSentry 将 Suricata 作为托管子进程运行，利用其 30,000+ 签名规则集
检测已知恶意软件、漏洞利用和网络攻击。

## 构建

```bash
# 自动下载 + 编译 + 安装到 /opt/suricata
bash build.sh

# 指定版本
SURICATA_VERSION=7.0.8 bash build.sh

# 使用已下载的源码
bash build.sh --skip-download
```

## 配置

在 `config/config.yaml` 中启用：

```yaml
suricata:
  enabled: true
  bin_path: /opt/suricata/bin/suricata
  config_dir: /var/lib/netsentry/suricata
  iface: eth0
  cluster_id: 99
  rule_update_hours: 24
```

## 架构

```
网卡 (eth0)
  │
  ├─ AF_PACKET cluster 42 → NetSentry Capture (Rust)
  │
  └─ AF_PACKET cluster 99 → Suricata (子进程)
                                 │
                             eve.json → Eve Ingestor (Go goroutine)
                                 │
                          model.Alert → ClickHouse alert_logs
```

- Suricata 作为 Agent 管理的子进程运行
- 独立 AF_PACKET socket，与 NetSentry Capture 不冲突
- 告警通过 eve.json 文件实时消费，写入 alert_logs 表
- 规则自动定期更新 (suricata-update)
