package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"strings"
	"time"

	"siteguard/probe/agent/internal/store"
)

// ───── OpenAI-compatible chat types ──────────────────────────────────────

type chatMessage struct {
	Role       string     `json:"role"`
	Content    string     `json:"content,omitempty"`
	ToolCalls  []toolCall `json:"tool_calls,omitempty"`
	ToolCallID string     `json:"tool_call_id,omitempty"`
}
type toolCall struct {
	ID       string       `json:"id"`
	Type     string       `json:"type"`
	Function functionCall `json:"function"`
}
type functionCall struct {
	Name      string `json:"name"`
	Arguments string `json:"arguments"`
}

type chatRequest struct {
	Messages []chatMessage `json:"messages"`
}

type chatCompletionResp struct {
	Choices []struct {
		Message      chatMessage `json:"message"`
		FinishReason string      `json:"finish_reason"`
	} `json:"choices"`
}

// ───── LLM config ────────────────────────────────────────────────────────

type llmConfig struct {
	Endpoint string `json:"endpoint"` // e.g. http://127.0.0.1:8080/v1
	Model    string `json:"model"`    // e.g. chat/smart/fast
	APIKey   string `json:"api_key"`
}

// ───── Tool definitions (OpenAI function calling format) ─────────────────

var siteguardTools = []map[string]any{
	{
		"type": "function",
		"function": map[string]any{
			"name":        "query_sessions",
			"description": "查询网络会话/流量记录。可按IP、端口、协议、应用、分类、进程过滤。返回匹配的会话列表及统计。",
			"parameters": map[string]any{
				"type": "object",
				"properties": map[string]any{
					"since":     map[string]any{"type": "string", "description": "起始时间 (ISO8601)，如 2026-07-01T00:00:00Z 或相对时间如 -1h"},
					"until":     map[string]any{"type": "string", "description": "结束时间 (ISO8601)"},
					"ip":        map[string]any{"type": "string", "description": "IP 地址过滤（匹配源或目的）"},
					"port":      map[string]any{"type": "integer", "description": "端口过滤"},
					"proto":     map[string]any{"type": "string", "description": "L4 协议: TCP/UDP/ICMP"},
					"app_proto": map[string]any{"type": "string", "description": "应用协议: TLS/HTTP/DNS/QUIC/SSH 等"},
					"category":  map[string]any{"type": "string", "description": "分类: Web/VPN/Malware/Cloud/SocialNetwork 等"},
					"process":   map[string]any{"type": "string", "description": "进程名称关键字"},
					"risk_only": map[string]any{"type": "boolean", "description": "仅返回有安全风险的会话"},
					"limit":     map[string]any{"type": "integer", "description": "返回数量上限，默认20"},
				},
			},
		},
	},
	{
		"type": "function",
		"function": map[string]any{
			"name":        "query_dns",
			"description": "查询DNS会话历史记录。可搜索特定域名。",
			"parameters": map[string]any{
				"type": "object",
				"properties": map[string]any{
					"since": map[string]any{"type": "string", "description": "起始时间 (ISO8601)"},
					"until": map[string]any{"type": "string", "description": "结束时间 (ISO8601)"},
					"q":     map[string]any{"type": "string", "description": "搜索关键字（匹配域名）"},
					"limit": map[string]any{"type": "integer", "description": "返回数量上限，默认20"},
				},
			},
		},
	},
	{
		"type": "function",
		"function": map[string]any{
			"name":        "query_http",
			"description": "查询HTTP会话历史记录。可按域名、路径搜索。",
			"parameters": map[string]any{
				"type": "object",
				"properties": map[string]any{
					"since": map[string]any{"type": "string", "description": "起始时间 (ISO8601)"},
					"until": map[string]any{"type": "string", "description": "结束时间 (ISO8601)"},
					"q":     map[string]any{"type": "string", "description": "搜索关键字（匹配 URL/Host）"},
					"limit": map[string]any{"type": "integer", "description": "返回数量上限，默认20"},
				},
			},
		},
	},
	{
		"type": "function",
		"function": map[string]any{
			"name":        "query_alerts",
			"description": "查询安全告警历史。可按严重级别过滤。",
			"parameters": map[string]any{
				"type": "object",
				"properties": map[string]any{
					"since": map[string]any{"type": "string", "description": "起始时间 (ISO8601)"},
					"until": map[string]any{"type": "string", "description": "结束时间 (ISO8601)"},
					"level": map[string]any{"type": "string", "description": "告警级别: info/warning/critical"},
					"q":     map[string]any{"type": "string", "description": "搜索关键字"},
					"limit": map[string]any{"type": "integer", "description": "返回数量上限，默认20"},
				},
			},
		},
	},
	{
		"type": "function",
		"function": map[string]any{
			"name":        "get_top_talkers",
			"description": "获取流量Top N排名。按会话数排序，返回源IP、目的IP、端口、协议的Top排名。",
			"parameters": map[string]any{
				"type": "object",
				"properties": map[string]any{
					"since": map[string]any{"type": "string", "description": "起始时间 (ISO8601)"},
					"until": map[string]any{"type": "string", "description": "结束时间 (ISO8601)"},
					"field": map[string]any{"type": "string", "enum": []string{"src_ip", "dst_ip", "dst_port", "app_proto", "category", "host"}, "description": "排名字段"},
					"limit": map[string]any{"type": "integer", "description": "Top N 数量，默认10"},
				},
			},
		},
	},
	{
		"type": "function",
		"function": map[string]any{
			"name":        "get_protocol_stats",
			"description": "获取协议分布统计。返回当前各应用协议的会话数量分布。",
			"parameters": map[string]any{
				"type":       "object",
				"properties": map[string]any{},
			},
		},
	},
	{
		"type": "function",
		"function": map[string]any{
			"name":        "get_traffic_stats",
			"description": "获取实时流量统计概览。包含总包数、字节数、各协议解析数、告警数等。",
			"parameters": map[string]any{
				"type":       "object",
				"properties": map[string]any{},
			},
		},
	},
	{
		"type": "function",
		"function": map[string]any{
			"name":        "get_risk_flows",
			"description": "获取有安全风险标记的流量记录。nDPI 标记了潜在威胁（自签名证书、已知恶意域名、DGA等）。",
			"parameters": map[string]any{
				"type": "object",
				"properties": map[string]any{
					"since": map[string]any{"type": "string", "description": "起始时间 (ISO8601)"},
					"until": map[string]any{"type": "string", "description": "结束时间 (ISO8601)"},
					"limit": map[string]any{"type": "integer", "description": "返回数量上限，默认20"},
				},
			},
		},
	},
}

