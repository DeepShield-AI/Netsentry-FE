# NetSentry 网络智能哨兵 (LLM Agent)

NetSentry 内置 AI 安全分析智能体，通过 LLM Function Calling 自动调用探针工具函数，实现自然语言驱动的网络安全分析。

## 架构概览

```mermaid
sequenceDiagram
    participant User as 用户 (Dashboard)
    participant Agent as netsentry-agent
    participant LLM as DeepShield 大模型
    participant Tools as 本地工具

    User->>Agent: POST /api/chat {messages, stream:true}
    Agent->>LLM: messages + 16 tool schemas
    LLM-->>Agent: tool_calls (function calling)
    loop 最多 8 轮
        Agent->>Tools: 执行工具 (ClickHouse / tshark / Zeek / flowfeat / Python / ECharts)
        Tools-->>Agent: 结构化结果
        Agent->>LLM: tool results
        LLM-->>Agent: 最终回答 or 更多 tool_calls
    end
    Agent-->>User: SSE 流式输出 (thinking + tool_call + content + usage)
```

## 工具集（三层架构）

智能体可调用 **16 个工具函数**，按职责分为三层：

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

### 第3层：深度分析

| 工具 | 引擎 | 适用场景 |
|------|------|----------|
| `analyze_pcap_tshark` | tshark (Wireshark CLI) | 包级协议解析，display filter 精确过滤，字段提取 |
| `analyze_pcap_flowfeat` | netsentry-flowfeat (PcapPlusPlus) | 流级统计特征提取（包间隔/字节分布/FFT 频域）|
| `analyze_pcap_zeek` | Zeek 7.0.3 | 协议语义分析，生成结构化日志（conn/dns/http/ssl/files）|
| `execute_code` | Python 沙箱 | 数据处理、计算、格式化（30s 超时）|
| `render_chart` | ECharts (前端) | 生成可视化图表（折线/柱状/饼图等）|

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

探针统一连接 **DeepShield 大模型**，无需配置模型端点或密钥：

```yaml
llm:
  uplink_mode: true
  # DeepShield 大模型集中管控：推理、定价、速率限制
  # 探针无需配置模型端点或密钥
  max_rounds: 8              # 最大工具调用轮数
  max_output_chars: 16384    # execute_code 最大输出
  stream_chunk_size: 80      # SSE 每块字符数
```

PCAP 分析工具自动从以下配置读取路径：

| 工具 | 配置来源 | 默认路径 |
|------|----------|----------|
| tshark | 自动检测 (`$PATH`) | `apt install tshark` |
| flowfeat | `flowfeat.bin_path` | `/root/NetSentry/probe/flowfeat/netsentry-flowfeat` |
| Zeek | `zeek.bin_path` | `/opt/zeek/bin/zeek` |

## 模块结构

```
tool/llm/                    # 独立 Go 模块 (netsentry/tool/llm)
├── go.mod
├── schema.go               # 16 个工具的 OpenAI Function Calling Schema
├── client.go               # LLM API 类型 (Message/ToolCall/Config) + Call() + SystemPrompt
└── helpers.go              # 工具参数解析 (ParseFlexTime/IntArg/StringArg)

probe/agent/cmd/agent/
├── chat_handlers.go        # Tool executor (16 工具) + SSE 流式 HTTP handler
├── chat_history.go         # 多会话历史管理 (JSON 持久化)
└── chat_audit.go           # Token 用量审计 + 定价管理 (心跳下发)
```

设计原则：

- **Schema 与执行分离**：`tool/llm` 是纯数据模块（零外部依赖），可被任何 Go 项目复用
- **Executor 留在 agent**：因为需要访问 ClickHouse store、PCAP 目录等 agent 内部资源
- **安全沙箱**：PCAP 分析工具在临时目录执行，输出截断（防止 token 爆炸）

## API

### `POST /api/chat`

SSE 流式对话，支持多轮工具调用：

```json
{
  "messages": [
    {"role": "user", "content": "过去一小时有哪些可疑外连？"}
  ],
  "stream": true
}
```

SSE 响应：

```
data: {"type":"thinking","content":"正在调用 query_sessions..."}
data: {"type":"tool_call","name":"query_sessions","status":"running"}
data: {"type":"tool_result","name":"query_sessions","preview":"找到 15 条"}
data: {"type":"content","content":"## 可疑外连分析\n..."}
data: {"type":"usage","prompt_tokens":1500,"completion_tokens":800}
data: [DONE]
```

### `GET /api/chat/history`

多会话历史管理（按用户独立存储）。

### `GET /api/chat/audit`

Token 用量审计（按用户/API Key 分组统计，含费用）。

### `GET /api/chat/pricing`

当前 Token 定价信息（倍率、基准价格、费用示例）。

## 安全考量

- PCAP 工具执行有 **60 秒超时**，代码执行 **30 秒超时**，SQL **10 秒超时**
- tshark/Zeek 输出 **截断到 32KB**，防止 LLM 上下文溢出
- PCAP 文件路径 **限定在 `pcap.dir` 目录下**，防止路径穿越
- SQL 仅允许 SELECT/WITH/SHOW/DESCRIBE，禁止写操作
- 临时目录自动清理（`defer os.RemoveAll`）
- LLM 工具循环限制 **最多 8 轮**，防止无限递归
- Token 审计记录每次请求的用户、token 数、费用
- API Key 在审计中自动脱敏
- 速率限制（默认 30 RPM，由 DeepShield 大模型下发）

## Dashboard 集成

Dashboard 左侧菜单 **"AI 分析"** 入口（路由 `/ui/#/chat`），提供：

- **多会话管理** — 创建、切换、删除独立对话，历史按用户持久化
- **SSE 流式思考** — 实时展示工具调用进度（调用中/结果预览）
- **内联图表渲染** — LLM 通过 `render_chart` 生成 ECharts 可视化
- **Token 用量追踪** — 每条消息显示 token 消耗
- **运维页面** — `/ui/#/ops/tokens` 展示总用量、费用、按用户分组

详细计费规则参见 [AI 能力与计费](../AI.md)。
