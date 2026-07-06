package llm

// schema.go — OpenAI function-calling tool definitions for NetSentry.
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
	// ───── PCAP 深度分析工具 ─────────────────────────────────────────────
	{
		"type": "function",
		"function": map[string]any{
			"name":        "analyze_pcap_tshark",
			"description": "使用 tshark (Wireshark CLI) 对 PCAP 文件进行深度协议解析。可指定 BPF 过滤器和 display filter，提取特定协议字段。适合分析具体数据包内容、协议异常、载荷特征。",
			"parameters": map[string]any{
				"type": "object",
				"properties": map[string]any{
					"pcap_file":      map[string]any{"type": "string", "description": "PCAP 文件名（如 cap-w0-1781624293499.pcap）或完整路径。留空则自动选取最新的已封口段"},
					"bpf_filter":     map[string]any{"type": "string", "description": "BPF 过滤表达式，如 'host 10.0.0.1 and port 443'"},
					"display_filter": map[string]any{"type": "string", "description": "Wireshark display filter，如 'http.request' 或 'dns.qry.name contains evil'"},
					"fields":         map[string]any{"type": "string", "description": "逗号分隔的 tshark 字段列表，如 'ip.src,ip.dst,tcp.port,http.host'。留空则输出摘要"},
					"max_packets":    map[string]any{"type": "integer", "description": "最大解析包数，默认100"},
					"decode_as":      map[string]any{"type": "string", "description": "协议解码指定，如 'tcp.port==8080,http'"},
				},
			},
		},
	},
	{
		"type": "function",
		"function": map[string]any{
			"name":        "analyze_pcap_flowfeat",
			"description": "使用 PcapPlusPlus (netsentry-flowfeat) 对 PCAP 文件提取流级特征。输出每条连接的统计特征：包数、字节数、持续时间、包间隔分布、FFT 频域特征等。适合流量行为分析和异常检测。",
			"parameters": map[string]any{
				"type": "object",
				"properties": map[string]any{
					"pcap_file":   map[string]any{"type": "string", "description": "PCAP 文件名或完整路径。留空则选最新已封口段"},
					"bpf_filter":  map[string]any{"type": "string", "description": "BPF 过滤表达式"},
					"protocol":    map[string]any{"type": "string", "description": "协议过滤: tcp/udp/vxlan/vlan/wifi/gre"},
					"max_packets": map[string]any{"type": "integer", "description": "最大处理包数"},
				},
			},
		},
	},
	{
		"type": "function",
		"function": map[string]any{
			"name":        "analyze_pcap_zeek",
			"description": "使用 Zeek 对 PCAP 文件进行协议语义分析。Zeek 会生成结构化日志（conn.log, dns.log, http.log, ssl.log, files.log 等），包含连接元数据、DNS 查询/响应、HTTP 事务、TLS 握手细节、文件传输等。适合全局协议行为分析。",
			"parameters": map[string]any{
				"type": "object",
				"properties": map[string]any{
					"pcap_file":  map[string]any{"type": "string", "description": "PCAP 文件名或完整路径。留空则选最新已封口段"},
					"scripts":    map[string]any{"type": "string", "description": "额外 Zeek 脚本路径（逗号分隔）。留空使用默认脚本集"},
					"log_filter": map[string]any{"type": "string", "description": "只返回指定日志类型，如 'conn,dns,http'。留空返回全部"},
					"bpf_filter": map[string]any{"type": "string", "description": "BPF 过滤表达式"},
				},
			},
		},
	},
	// ───── 通用查询 & 元数据工具 ─────────────────────────────────────────
	{
		"type": "function",
		"function": map[string]any{
			"name":        "query_clickhouse",
			"description": "直接在 ClickHouse 上执行只读 SQL 查询（SELECT/WITH/SHOW/DESCRIBE）。可查询任意表和字段组合，支持聚合、JOIN、子查询。适合结构化工具无法覆盖的灵活分析需求。最多返回200行。先调用 list_tables 了解表结构再写 SQL。",
			"parameters": map[string]any{
				"type": "object",
				"properties": map[string]any{
					"sql":      map[string]any{"type": "string", "description": "只读 SQL 语句。禁止 INSERT/ALTER/DROP 等写操作。示例: SELECT src_ip, count() as cnt FROM netsentry.session_flows WHERE timestamp > now() - INTERVAL 1 HOUR GROUP BY src_ip ORDER BY cnt DESC LIMIT 10"},
					"max_rows": map[string]any{"type": "integer", "description": "最大返回行数，默认50，上限200"},
				},
				"required": []string{"sql"},
			},
		},
	},
	{
		"type": "function",
		"function": map[string]any{
			"name":        "list_tables",
			"description": "列出 ClickHouse netsentry 数据库的所有表及其字段结构（字段名、类型、注释）。在写 SQL 查询前先调用此工具了解表结构。",
			"parameters": map[string]any{
				"type": "object",
				"properties": map[string]any{
					"table": map[string]any{"type": "string", "description": "指定表名只返回该表的字段。留空返回所有表的概要"},
				},
			},
		},
	},
	{
		"type": "function",
		"function": map[string]any{
			"name":        "list_pcap_segments",
			"description": "列出本地 PCAP 目录下的已封口段文件，返回文件名、大小、修改时间。供 PCAP 分析工具选择目标文件。",
			"parameters": map[string]any{
				"type": "object",
				"properties": map[string]any{
					"limit": map[string]any{"type": "integer", "description": "最多返回多少个段文件，默认20，按修改时间倒序"},
				},
			},
		},
	},
	// ───── 代码执行工具 ─────────────────────────────────────────────────────
	{
		"type": "function",
		"function": map[string]any{
			"name":        "execute_code",
			"description": "执行 Python 代码进行自定义分析。适合：数据二次计算（统计/聚类/熵分析）、正则提取、base64/hex 解码、IP 地理归属、对 query_clickhouse 或 tshark 结果做后处理。代码在沙盒中运行，可访问 /tmp 和 PCAP 目录。预装库: pandas, numpy, ipaddress, json, re, base64, hashlib, collections, math, statistics。超时30秒，输出上限16KB。",
			"parameters": map[string]any{
				"type": "object",
				"properties": map[string]any{
					"code":    map[string]any{"type": "string", "description": "Python 3 代码。通过 print() 输出结果。可使用标准库和预装第三方库。"},
					"input":   map[string]any{"type": "string", "description": "可选的输入数据（如上一步工具返回的 JSON），代码中通过 import sys; data = sys.stdin.read() 读取"},
					"timeout": map[string]any{"type": "integer", "description": "超时秒数，默认30，上限60"},
				},
				"required": []string{"code"},
			},
		},
	},
	// ───── 可视化工具 ─────────────────────────────────────────────────────
	{
		"type": "function",
		"function": map[string]any{
			"name":        "render_chart",
			"description": "生成图表可视化。将数据渲染为柱状图、折线图、饼图等。用户请求画图或可视化时调用此工具。传入 ECharts option 格式的 JSON 配置。",
			"parameters": map[string]any{
				"type": "object",
				"properties": map[string]any{
					"title":      map[string]any{"type": "string", "description": "图表标题"},
					"chart_type": map[string]any{"type": "string", "enum": []string{"bar", "line", "pie", "scatter"}, "description": "图表类型: bar(柱状图), line(折线图), pie(饼图), scatter(散点图)"},
					"x_data":     map[string]any{"type": "array", "items": map[string]any{"type": "string"}, "description": "X轴标签数组（饼图不需要）"},
					"series": map[string]any{
						"type": "array",
						"items": map[string]any{
							"type": "object",
							"properties": map[string]any{
								"name": map[string]any{"type": "string", "description": "系列名称"},
								"data": map[string]any{"type": "array", "items": map[string]any{"type": "number"}, "description": "数据值数组"},
							},
						},
						"description": "数据系列数组，每个系列包含name和data",
					},
					"y_label": map[string]any{"type": "string", "description": "Y轴标签（可选）"},
				},
				"required": []string{"title", "chart_type", "series"},
			},
		},
	},
}
