# SiteGuard AI 能力

SiteGuard 探针内置 AI 安全分析智能体，基于 LLM Function Calling 架构，支持自然语言驱动的网络安全分析、数据查询和可视化。

---

## 核心能力

| 能力 | 说明 |
|------|------|
| **自然语言分析** | 用户用中文/英文提问，AI 自动查询数据、分析结论、生成报告 |
| **多轮工具调用** | 最多 8 轮自动工具调用，逐步深入分析 |
| **SSE 流式输出** | 实时展示思考过程、工具调用进度和最终结论 |
| **SQL 自由查询** | LLM 自动生成 ClickHouse SQL，覆盖任意数据分析需求 |
| **PCAP 深度分析** | 调用 tshark/Zeek/flowfeat 进行包级和流级分析 |
| **代码执行** | 沙箱执行 Python 代码，用于数据处理和计算 |
| **图表渲染** | LLM 生成 ECharts 可视化图表，前端内联渲染 |
| **多会话管理** | 独立对话线程，历史持久化，支持多用户 |
| **Token 审计** | 每次请求计费追踪，按用户和 API Key 分组统计 |

---

## 工具集（16 个工具，三层架构）

### 第 1 层：结构化快捷工具

快速回答常见问题，无需写 SQL：

| 工具 | 说明 | 数据源 |
|------|------|--------|
| `query_sessions` | 按 IP/端口/协议/应用/分类/进程过滤网络会话 | ClickHouse `session_flows` |
| `query_dns` | 查询 DNS 会话历史 | ClickHouse `dns_flows` |
| `query_http` | 查询 HTTP 会话历史 | ClickHouse `http_flows` |
| `query_alerts` | 查询安全告警（支持级别/关键字过滤） | ClickHouse `alert_logs` |
| `get_top_talkers` | 获取流量 Top N 排名（按 IP/端口/协议/主机） | ClickHouse 聚合查询 |
| `get_protocol_stats` | 获取 nDPI 协议分布统计 | 内存实时数据 |
| `get_traffic_stats` | 获取实时流量/包/告警统计 | 内存实时数据 |
| `get_risk_flows` | 获取有安全风险标记的流量（nDPI 风险检测） | ClickHouse `session_flows` |

### 第 2 层：SQL 自由查询

覆盖长尾需求，LLM 直接写 ClickHouse SQL：

| 工具 | 说明 | 约束 |
|------|------|------|
| `query_clickhouse` | 执行只读 SQL | 仅 SELECT/WITH/SHOW/DESCRIBE，200 行上限，10 秒超时 |
| `list_tables` | 列出 ClickHouse 表结构 | 供 LLM 参考后写 SQL |
| `list_pcap_segments` | 列出本地 PCAP 段文件 | 供分析工具选择目标文件 |

### 第 3 层：深度分析

| 工具 | 引擎 | 适用场景 | 超时 |
|------|------|----------|------|
| `analyze_pcap_tshark` | tshark (Wireshark CLI) | 包级协议解析，display filter 精确过滤 | 60s |
| `analyze_pcap_flowfeat` | siteguard-flowfeat (PcapPlusPlus) | 流级统计特征提取（包间隔/字节分布/FFT） | 60s |
| `analyze_pcap_zeek` | Zeek 7.0.3 | 协议语义分析（conn/dns/http/ssl/files） | 60s |
| `execute_code` | Python 沙箱 | 数据处理、计算、格式化 | 30s |
| `render_chart` | ECharts (前端) | 生成可视化图表（折线/柱状/饼图等） | — |

---

## 数据调用

### 可查询的数据表 (ClickHouse)

| 表 | 内容 | 典型字段 |
|----|------|----------|
| `session_flows` | 五元组网络会话 | src_ip, dst_ip, src_port, dst_port, protocol, app_proto, bytes_count, packets_count, process_name |
| `dns_flows` | DNS 请求/响应 | query_name, query_type, response_code, answer_ip, src_ip |
| `http_flows` | HTTP 事务 | method, host, uri, status_code, content_type, user_agent |
| `tls_flows` | TLS 握手 | sni, ja3, ja4, issuer, subject, cipher_suite |
| `alert_logs` | 安全告警 | severity, category, description, src_ip, dst_ip, timestamp |
| `flow_features` | 流特征向量 | 包间隔统计、字节分布、FFT 频域特征 |
| `zeek_*` | Zeek 分析日志 | conn, dns, http, ssl, files 等多表 |
| `l2_frames` | 链路层帧 | src_mac, dst_mac, ether_type, vlan_id |

### 实时数据

| 数据 | 来源 | 刷新频率 |
|------|------|----------|
| 流量速率 (pps/bps) | 内存统计 | 2 秒 |
| nDPI 协议分布 | 内存表 | 2 秒 |
| 告警计数 | 内存 + ClickHouse | 实时 |

