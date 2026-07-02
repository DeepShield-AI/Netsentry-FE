package llm

// schema.go — OpenAI function-calling tool definitions for SiteGuard.
//
// Each tool wraps one backend analysis capability so that an LLM can
// query network traffic, alerts, protocol stats, etc. via tool calls.
// These schemas are pure data with no external dependencies.

// Schemas returns the 8 core tool schemas in OpenAI function-calling format.
func Schemas() []map[string]any {
	return schemas
}

var schemas = []map[string]any{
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
