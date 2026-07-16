# netsentry-agent

**Go 主体进程**，运行在每个探针节点。承担除高速抓包外的所有工作。

> 状态：截至 2026-07-16，已完成 capture/agent 深度优化 Phase 1–5（Phase 6 Agent-Embedded Capture 已评估后移除）+ **IPC 丢包优化**。Agent 热路径采用 **Shared-Nothing per-pump pipeline**、**异步 Flow Snapshot Worker Pool**、**WAL Tiered Store**、**SHM ring 自动恢复**，并兼容消费 Rust capture 发送的 Wire v5 FlowSnapshot。

## 职责（当前已实现）

- 从 Rust `netsentry-capture` 经 SHM IPC 读结构化包/流快照（Wire v1–v5 兼容）
- L7 协议解析（DNS / HTTP / TLS / HTTP2 / QUIC / SSH / Syslog / NetBIOS 元数据等）+ TCP 流重组 + 会话关联；Wire v5 使 `parse_level: 0` 仍可获得 JA3/JA3S/DNS answers/HTTP method/status/TLS cert 等安全字段
- 告警引擎（内存索引 + 限流器）、时间窗异常检测（端口扫描 + 流量基线 spike）、威胁情报匹配
- **因果链分析**：攻击链路自动关联，R1-R8 规则引擎（DNS→连接/TLS→HTTP/重定向/CNAME链/下载→外联/序列分析）（`internal/causal/`）
- **ML 推理**：流特征异常检测，**HTTP/JSON REST client**（`internal/ml/`，`POST /v1/infer` → netsentry-ml FastAPI + ONNX Runtime；nil-safe，默认 `ml.enabled: false`）
- **VPN / 代理检测**：基于 nDPI 分类与端口/行为启发（`internal/vpndetect/`，`/api/vpn/*`）
- **流量统计聚合**：Top talkers / 带宽 / 协议质量（PQ）/ 安全分析（`internal/trafficstats/`，`/traffic/*`）
- **JA3/JA4 TLS 指纹**：TLS Client Hello 指纹提取（`internal/intel/`）
- **Suricata IDS**：托管子进程（独立 AF_PACKET cluster 99），eve.json 告警入库（`internal/suricata/`，`/suricata/status`）
- **Shared-Nothing Pipeline**：每个 SHM pump 拥有独立的 `IsolatedHandler`，本地缓冲 flow 快照后批量 flush，消除跨 pump 的锁竞争
- **异步 Flow Snapshot Worker Pool**：`IsolatedHandler` 将 flow 快照批量移交给独立 worker goroutine（`handlerPool.StartAsync`），避免 `OnFlowSnapshot` 中的 `*model.Flow` 构建与聚合在 pump goroutine 上触发 GC mark-assist 停顿。worker 数量按 `GOMAXPROCS/8`（4–16）配置，channel 深度 1024 批次，满时安全阀回退同步处理
- **Go GC 调优**：`start.sh` 动态设置 `GOGC=400` + `GOMEMLIMIT`（物理内存 40%，下限 4GiB），减少 GC 频率，避免纯自旋 pump 占满核心时触发周期性 GC-assist 停顿 → ring 堆满丢包
- **WAL Tiered Store**：mmap 追加 WAL segment + 异步批量 flush 到 ClickHouse，ClickHouse 不可用时本地降级
- **Uplink 上传**：WAL 断线重传 + 配置同步 + tee store（`internal/uplink/`）
- **SHM ring 自动恢复**：检测到 capture 重启导致的 `write_idx < read_idx` 时，自动同步消费指针，无需重启 agent
- **告警规则持久化**：SQLite rule store（`internal/alert/rule_store.go`）
- **PCAP 段索引**：SQLite manifest store（`internal/manifest/sqlite.go`）
- **NetSentry 网络智能哨兵**：LLM Function Calling（16 工具，三层架构），通过 DeepShield 大模型统一推理，SSE 流式输出，多会话管理，Token 审计计费
- 批量写 ClickHouse（含历史查询 / janitor 清理）；ClickHouse 不可用时降级内存 Noop store
- 全流量 PCAP 取证检索（按会话/IP 提取下载）
- HTTP API + 内置托管探针仪表盘于 `/ui/`（含 80 个 NetVisor 原生页面）

🚧 **尚未实现（M2 目标）**：与 Manager 的 gRPC 心跳/配置同步。