### 安全约束

- SQL 工具**仅允许只读操作**（SELECT/WITH/SHOW/DESCRIBE）
- 禁止 INSERT/ALTER/DROP/CREATE/DELETE/TRUNCATE
- 单次最多返回 200 行
- SQL 超时 10 秒，输出超过 32KB 自动截断
- PCAP 分析在临时目录执行，输出截断防止 token 爆炸
- PCAP 文件路径限定在 `pcap.dir` 目录下，防止路径穿越

---

## Token 计费规则

### 定价模型

SiteGuard Token 定价基于 DeepSeek 原始价格乘以倍率系数：

```
实际价格 = DeepSeek 基准价格 × 倍率
```

| 参数 | 默认值 | 说明 |
|------|--------|------|
| 倍率 (multiplier) | 10 | 相对 DeepSeek 原始价格的倍率 |
| 基准输入价格 | ¥1.0 / 百万 token | DeepSeek-V3 输入价格 |
| 基准输出价格 | ¥2.0 / 百万 token | DeepSeek-V3 输出价格 |
| 基准缓存命中价格 | ¥0.1 / 百万 token | DeepSeek-V3 缓存命中价格 |

### 当前费率（默认 10× 倍率）

| 类型 | 每百万 token | 每 token |
|------|-------------|----------|
| **输入** | ¥10.0 | ¥0.00001 |
| **输出** | ¥20.0 | ¥0.00002 |

### 典型场景费用估算

| 场景 | Token 消耗 | 预估费用 |
|------|-----------|----------|
| 简单查询（1 轮，~2K tokens） | 1500 输入 + 500 输出 | ¥0.025 |
| 多轮工具调用（4 轮，~8K tokens） | 6000 输入 + 2000 输出 | ¥0.10 |
| 深度分析（8 轮，~20K tokens） | 15000 输入 + 5000 输出 | ¥0.25 |

### 计费管理

- 定价由 **DeepShield Server** 集中管控，通过心跳推送到探针
- 支持运行时动态调整，无需重启
- Dashboard 运维页面实时展示当前费率
- Token 审计按用户和 API Key 分组统计

---

## API 接口

### 对话接口

| 端点 | 方法 | 说明 |
|------|------|------|
| `/api/chat` | POST | AI 对话（SSE 流式输出，Function Calling） |
| `/api/chat/history` | GET | 获取聊天历史（按用户，多会话） |
| `/api/chat/history` | POST | 保存聊天历史 |
| `/api/chat/history` | DELETE | 清除聊天历史 |
| `/api/chat/audit` | GET | Token 用量审计（按用户/API Key 统计） |
| `/api/chat/pricing` | GET | 当前 Token 定价信息 |

### 对话请求格式

```http
POST /api/chat
Content-Type: application/json

{
  "messages": [
    {"role": "user", "content": "过去一小时有哪些可疑的外连行为？"}
  ],
  "stream": true
}
```

### SSE 流式响应

```
data: {"type":"thinking","content":"正在调用 query_sessions 工具..."}
data: {"type":"tool_call","name":"query_sessions","status":"running"}
data: {"type":"tool_result","name":"query_sessions","preview":"找到 15 条会话"}
data: {"type":"content","content":"## 可疑外连分析\n\n根据查询结果..."}
data: {"type":"usage","prompt_tokens":1500,"completion_tokens":800,"total_tokens":2300}
data: [DONE]
```

### Token 审计响应

```http
GET /api/chat/audit
```

```json
{
  "total_requests": 42,
  "total_prompt_tokens": 85000,
  "total_completion_tokens": 35000,
  "total_tokens": 120000,
  "total_cost_yuan": 2.55,
  "pricing": {
    "input_price_per_million": 10.0,
    "output_price_per_million": 20.0,
    "currency": "CNY",
    "multiplier_vs_deepseek": 10
  },
  "by_user": [
    {"username": "admin", "requests": 30, "total_tokens": 90000, "cost_yuan": 1.80}
  ],
  "entries": [...]
}
```

### 定价查询响应

```http
GET /api/chat/pricing
```

```json
{
  "pricing": {
    "input_price_per_million": 10.0,
    "output_price_per_million": 20.0,
    "currency": "CNY",
    "multiplier_vs_deepseek": 10
  },
  "description": "Token 定价 = DeepSeek 原始价格 × 10",
  "base_reference": {
    "provider": "DeepSeek-V3",
    "input_per_million": 1.0,
    "output_per_million": 2.0,
    "cache_hit_per_million": 0.1
  },
  "our_rate": {
    "input_per_million": 10.0,
    "output_per_million": 20.0,
    "input_per_token": 0.00001,
    "output_per_token": 0.00002
  },
  "examples": [
    {"scenario": "简单查询 (1轮, ~2K tokens)", "estimated_cost_yuan": 0.025},
    {"scenario": "多轮工具调用 (4轮, ~8K tokens)", "estimated_cost_yuan": 0.10},
    {"scenario": "深度分析 (8轮, ~20K tokens)", "estimated_cost_yuan": 0.25}
  ]
}
```

