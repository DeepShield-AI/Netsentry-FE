package main

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"net/http"
	"time"

	"siteguard/probe/agent/internal/store"
	"siteguard/tool/llm"
)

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
		q.Since = llm.ParseFlexTime(s)
	}
	if s, ok := args["until"].(string); ok && s != "" {
		q.Until = llm.ParseFlexTime(s)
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
	q.Limit = llm.IntArg(args, "limit", 20)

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
		q.Since = llm.ParseFlexTime(s)
	}
	if s, ok := args["until"].(string); ok && s != "" {
		q.Until = llm.ParseFlexTime(s)
	}
	if q.Since.IsZero() {
		q.Since = time.Now().Add(-1 * time.Hour)
	}
	if v, ok := args["q"].(string); ok {
		q.Search = v
	}
	q.Limit = llm.IntArg(args, "limit", 20)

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
		q.Since = llm.ParseFlexTime(s)
	}
	if s, ok := args["until"].(string); ok && s != "" {
		q.Until = llm.ParseFlexTime(s)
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
	q.Limit = llm.IntArg(args, "limit", 20)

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
	field := llm.StringArg(args, "field", "src_ip")
	limit := llm.IntArg(args, "limit", 10)
	since := time.Now().Add(-1 * time.Hour)
	if s, ok := args["since"].(string); ok && s != "" {
		since = llm.ParseFlexTime(s)
	}
	until := time.Now()
	if s, ok := args["until"].(string); ok && s != "" {
		until = llm.ParseFlexTime(s)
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

func chatHandler(chQuery *store.ClickHouse, statsSnapper func() statsSnap, ndpiSnapper func() []map[string]any, getLLMConfig func() llm.Config) http.HandlerFunc {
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

		var req struct {
			Messages []llm.Message `json:"messages"`
		}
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

		// Prepend system message
		messages := make([]llm.Message, 0, len(req.Messages)+1)
		messages = append(messages, llm.Message{Role: "system", Content: llm.SystemPrompt})
		messages = append(messages, req.Messages...)

		// Tool loop: call LLM → if tool_calls → execute → feed back → repeat
		const maxRounds = 5
		var finalContent string
		for round := 0; round < maxRounds; round++ {
			resp, err := llm.Call(cfg, messages, llm.Schemas())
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
				messages = append(messages, llm.Message{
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