// ───── Tool executor: runs tool calls against local queries ──────────────

type toolExecutor struct {
	chQuery *store.ClickHouse
	stats   func() statsSnap
	ndpi    func() []map[string]any
}

func (te *toolExecutor) execute(name, argsJSON string) string {
	var args map[string]any
	if argsJSON != "" {
		_ = json.Unmarshal([]byte(argsJSON), &args)
	}
	if args == nil {
		args = map[string]any{}
	}

	switch name {
	case "query_sessions":
		return te.queryHunt(args)
	case "query_dns":
		return te.queryHistory(args, "dns")
	case "query_http":
		return te.queryHistory(args, "http")
	case "query_alerts":
		return te.queryAlerts(args)
	case "get_top_talkers":
		return te.getTopTalkers(args)
	case "get_protocol_stats":
		return te.getProtocolStats()
	case "get_traffic_stats":
		return te.getTrafficStats()
	case "get_risk_flows":
		args["risk_only"] = true
		return te.queryHunt(args)
	default:
		return fmt.Sprintf(`{"error":"unknown tool: %s"}`, name)
	}
}

func (te *toolExecutor) queryHunt(args map[string]any) string {
	if te.chQuery == nil {
		return `{"error":"ClickHouse 未连接"}`
	}
	q := store.HistQuery{}
	if s, ok := args["since"].(string); ok && s != "" {
		q.Since = parseFlexTime(s)
	}
	if s, ok := args["until"].(string); ok && s != "" {
		q.Until = parseFlexTime(s)
	}
	if q.Since.IsZero() {
		q.Since = time.Now().Add(-1 * time.Hour)
	}
	if v, ok := args["ip"].(string); ok {
		q.IP = v
	}
	if v, ok := args["port"].(float64); ok {
		q.Port = int(v)
	}
	if v, ok := args["proto"].(string); ok {
		q.Proto = v
	}
	if v, ok := args["app_proto"].(string); ok {
		q.AppProto = v
	}
	if v, ok := args["category"].(string); ok {
		q.Category = v
	}
	if v, ok := args["process"].(string); ok {
		q.Process = v
	}
	if v, ok := args["risk_only"].(bool); ok && v {
		q.RiskOnly = true
	}
	q.Limit = intArg(args, "limit", 20)

	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	flows, total, err := te.chQuery.HuntFlows(ctx, q)
	if err != nil {
		return fmt.Sprintf(`{"error":"%s"}`, err.Error())
	}
	// Summarize instead of dumping raw — keep response concise for LLM
	type flowSummary struct {
		SrcIP    string `json:"src_ip"`
		DstIP    string `json:"dst_ip"`
		SrcPort  uint16 `json:"src_port"`
		DstPort  uint16 `json:"dst_port"`
		Proto    string `json:"protocol"`
		AppProto string `json:"app_proto"`
		Host     string `json:"host,omitempty"`
		Bytes    uint64 `json:"bytes"`
		Packets  uint64 `json:"packets"`
		Category string `json:"category,omitempty"`
		Risk     uint64 `json:"risk,omitempty"`
		Process  string `json:"process,omitempty"`
	}
	summaries := make([]flowSummary, 0, len(flows))
	for _, f := range flows {
		summaries = append(summaries, flowSummary{
			SrcIP: f.FiveTuple.SrcIP, DstIP: f.FiveTuple.DstIP,
			SrcPort: f.FiveTuple.SrcPort, DstPort: f.FiveTuple.DstPort,
			Proto: f.FiveTuple.Protocol, AppProto: f.AppProto,
			Host: f.Host, Bytes: f.BytesCount, Packets: f.PacketCount,
			Category: f.Category, Risk: f.NdpiRisk, Process: f.ProcessName,
		})
	}
	result, _ := json.Marshal(map[string]any{"total": total, "count": len(flows), "flows": summaries})
	return string(result)
}