---

## 配置

### 直连模式

Agent 直接调用 OpenAI 兼容 API：

```yaml
# config/config.yaml
llm:
  endpoint: http://127.0.0.1:8080/v1    # OpenAI 兼容 API 地址
  model: deepseek/deepseek-chat          # 模型标识
  api_key: sk-your-key                   # API Key
  max_rounds: 8                          # 最大工具调用轮数
```

### Uplink 代理模式（推荐）

通过 DeepShield Server 路由，无需本地配置模型和密钥：

```yaml
# config/config.yaml
llm:
  uplink_mode: true
  # Server 端集中管控：模型选择、API Key、定价、速率限制
  # 探针无需其他配置
```

Server 端通过心跳自动下发：
- LLM 端点和模型配置
- Token 定价参数（倍率、基准价格）
- 速率限制（RPM）
- 超参数（超时、行数限制等）

### 超参数

| 参数 | 默认值 | 说明 |
|------|--------|------|
| `max_rounds` | 8 | 单次对话最大工具调用轮数 |
| `max_output_chars` | 16384 | execute_code 最大输出字符数 |
| `code_timeout_s` | 30 | Python 代码执行超时（上限 120s） |
| `sql_timeout_s` | 10 | ClickHouse SQL 查询超时 |
| `tool_timeout_s` | 60 | PCAP 分析工具超时（tshark/flowfeat/Zeek） |
| `query_timeout_s` | 15 | 结构化查询工具超时 |
| `max_sql_rows` | 200 | SQL 查询最大返回行数 |
| `stream_chunk_size` | 80 | SSE 流式输出每块字符数 |

---

## LLM 链路

```
┌──────────────┐     SSE      ┌──────────────────────┐     HTTP/JSON     ┌─────────────────┐
│  Dashboard   │ ◄──────────► │  siteguard-agent     │ ────────────────► │  LLM API        │
│  (Vue 3)     │  /api/chat   │  (Go, :7080)         │                   │  (OpenAI 兼容)  │
└──────────────┘              │                      │                   └─────────────────┘
                              │  ┌─────────────────┐ │
                              │  │ Tool Executor   │ │
                              │  │ ├─ ClickHouse   │ │
                              │  │ ├─ tshark       │ │
                              │  │ ├─ Zeek         │ │
                              │  │ ├─ flowfeat     │ │
                              │  │ ├─ Python 沙箱  │ │
                              │  │ └─ ECharts 渲染 │ │
                              │  └─────────────────┘ │
                              └──────────────────────┘
```

### Uplink 代理模式链路

```
Dashboard → Agent → DeepShield Server → LLM Provider (DeepSeek/OpenAI/...)
                         ↓
              定价/配置/速率限制 (心跳推送)
```

---

## Dashboard 集成

Dashboard 左侧菜单 **"AI 分析"** 入口（路由 `/ui/#/chat`），提供：

- **多会话管理** — 创建、切换、删除独立对话，历史按用户持久化
- **可折叠侧边栏** — 对话列表折叠后聊天区域自动扩展
- **实时思考过程** — SSE 流式展示工具调用进度（调用中/结果预览）
- **内联图表渲染** — LLM 通过 `render_chart` 工具生成 ECharts 可视化
- **Token 用量追踪** — 每条消息显示 token 消耗，运维页面按用户/API Key 统计

### 运维入口

- **Token 用量页面** — `/ui/#/ops/tokens`：总用量、费用、按用户分组、历史记录
- **定价信息** — 展示当前倍率、费率和费用示例

---

## 安全设计

| 层面 | 措施 |
|------|------|
| SQL 注入防护 | 仅允许 SELECT/WITH/SHOW/DESCRIBE，关键字黑名单过滤 |
| 资源限制 | 所有工具有超时和输出截断 |
| 路径安全 | PCAP 文件路径限定在配置目录内 |
| 沙箱隔离 | PCAP 分析在临时目录执行，自动清理 |
| 工具循环限制 | 最多 8 轮，防止无限递归 |
| 计费审计 | 每次请求记录用户、token 数、费用 |
| 密钥保护 | API Key 在审计中自动脱敏（仅显示前 8 + 后 4 位） |
| 速率限制 | Server 端可配置 RPM（每分钟请求数），默认 30 |
