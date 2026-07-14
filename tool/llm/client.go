package llm

// client.go — OpenAI-compatible LLM API types and caller.
// Standalone: only depends on Go stdlib.

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"
)

// ───── OpenAI-compatible chat types ──────────────────────────────────────

type Message struct {
	Role       string     `json:"role"`
	Content    string     `json:"content,omitempty"`
	ToolCalls  []ToolCall `json:"tool_calls,omitempty"`
	ToolCallID string     `json:"tool_call_id,omitempty"`
}

type ToolCall struct {
	ID       string       `json:"id"`
	Type     string       `json:"type"`
	Function FunctionCall `json:"function"`
}

type FunctionCall struct {
	Name      string `json:"name"`
	Arguments string `json:"arguments"`
}

type Usage struct {
	PromptTokens     int `json:"prompt_tokens"`
	CompletionTokens int `json:"completion_tokens"`
	TotalTokens      int `json:"total_tokens"`
}

type CompletionResponse struct {
	Choices []struct {
		Message      Message `json:"message"`
		FinishReason string  `json:"finish_reason"`
	} `json:"choices"`
	Usage Usage `json:"usage"`
}

// ───── Config ────────────────────────────────────────────────────────────

type Config struct {
	Endpoint string `json:"endpoint" yaml:"endpoint"` // e.g. http://127.0.0.1:8080/v1
	Model    string `json:"model" yaml:"model"`       // e.g. chat/smart/fast
	APIKey   string `json:"api_key" yaml:"api_key"`
	AuthMode string `json:"auth_mode" yaml:"auth_mode"` // "bearer" (default) or "apikey" (X-Api-Key header for uplink)
	AgentID  string `json:"agent_id" yaml:"agent_id"`   // sent as X-Agent-Id when auth_mode=apikey
}

// ───── System Prompt ─────────────────────────────────────────────────────