func (te *toolExecutor) queryHistory(args map[string]any, kind string) string {
	if te.chQuery == nil {
		return `{"error":"ClickHouse 未连接"}`
	}
	q := store.HistQuery{}
	if s, ok := args["since"].(string); ok && s != "" {
		q.Since = parseFlexTime(s)
	}
	if s, ok := args["until"].(string); ok && s != "" {
		q.Until = parseFlexTime(s)
	}
	if q.Since.IsZero() {
		q.Since = time.Now().Add(-1 * time.Hour)
	}
	if v, ok := args["q"].(string); ok {
		q.Search = v
	}
	q.Limit = intArg(args, "limit", 20)

	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()

	switch kind {
	case "dns":
		sessions, total, err := te.chQuery.QueryDNSSessions(ctx, q)
		if err != nil {
			return fmt.Sprintf(`{"error":"%s"}`, err.Error())
		}
		result, _ := json.Marshal(map[string]any{"total": total, "count": len(sessions), "sessions": sessions})
		return string(result)
	case "http":
		sessions, total, err := te.chQuery.QueryHTTPSessions(ctx, q)
		if err != nil {
			return fmt.Sprintf(`{"error":"%s"}`, err.Error())
		}
		result, _ := json.Marshal(map[string]any{"total": total, "count": len(sessions), "sessions": sessions})
		return string(result)
	default:
		return `{"error":"unknown kind"}`
	}
}