## 编译 & 运行

```bash
go build -o ../../bin/netsentry-agent ./cmd/agent
sudo ../../bin/netsentry-agent --config ../../config/config.yaml \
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

## HTTP API（实际路由，按功能分组）

路由在 `cmd/agent/main.go` 的 `http.NewServeMux()` 上注册（含 `registerZeekHandlers` 等分组）：

```
# 基础 / 实时
/health  /version  /stats  /system-info  /api-docs
/recent/{dns,http,tls,alerts,flows,l2events,dns_transactions,http_transactions,
         http_stats,smtp,ftp,telnet,db,auth,ssh}
/ndpi  /ndpi/named

# 历史查询（ClickHouse；不可用时返回 503 {disabled:true}）
/history/{flows,hunt,flow-features,tls,ssh,alerts,traffic,
          dns_transactions,http_transactions,http_stats,
          l2frames,l2stats,l2timeseries,l2conversations}
/insights/{transactions,overview}  /store/stats

# 流量统计 / 协议质量 (PQ) / 安全分析
/traffic/{top-domains,top-apps,top-connections,online-users,bandwidth,
          bandwidth-by-category,key-protocols,pq-overview,pq-diagnosis,
          pq-sessions,pq-app-latency,pq-retransmission,cert-analysis,
          passive-domains,cross-border,dns-tunnel,ip-profile,domain-profile}
/intel/hits                                        # 情报富化命中（server 端查询，Token 计费）
/api/vpn/{detections,stats}   /api/ip/lookup

# 全流量 PCAP 取证
/pcap/{stats,files,extract,session,sessions,manifest,session-index,
       segment-extract,session-by-id,session-federated}   # 含多机联邦提取

# 威胁分析
/alert/{limiter,rules}   /causal/{chain,patterns,match}   /suricata/status
/zeek/{conn,dns,http,ssl,files,stats}              # Zeek 离线分析结果

# NetSentry 网络智能哨兵（LLM Function Calling, 16 工具）
/api/chat  /api/chat/{history,audit,pricing}

# 配置 / 运维 / DeepShield Uplink
/api/config  /api/config/yaml
/api/uplink/{status,connect,disconnect}
/api/config/sync/{status,trigger}   /api/query      # 配置同步 + 反向拉取
/ops/{health,health/history,database,storage}
/storage/overview  /network/interfaces  /system/check  /system/logs
/debug/{packet-drops,softnet}