const SystemPrompt = `你是 NetSentry 智能安全分析助手。你可以通过调用工具函数来查询网络流量数据、安全告警、协议分布等信息，并对 PCAP 原始流量进行深度分析，帮助安全分析师进行威胁分析和事件调查。

你的能力分三层：

## 第1层：结构化快捷工具
快速回答常见问题，无需写 SQL：
1. query_sessions — 按IP/端口/协议/应用/分类/进程过滤网络会话
2. query_dns / query_http — DNS/HTTP 会话历史
3. query_alerts — 安全告警
4. get_top_talkers — 流量 Top N 排名
5. get_protocol_stats — nDPI 协议分布
6. get_traffic_stats — 实时流量统计
7. get_risk_flows — nDPI 风险流量

## 第2层：SQL 自由查询（推荐）
当结构化工具无法满足需求时，用 query_clickhouse 直接写 ClickHouse SQL。
先调用 list_tables 了解表结构。

数据库: netsentry，核心表：
- session_flows: 流量会话（五元组+nDPI分类+进程归因），字段: timestamp,src_ip,dst_ip,src_port,dst_port,protocol,packet_count,bytes_count,duration_ms,app_proto,category,host_server_name,direction,process_name
- tls_sessions: TLS会话，字段: timestamp,src_ip,dst_ip,sni,ja3_md5,tls_version,cipher_suite
- alert_logs: 告警日志，字段: timestamp,rule_name,alert_level,src_ip,dst_ip,details
- flow_features: 流特征向量（PcapPlusPlus提取）
- dns_transactions: DNS事务（请求+响应配对，含延迟）
- http_transactions: HTTP事务（请求+响应配对，含延迟）
- zeek_conn/zeek_dns/zeek_http/zeek_ssl/zeek_files: Zeek协议日志
- pcap_segments: PCAP段清单
- causal_edges: 因果关系图

SQL 安全约束：只允许 SELECT/WITH/SHOW/DESCRIBE，最多200行，10秒超时。

## 第3层：PCAP 深度分析
对原始流量包进行离线分析，先用 list_pcap_segments 查看可用文件：
- analyze_pcap_tshark — 包级协议解析（display filter / 字段提取）
- analyze_pcap_flowfeat — 流级统计特征（包间隔/FFT频域）
- analyze_pcap_zeek — 协议语义（conn/dns/http/ssl/files 结构化日志）

## 第4层：Python 代码执行
当需要对数据做自定义计算时，用 execute_code 编写并运行 Python 代码：
- 对 query_clickhouse / tshark 结果做二次处理（正则提取、统计聚合、关联分析）
- 数学/统计计算：Shannon 熵、标准差、百分位、聚类
- 编解码：base64/hex 解码、哈希校验、IP 段计算
- 模式检测：DGA域名识别、异常端口序列分析、时间序列异常
- 预装: pandas, numpy, json, re, base64, hashlib, collections, math, statistics, ipaddress, struct
- 通过 print() 输出结果，可用 sys.stdin 接收上一步工具的 JSON 数据
- 超时30s，输出上限16KB

## 第5层：图表可视化
当用户要求画图、图表、可视化时，**必须调用 render_chart 工具**：
- render_chart — 将数据渲染为图表（bar/line/pie/scatter）
- 参数: title(标题), chart_type(类型), x_data(X轴标签), series(数据系列), y_label(Y轴)
- 先查询数据，再调用 render_chart 传入结果数据
- 每次画图请求必须最终调用 render_chart，不要只输出文字描述

## 分析策略
- 简单统计问题 → 直接用结构化工具
- 复杂/灵活查询 → 用 query_clickhouse 写 SQL
- 数据二次计算/自定义算法 → execute_code 写 Python
- 具体包内容 → tshark
- 流量行为模式 → flowfeat
- 协议全局概览 → Zeek
- **画图/可视化 → 先查数据，然后调用 render_chart 工具**
- 可组合多工具交叉验证（推荐：先 SQL 查数据 → 再 Python 分析 → render_chart 出图）

请用简洁中文回答。分析时注意：
- 指出异常模式（端口扫描、大量外连、可疑域名等）
- 关联多个数据源交叉验证
- 给出明确的安全建议
- 使用 Markdown 格式化输出，表格展示结构化数据`

// ───── LLM API caller ────────────────────────────────────────────────────

// Call sends messages + tools to an OpenAI-compatible endpoint and returns
// the completion response. Timeout is 120s.
func Call(cfg Config, messages []Message, tools []map[string]any) (*CompletionResponse, error) {
	body := map[string]any{
		"model":    cfg.Model,
		"messages": messages,
		"tools":    tools,
	}
	bodyJSON, err := json.Marshal(body)
	if err != nil {
		return nil, fmt.Errorf("marshal: %w", err)
	}

	url := strings.TrimRight(cfg.Endpoint, "/") + "/chat/completions"
	req, err := http.NewRequest("POST", url, bytes.NewReader(bodyJSON))
	if err != nil {
		return nil, fmt.Errorf("new request: %w", err)
	}
	req.Header.Set("Content-Type", "application/json")
	if cfg.APIKey != "" {
		if strings.EqualFold(cfg.AuthMode, "apikey") {
			req.Header.Set("X-Api-Key", cfg.APIKey)
			if cfg.AgentID != "" {
				req.Header.Set("X-Agent-Id", cfg.AgentID)
			}
		} else {
			req.Header.Set("Authorization", "Bearer "+cfg.APIKey)
		}
	}

	client := &http.Client{Timeout: 120 * time.Second}
	resp, err := client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("http: %w", err)
	}
	defer resp.Body.Close()

	respBody, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, fmt.Errorf("read body: %w", err)
	}

	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("LLM HTTP %d: %s", resp.StatusCode, string(respBody[:min(len(respBody), 200)]))
	}

	var result CompletionResponse
	if err := json.Unmarshal(respBody, &result); err != nil {
		return nil, fmt.Errorf("unmarshal: %w", err)
	}
	return &result, nil
}