func (te *toolExecutor) queryAlerts(args map[string]any) string {
	if te.chQuery == nil {
		return `{"error":"ClickHouse 未连接"}`
	}
	q := store.HistQuery{}
	if s, ok := args["since"].(string); ok && s != "" {
		q.Since = parseFlexTime(s)
	}
	if s, ok := args["until"].(string); ok && s != "" {
		q.Until = parseFlexTime(s)
	}
	if q.Since.IsZero() {
		q.Since = time.Now().Add(-24 * time.Hour)
	}
	if v, ok := args["level"].(string); ok {
		q.Level = v
	}
	if v, ok := args["q"].(string); ok {
		q.Search = v
	}
	q.Limit = intArg(args, "limit", 20)

	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	alerts, total, err := te.chQuery.QueryAlerts(ctx, q)
	if err != nil {
		return fmt.Sprintf(`{"error":"%s"}`, err.Error())
	}
	result, _ := json.Marshal(map[string]any{"total": total, "count": len(alerts), "alerts": alerts})
	return string(result)
}

func (te *toolExecutor) getTopTalkers(args map[string]any) string {
	if te.chQuery == nil {
		return `{"error":"ClickHouse 未连接"}`
	}
	field := stringArg(args, "field", "src_ip")
	limit := intArg(args, "limit", 10)
	since := time.Now().Add(-1 * time.Hour)
	if s, ok := args["since"].(string); ok && s != "" {
		since = parseFlexTime(s)
	}
	until := time.Now()
	if s, ok := args["until"].(string); ok && s != "" {
		until = parseFlexTime(s)
	}

	// Use raw ClickHouse query for aggregation
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()

	col := field
	switch field {
	case "src_ip", "dst_ip", "host", "app_proto", "category":
		// valid column names
	case "dst_port":
		col = "toString(dst_port)"
	default:
		col = "src_ip"
	}

	query := fmt.Sprintf(
		`SELECT %s AS val, count() AS cnt, sum(bytes_count) AS total_bytes
		 FROM siteguard.session_flows
		 WHERE timestamp >= '%s' AND timestamp <= '%s'
		   AND tenant_id = '%s'
		 GROUP BY val ORDER BY cnt DESC LIMIT %d`,
		col,
		since.Format(time.RFC3339),
		until.Format(time.RFC3339),
		"default", limit,
	)

	rows, err := te.chQuery.Conn().Query(ctx, query)
	if err != nil {
		return fmt.Sprintf(`{"error":"%s"}`, err.Error())
	}
	defer rows.Close()

	type entry struct {
		Value      string `json:"value"`
		Sessions   uint64 `json:"sessions"`
		TotalBytes uint64 `json:"total_bytes"`
	}
	var entries []entry
	for rows.Next() {
		var e entry
		if err := rows.Scan(&e.Value, &e.Sessions, &e.TotalBytes); err != nil {
			continue
		}
		entries = append(entries, e)
	}
	result, _ := json.Marshal(map[string]any{"field": field, "top": entries})
	return string(result)
}

func (te *toolExecutor) getProtocolStats() string {
	snap := te.ndpi()
	result, _ := json.Marshal(map[string]any{"protocols": snap})
	return string(result)
}

func (te *toolExecutor) getTrafficStats() string {
	s := te.stats()
	result, _ := json.Marshal(s)
	return string(result)
}

// ───── Chat HTTP handler ─────────────────────────────────────────────────

