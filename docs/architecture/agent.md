# netsentry-agent

**Go 主体进程**，运行在每个探针节点。承担除高速抓包外的所有工作。

> 状态：截至 2026-07-08，已完成 capture/agent 深度优化 Phase 1–6。Agent 热路径采用 **Shared-Nothing per-pump pipeline**、**WAL Tiered Store**、**SHM ring 自动恢复**，并兼容消费 Rust capture 发送的 Wire v5 FlowSnapshot。

## 职责（当前已实现）

- 从 Rust `netsentry-capture` 经 SHM IPC 读结构化包/流快照（Wire v1–v5 兼容）
- L7 协议解析（DNS / HTTP / TLS / HTTP2 / QUIC 元数据等）+ TCP 流重组 + 会话关联；Wire v5 使 `parse_level: 0` 仍可获得 JA3/JA3S/DNS answers/HTTP method/status/TLS cert 等安全字段
- 告警引擎（内存索引 + 限流器）、时间窗异常检测（端口扫描 + 流量基线 spike）、威胁情报匹配
- **因果链分析**：攻击链路自动关联，横向移动检测（`internal/causal/`）
- **ML 推理**：流特征异常检测，gRPC client（`internal/ml/`）
- **进程归因**：流量 → 进程 PID/名称映射，/proc baseline（`internal/procattr/`）
- **JA3/JA4 TLS 指纹**：TLS Client Hello 指纹提取（`internal/intel/ja3/`）
- **Shared-Nothing Pipeline**：每个 SHM pump 拥有独立的 `IsolatedHandler`，本地缓冲 flow 快照后批量 flush，消除跨 pump 的锁竞争
- **WAL Tiered Store**：mmap 追加 WAL segment + 异步批量 flush 到 ClickHouse，ClickHouse 不可用时本地降级
- **Uplink 上传**：WAL 断线重传 + 配置同步 + tee store（`internal/uplink/`）
- **SHM ring 自动恢复**：检测到 capture 重启导致的 `write_idx < read_idx` 时，自动同步消费指针，无需重启 agent
- **告警规则持久化**：SQLite rule store（`internal/alert/rule_store.go`）
- **PCAP 段索引**：SQLite manifest store（`internal/manifest/sqlite.go`）
- **NetSentry 网络智能哨兵**：LLM Function Calling（16 工具，三层架构），通过 DeepShield 大模型统一推理，SSE 流式输出，多会话管理，Token 审计计费
- 批量写 ClickHouse（含历史查询 / janitor 清理）；ClickHouse 不可用时降级内存 Noop store
- 全流量 PCAP 取证检索（按会话/IP 提取下载）
- HTTP API + 内置托管探针仪表盘于 `/ui/`（含 80 个 NetVisor 原生页面）

🚧 **尚未实现（M2 目标）**：进程归属切 eBPF、与 Manager 的 gRPC 心跳/配置同步。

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

## HTTP API（节选）

```
/health /version /stats
/recent/{dns,http,icmp,tls,alerts,flows,l2events,dns_transactions,http_transactions}
/history/{dns,http,tls,icmp,alerts,flows,hunt,dns_transactions,http_transactions,l2*}
/insights/transactions  /store/stats  /ndpi  /ndpi/named  /alert/limiter
/pcap/{stats,files,extract,session,sessions}      # 全流量取证
/pcap/session/:id                                  # 按 ID 提取 PCAP 会话
/zeek/{conn,dns,http,ssl,files,stats}             # Zeek 协议分析结果查询
/ops/{health,database,storage}                    # 运维管理（探针健康/数据库/存储）
/api/config                                       # 配置读取 / 下发
/api/causal/chains                                # 因果链分析
/api/alert/rules                                  # 告警规则管理
/api/chat                                         # NetSentry 哨兵 (LLM Function Calling, 16 工具)
/api/chat/history                                  # 多会话聊天历史管理
/api/chat/audit                                    # Token 用量审计（按用户/API Key）
/api/chat/pricing                                  # Token 定价信息
/ui/                                              # 内置仪表盘（需 --ui-dir）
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
  pipeline/       捕获→解析→入库 主流水线（bounded chan + worker pool + IsolatedHandler 本地缓冲）
  embedded/       Agent-Embedded Capture cgo FFI 桥（Phase 6，占位）
  alert/          告警引擎 + 限流 + rule_store (SQLite 持久化)
  anomaly/        时间窗异常检测（端口扫描探测 + 流量基线 spike）
  intel/          威胁情报匹配 + JA3/JA4 TLS 指纹
  causal/         因果链分析（linker + pattern + query + helpers）
  ml/             ML 推理 client + worker（gRPC）
  procattr/       进程归因（/proc baseline → PID/名称映射）
  manifest/       PCAP 段索引 manifest（SQLite store + scanner）
  store/          ClickHouse 写入 / 批量 / 查询 / 历史 / janitor（+ Noop 降级 + WAL Tiered Store）
  uplink/         探针 → DeepShield 大模型（WAL + tee store + config sync + heartbeat）
  zeek/           Zeek 批处理调度 + JSON 日志解析 + ClickHouse 入库
  cache/          内存环形缓冲（recent/* 数据源）
  api/            HTTP/对外接口辅助
  manager/        与 Manager 通信占位（🚧 M2）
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
- **计数器批量刷新**：每 pump 本地累加、每 4096 包刷一次 atomic（降 4096× 跨核争抢）
- **惰性时间戳**：仅在 L2/L7 路径触发时计算 time.Unix
- **HTTP 前置检查**：IsHTTPData (1.3ns) 在 ipFromBytes (80ns) 之前拦截非 HTTP
- **合并 TCP header walk**：L4PayloadTCP 一次遍历同时返回 flags+payload
- **自定义格式化**：fastIPv4、formatMAC、portStr 替代 fmt.Sprintf
- **sync.Map load-first**：nDPI 计数器避免每次分配
- **DNS Msg 池化**：sync.Pool 复用 dns.Msg 对象
- **MAZU 已移除**：消除了每包 mutex + 6× make([]byte) 开销

## 路线图

参见仓库根 `../../docs/ROADMAP.md`、`../../docs/ARCHITECTURE.md`。
