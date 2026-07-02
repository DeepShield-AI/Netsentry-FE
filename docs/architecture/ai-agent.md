# AI 智能体 (LLM Agent)

SiteGuard 内置 AI 安全分析智能体，通过 LLM Function Calling 自动调用探针工具函数，实现自然语言驱动的网络安全分析。

## 架构概览

```mermaid
sequenceDiagram
    participant User as 用户 (Dashboard)
    participant Agent as siteguard-agent
    participant LLM as LLM 模型
    participant Tools as 本地工具

    User->>Agent: POST /api/chat {messages}
    Agent->>LLM: messages + tool schemas
    LLM-->>Agent: tool_calls (function calling)
    loop 最多 5 轮
        Agent->>Tools: 执行工具 (ClickHouse / tshark / Zeek / flowfeat)
        Tools-->>Agent: 结构化结果
        Agent->>LLM: tool results
        LLM-->>Agent: 最终回答 or 更多 tool_calls
    end
    Agent-->>User: {content: "分析结论 (Markdown)"}
```

## 工具集（三层架构）

智能体可调用 **14 个工具函数**，按职责分为三层：

### 第1层：结构化快捷工具

快速回答常见问题，无需写 SQL：

| 工具 | 说明 |
|------|------|
| `query_sessions` | 按 IP/端口/协议/应用/分类/进程过滤网络会话 |
| `query_dns` | 查询 DNS 会话历史 |
| `query_http` | 查询 HTTP 会话历史 |
| `query_alerts` | 查询安全告警（支持级别/关键字过滤）|
| `get_top_talkers` | 获取流量 Top N 排名（按 IP/端口/协议/主机）|
| `get_protocol_stats` | 获取 nDPI 协议分布统计 |
| `get_traffic_stats` | 获取实时流量/包/告警统计 |
| `get_risk_flows` | 获取有安全风险标记的流量（nDPI 风险检测）|

### 第2层：SQL 自由查询

覆盖长尾需求，LLM 直接写 ClickHouse SQL：

| 工具 | 说明 |
|------|------|
| `query_clickhouse` | 执行只读 SQL（SELECT/WITH/SHOW/DESCRIBE），200行上限，10秒超时 |
| `list_tables` | 列出 ClickHouse 表结构（字段名/类型），供 LLM 参考后写 SQL |
| `list_pcap_segments` | 列出本地 PCAP 段文件（名称/大小/时间），供分析工具选择目标 |

安全约束：
- 仅允许 `SELECT`/`WITH`/`SHOW`/`DESCRIBE` 开头的语句
- 禁止 `INSERT`/`ALTER`/`DROP`/`CREATE`/`DELETE`/`TRUNCATE` 等写操作关键字
- 单次最多返回 200 行
- 10 秒超时
- 输出超过 32KB 自动截断

### 第3层：PCAP 深度分析

| 工具 | 引擎 | 适用场景 |
|------|------|----------|
| `analyze_pcap_tshark` | tshark (Wireshark CLI) | 包级协议解析，display filter 精确过滤，字段提取 |
| `analyze_pcap_flowfeat` | siteguard-flowfeat (PcapPlusPlus) | 流级统计特征提取（包间隔/字节分布/FFT 频域）|
| `analyze_pcap_zeek` | Zeek | 协议语义分析，生成结构化日志（conn/dns/http/ssl/files）|

## 分析策略

智能体根据用户问题自动选择最佳工具层次和组合：

```
用户问题 → LLM 判断所需层次 → 选择工具 → 执行 → 结果送回 LLM → 综合分析
```

### 选择策略

| 问题类型 | 推荐层次 | 原因 |
|----------|----------|------|
| "最近有告警吗？" | 第1层 `query_alerts` | 结构化工具直接回答 |
| "凌晨3-5点哪些内网IP有外连，按国家分组" | 第2层 `query_clickhouse` | 需要灵活 GROUP BY |
| "分析这个 PCAP 里的 HTTP 请求" | 第3层 `analyze_pcap_tshark` | 需要包级解析 |
| "综合评估10.0.0.5的威胁等级" | 多层组合 | 先 SQL 查会话，再 PCAP 深度分析 |