func chatHandler(chQuery *store.ClickHouse, statsSnapper func() statsSnap, ndpiSnapper func() []map[string]any, getLLMConfig func() llmConfig) http.HandlerFunc {
	executor := &toolExecutor{
		chQuery: chQuery,
		stats:   statsSnapper,
		ndpi:    ndpiSnapper,
	}

	return func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			writeJSON(w, http.StatusMethodNotAllowed, map[string]string{"error": "POST required"})
			return
		}

		var req chatRequest
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid JSON: " + err.Error()})
			return
		}

		cfg := getLLMConfig()
		if cfg.Endpoint == "" {
			writeJSON(w, http.StatusServiceUnavailable, map[string]string{
				"error": "LLM 未配置。请在 config.yaml 中设置 llm.endpoint",
			})
			return
		}

		// Build system prompt
		systemMsg := chatMessage{
			Role: "system",
			Content: `你是 SiteGuard 智能安全分析助手。你可以通过调用工具函数来查询网络流量数据、安全告警、协议分布等信息，帮助安全分析师进行威胁分析和事件调查。

你的能力：
1. 查询网络会话（按IP/端口/协议/应用/分类/进程过滤）
2. 查询DNS/HTTP会话历史
3. 查询安全告警
4. 获取流量Top排名（Top talkers）
5. 获取协议分布统计
6. 获取实时流量统计
7. 获取安全风险流量

请用简洁中文回答。分析时注意：
- 指出异常模式（端口扫描、大量外连、可疑域名等）
- 关联多个数据源交叉验证
- 给出明确的安全建议
- 使用 Markdown 格式化输出，表格展示结构化数据`,
		}

		// Prepend system message
		messages := make([]chatMessage, 0, len(req.Messages)+1)
		messages = append(messages, systemMsg)
		messages = append(messages, req.Messages...)

		// Tool loop: call LLM → if tool_calls → execute → feed back → repeat
		const maxRounds = 5
		var finalContent string
		for round := 0; round < maxRounds; round++ {
			resp, err := callLLM(cfg, messages, siteguardTools)
			if err != nil {
				writeJSON(w, http.StatusBadGateway, map[string]string{"error": "LLM 调用失败: " + err.Error()})
				return
			}

			if len(resp.Choices) == 0 {
				writeJSON(w, http.StatusBadGateway, map[string]string{"error": "LLM 返回空响应"})
				return
			}

			assistantMsg := resp.Choices[0].Message
			messages = append(messages, assistantMsg)

			if len(assistantMsg.ToolCalls) == 0 {
				// No tool calls — final answer
				finalContent = assistantMsg.Content
				break
			}

			// Execute each tool call
			for _, tc := range assistantMsg.ToolCalls {
				slog.Info("chat: executing tool",
					"tool", tc.Function.Name,
					"args", tc.Function.Arguments,
					"round", round)
				result := executor.execute(tc.Function.Name, tc.Function.Arguments)
				messages = append(messages, chatMessage{
					Role:       "tool",
					Content:    result,
					ToolCallID: tc.ID,
				})
			}
		}

		writeJSON(w, http.StatusOK, map[string]any{
			"content": finalContent,
		})
	}
}

// ───── LLM API caller ───────────────────────────────────────────────────

func callLLM(cfg llmConfig, messages []chatMessage, tools []map[string]any) (*chatCompletionResp, error) {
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
		req.Header.Set("Authorization", "Bearer "+cfg.APIKey)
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

	var result chatCompletionResp
	if err := json.Unmarshal(respBody, &result); err != nil {
		return nil, fmt.Errorf("unmarshal: %w", err)
	}
	return &result, nil
}

// ───── Helpers ───────────────────────────────────────────────────────────

func parseFlexTime(s string) time.Time {
	s = strings.TrimSpace(s)
	if s == "" {
		return time.Time{}
	}
	// Relative time like -1h, -24h, -7d
	if strings.HasPrefix(s, "-") {
		suffix := s[len(s)-1]
		numStr := s[1 : len(s)-1]
		var n float64
		fmt.Sscanf(numStr, "%f", &n)
		switch suffix {
		case 'h':
			return time.Now().Add(-time.Duration(n) * time.Hour)
		case 'd':
			return time.Now().Add(-time.Duration(n) * 24 * time.Hour)
		case 'm':
			return time.Now().Add(-time.Duration(n) * time.Minute)
		}
	}
	// Try RFC3339
	if t, err := time.Parse(time.RFC3339, s); err == nil {
		return t
	}
	// Try date only
	if t, err := time.Parse("2006-01-02", s); err == nil {
		return t
	}
	return time.Time{}
}

func intArg(args map[string]any, key string, def int) int {
	if v, ok := args[key].(float64); ok && v > 0 {
		return int(v)
	}
	return def
}

func stringArg(args map[string]any, key, def string) string {
	if v, ok := args[key].(string); ok && v != "" {
		return v
	}
	return def
}
