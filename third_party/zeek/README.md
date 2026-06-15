# Zeek — 源码构建

SiteGuard 集成 Zeek 作为**离线 PCAP 深度协议分析引擎**，与 flowfeat 互补：

- **flowfeat**：提取数值特征向量（统计 + 频域）→ 喂 ML 模型
- **Zeek**：提取结构化协议日志（conn/dns/http/ssl/files/...）→ 可读审计 + 威胁情报关联

## 源码位置

```
third_party/zeek/
├── src/                  # Zeek 7.0 源码（git clone --recursive）
├── scripts/              # SiteGuard 自定义 Zeek 策略脚本
│   └── local.zeek
├── build.sh              # 编译脚本（./build.sh → /opt/zeek/）
└── README.md
```

`src/` 目录包含 Zeek 7.0.3 完整源码（已预置，无需联网）。
仓库内保留源码，`install.sh` 和 `build.sh` 均从此目录离线编译。
`.gitignore` 仅忽略 `src/build/` 编译产物。

## 编译依赖

- CMake >= 3.15
- GCC >= 9 / Clang >= 11
- SWIG >= 4.0
- Bison >= 3.3, Flex
- libpcap-dev, libssl-dev, zlib1g-dev
- Python >= 3.8

## 手动构建

```bash
cd third_party/zeek
bash build.sh            # 下载源码（如无）+ configure + make + install
```

或已有源码时：

```bash
cd src
./configure --prefix=/opt/zeek --disable-broker-tests --disable-auxtools
make -j$(nproc)
sudo make install
```

安装后 Zeek 位于 `/opt/zeek/bin/zeek`。

## SiteGuard 中的使用模式

Zeek 以 **offline batch mode** 运行：
1. capture 进程写出 PCAP 段文件（每 `segment_seconds` 封存一个）
2. agent 定期调度 `zeek -r <segment.pcap>` 处理封存的段
3. Zeek 输出 JSON 日志（conn.log / dns.log / http.log / ssl.log / files.log）
4. agent 读取 JSON 日志并写入 ClickHouse zeek_* 表
5. Dashboard 展示 Zeek 分析结果

```
PCAP segment → zeek -r → JSON logs → agent ingest → ClickHouse → Dashboard
```

## 配置

所有 Zeek 相关参数在 `config/config.yaml` 的 `zeek:` section：

```yaml
zeek:
  enabled: true
  bin_path: "/opt/zeek/bin/zeek"
  scripts_dir: "/root/SiteGuard/third_party/zeek/scripts"
  interval_seconds: 300
  work_dir: "/var/lib/siteguard/zeek"
  log_format: "json"
  max_segments_per_tick: 5
```

## 与 flowfeat 协同

两者并行处理同一批封存 PCAP 段：

| 引擎 | 输出 | 用途 |
|------|------|------|
| **flowfeat** | 数值特征向量（200+ 维） | ML 模型输入（加密流量分类、异常检测） |
| **Zeek** | 结构化协议日志（conn/dns/http/ssl/files） | 安全审计、威胁情报关联、合规取证 |

两者输出均写入 ClickHouse，Dashboard 统一展示。