# NetVisor 控制器反向代理 + 内置仪表盘 / 文档站
/api/nv/*    # 转发到 NetVisor controller
/ui/         # 内置 Vue 仪表盘（需 --ui-dir）
/site/       # MkDocs 文档站（存在时）
```

## 包结构（`internal/`，均已实现）

```
cmd/agent/        main 入口 + HTTP handlers（config / history / pcap / media / causal / chat / config_sync）
  chat_handlers.go   NetSentry 哨兵工具执行器（16 工具 + SSE 流式输出）
  chat_history.go    多会话历史管理（JSON 持久化）
  chat_audit.go      Token 用量审计 + 定价管理
internal/
  ipc/            与 Rust capture 的 SHM IPC 读取（Ring + PopBatch + 自动恢复）
  parser/         L2-L7 协议解析（含 HTTP2、QUIC）
  reassembly/     TCP 流重组
  correlate/      请求/响应会话关联
  pipeline/       捕获→解析→入库 主流水线（bounded chan + worker pool + IsolatedHandler 本地缓冲 + 异步 flow snapshot worker pool）
  alert/          告警引擎 + 限流 + rule_store (SQLite 持久化)
  anomaly/        时间窗异常检测（端口扫描探测 + 流量基线 spike）
  intel/          威胁情报匹配 + JA3/JA4 TLS 指纹 + nDPI 协议名映射
  feature/        流特征提取（与 flowfeat 配合）
  causal/         因果链分析（linker + pattern + query + helpers）
  vpndetect/      VPN / 代理隧道检测（/api/vpn/*）
  trafficstats/   流量统计聚合（Top talkers / 带宽 / PQ 协议质量 / 安全分析）
  suricata/       Suricata IDS 托管子进程（eve.json 入库 + 规则更新）
  ml/             ML 推理 client + worker（**HTTP/JSON REST**，POST /v1/infer）
  manifest/       PCAP 段索引 manifest（SQLite store + scanner）
  pcapfederation/ 多机 PCAP 联邦提取（协调节点扇出到对等探针）
  store/          ClickHouse 写入 / 批量 / 查询 / 历史 / janitor（+ Noop 降级 + WAL Tiered Store）
  uplink/         探针 → DeepShield 大模型（WAL + tee store + config sync + heartbeat + pull query）
  zeek/           Zeek 批处理调度 + JSON 日志解析 + ClickHouse 入库
  cache/          内存环形缓冲（recent/* 数据源）
  api/            HTTP/对外接口辅助
  manager/        与 Manager 通信占位（🚧 M2，gRPC）
pkg/
  model/          公共数据类型
  bytesize/       字节大小解析

tool/llm/           独立 Go 模块：16 个工具的 OpenAI Function Calling Schema + LLM API 类型 + Call()
```

## 性能（Hot Path 优化后）

Agent 热路径已全面优化，消除了 gopacket 和所有中间分配：

| 操作 | 单次耗时 | 分配 |
|------|---------|------|
| IsHTTPData 前置检查 | 1.3 ns | 0 |
| L4PayloadTCP（合并 flags+payload） | 2.8 ns | 0 |
| L4Payload（UDP） | 3.1 ns | 0 |
| fastIPv4 字符串转换 | ~40 ns | 1 |
| formatMAC | ~30 ns | 1 |
| ParseHTTPPayload (GET) | 314 ns | 6 |
| ParseHTTPPayload (Response) | 212 ns | 2 |
| ParseDNSPayload | 274 ns | 3 |
| portStr | ~10 ns | 1 |

### 单核吐量估算

| 场景 | 单核 | 5 pump 并行 |
|------|------|------------|
| 纯转发流量（不命中解析器） | ~150 Mpps | ~50-70 Mpps |
| 混合流量（典型分布） | ~12 Mpps | ~25-40 Mpps |
| 全部命中 DNS/HTTP（最差） | ~2.5 Mpps | ~10-12 Mpps |

换算线速（典型 300B 均包）：**25-40 Mpps ≈ 60-96 Gbps**。

> Phase 1 Shared-Nothing 后，flow 路径的跨核原子/锁争抢从每 flow 一次降到每 256 flow 一次；计数器批量刷新进一步把跨核 atomic 降到 1/4096。

### 关键优化技术

- **零分配包解析**：手写字节级 L4/L7 parser 替代 gopacket + bufio
- **Shared-Nothing per-pump handler**：`IsolatedHandler` 为每个 SHM ring pump 提供独立实例，本地缓冲 flow 快照，256 个或 2 ms 批量 flush，消除 `connMaxMu`、`cache ring`、`trafficStats` 等锁竞争
- **异步 Flow Snapshot Worker Pool**：pump 将 flow 快照批量移交给独立 worker goroutine（`handlerPool.StartAsync`），`OnFlowSnapshot` 中的 `*model.Flow` 构建与聚合在 worker 上执行，pump 不因 GC mark-assist 停顿而停止排空 ring。worker 数量按 `GOMAXPROCS/8`（4–16）配置，channel 深度 1024 批次
- **Go GC 调优**：`GOGC=400` 放宽 GC 阈值至 4×；`GOMEMLIMIT` 按物理内存 40% 动态计算（下限 4GiB），SHM ring 为 off-heap mmap 不计入。避免纯自旋 pump 占满核心时触发周期性 GC-assist 停顿 → ring 堆满丢包
- **计数器批量刷新**：每 pump 本地累加、每 4096 包刷一次 atomic（降 4096× 跨核争抢）
- **惰性时间戳**：仅在 L2/L7 路径触发时计算 time.Unix
- **HTTP 前置检查**：IsHTTPData (1.3ns) 在 ipFromBytes (80ns) 之前拦截非 HTTP
- **合并 TCP header walk**：L4PayloadTCP 一次遍历同时返回 flags+payload
- **自定义格式化**：fastIPv4、formatMAC、portStr 替代 fmt.Sprintf
- **sync.Map load-first**：nDPI 计数器避免每次分配
- **DNS Msg 池化**：sync.Pool 复用 dns.Msg 对象
- **MAZU 已移除**：消除了每包 mutex + 6× make([]byte) 开销

## 路线图

参见 [路线图](../roadmap.md)、[整体架构](overview.md)。