### 典型分析路径

- **"最近有没有端口扫描？"** → `query_alerts` + `get_top_talkers(field=dst_port)`
- **"分析 10.0.0.5 的流量行为"** → `query_clickhouse(SELECT ... WHERE src_ip='10.0.0.5' ...)` + `analyze_pcap_tshark`
- **"检查 DNS 隧道"** → `query_clickhouse(SELECT domain, count() ... GROUP BY domain HAVING length(domain)>50)` + `analyze_pcap_zeek`
- **"过去一小时有异常大流量吗？"** → `get_traffic_stats` + `query_clickhouse(SELECT src_ip, sum(bytes_count) ... ORDER BY 2 DESC)`
- **"哪些进程在访问外网？"** → `query_clickhouse(SELECT process_name, dst_ip, count() FROM session_flows WHERE direction='outbound' GROUP BY ...)`

## 配置

在 `config/config.yaml` 中配置 LLM 端点：

```yaml
llm:
  endpoint: http://127.0.0.1:8080/v1   # OpenAI 兼容 API
  model: chat/smart/fast                 # 模型标识
  api_key: ""                            # 可选 API Key
```

PCAP 分析工具自动从以下配置读取路径：

| 工具 | 配置来源 | 默认路径 |
|------|----------|----------|
| tshark | 自动检测 (`$PATH`) | `apt install tshark` |
| flowfeat | `flowfeat.bin_path` | `/root/SiteGuard/probe/flowfeat/siteguard-flowfeat` |
| Zeek | `zeek.bin_path` | `/opt/zeek/bin/zeek` |

## 模块结构

```
tool/llm/                    # 独立 Go 模块 (siteguard/tool/llm)
├── go.mod
├── schema.go               # 11 个工具的 OpenAI function calling schema
├── client.go               # LLM API 类型 (Message/ToolCall/Config) + Call() + SystemPrompt
└── helpers.go              # 工具参数解析 (ParseFlexTime/IntArg/StringArg)

probe/agent/cmd/agent/
└── chat_handlers.go        # Tool executor + HTTP handler (依赖 agent 内部包)
```

设计原则：

- **Schema 与执行分离**：`tool/llm` 是纯数据模块（零外部依赖），可被任何 Go 项目复用
- **Executor 留在 agent**：因为需要访问 ClickHouse store、PCAP 目录等 agent 内部资源
- **安全沙箱**：PCAP 分析工具在临时目录执行，输出截断（防止 token 爆炸）

## API

### `POST /api/chat`

请求体：

```json
{
  "messages": [
    {"role": "user", "content": "过去一小时有哪些可疑外连？"}
  ]
}
```

响应：

```json
{
  "content": "## 可疑外连分析\n\n| 源IP | 目的IP | 端口 | 协议 | 风险 |\n..."
}
```

### 多轮对话

前端维护完整 messages 历史，每次请求携带全部对话上下文：

```json
{
  "messages": [
    {"role": "user", "content": "最近有没有DNS隧道？"},
    {"role": "assistant", "content": "检测到3个可疑域名..."},
    {"role": "user", "content": "详细分析第一个域名的流量"}
  ]
}
```

## 安全考量

- 工具执行有 **60 秒超时**，防止命令挂起
- tshark/Zeek 输出 **截断到 32KB/24KB**，防止 LLM 上下文溢出
- PCAP 文件路径 **限定在 `pcap.dir` 目录下**，防止路径穿越
- 临时目录自动清理（`defer os.RemoveAll`）
- LLM 工具循环限制 **最多 5 轮**，防止无限递归

## Dashboard 集成

Dashboard 左侧菜单"AI 分析"入口，提供：

- Markdown 渲染的分析结果
- 多轮对话上下文维持
- 加载状态指示

路由：`/ui/#/chat`
