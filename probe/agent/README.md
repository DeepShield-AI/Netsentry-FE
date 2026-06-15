# siteguard-agent

**Go 主体进程**，运行在每个探针节点。承担除高速抓包外的所有工作。

## 职责（当前已实现）

- 从 Rust `siteguard-capture` 经 SHM IPC 读结构化包/流快照
- L7 协议解析（DNS / HTTP / TLS 元数据等）+ TCP 流重组 + 会话关联
- 告警引擎（内存索引 + 限流器）、时间窗异常检测、威胁情报匹配
- 批量写 ClickHouse（含历史查询 / janitor 清理）；ClickHouse 不可用时降级内存 Noop store
- 全流量 PCAP 取证检索（按会话/IP 提取下载）
- HTTP API + 内置托管探针仪表盘于 `/ui/`

🚧 **尚未实现（M2 目标）**：进程归属（/proc 或 eBPF）、与 Manager 的 gRPC 心跳/配置同步、调用 probe/ml 推理。

## 编译 & 运行

```bash
go build -o ../../bin/siteguard-agent ./cmd/agent
sudo ../../bin/siteguard-agent --config ../../config/config.yaml \
    --listen :7080 --ui-dir ../dashboard/dist   # 加 --ui-dir 才会托管 /ui/
```

测试：
```bash
curl http://localhost:7080/health
curl http://localhost:7080/stats
```

> 通常不直接跑，用仓库根 `sudo bash start.sh` 一起拉起 capture + agent + watchdog + dashboard。

## 配置

读取统一配置文件 `config/config.yaml`（自动识别格式，亦兼容旧 agent.yaml）。
所有参数均从配置文件加载，CLI flag 可覆盖运行期参数。

## HTTP API（节选）

```
/health /version /stats
/recent/{dns,http,icmp,tls,alerts,flows,l2events,dns_transactions,http_transactions}
/history/{dns,http,tls,icmp,alerts,flows,hunt,dns_transactions,http_transactions,l2*}
/insights/transactions  /store/stats  /ndpi  /ndpi/named  /alert/limiter
/pcap/{stats,files,extract,session,sessions}      # 全流量取证
/zeek/{conn,dns,http,ssl,files,stats}             # Zeek 协议分析结果查询
/ops/{health,database,storage}                    # 运维管理（探针健康/数据库/存储）
/api/config                                       # 配置读取 / 下发
/ui/                                              # 内置仪表盘（需 --ui-dir）
```

## 包结构（`internal/`，均已实现）

```
cmd/agent/        main 入口 + HTTP handlers（config / history / pcap / media）
internal/
  ipc/            与 Rust capture 的 SHM IPC 读取
  parser/         L2-L7 协议解析
  reassembly/     TCP 流重组
  correlate/      请求/响应会话关联
  pipeline/       捕获→解析→入库 主流水线（bounded chan + worker pool）
  alert/          告警引擎 + 限流
  anomaly/        时间窗异常检测（MAZU 派生）
  intel/          威胁情报匹配
  store/          ClickHouse 写入 / 批量 / 查询 / 历史 / janitor（+ Noop 降级）
  zeek/           Zeek 批处理调度 + JSON 日志解析 + ClickHouse 入库
  cache/          内存环形缓冲（recent/* 数据源）
  api/            HTTP/对外接口辅助
  manager/        与 Manager 通信占位（🚧 M2）
  ml/             ML 推理 client 占位（🚧 M2）
pkg/
  model/          公共数据类型
  bytesize/       字节大小解析
```

## 路线图

参见仓库根 `../../docs/ROADMAP.md`、`../../docs/ARCHITECTURE.md`。
