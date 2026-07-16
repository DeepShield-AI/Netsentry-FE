package main

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"netsentry/probe/agent/internal/store"
	"netsentry/tool/llm"
)

// ───── Tool executor: runs tool calls against local queries ──────────────

type pcapToolsConfig struct {
	PcapDir     string // PCAP segment directory
	TsharkBin   string // path to tshark binary
	FlowfeatBin string // path to netsentry-flowfeat binary
	ZeekBin     string // path to zeek binary
	ZeekScripts string // default zeek scripts dir
}

// chatParams holds configurable hyperparameters for the AI chat system.
type chatParams struct {
	MaxRounds       int // max tool-call rounds per request
	MaxOutputChars  int // max output bytes from execute_code
	CodeTimeoutS    int // max seconds for execute_code (cap 120)
	SQLTimeoutS     int // timeout for query_clickhouse
	ToolTimeoutS    int // timeout for PCAP tool commands
	QueryTimeoutS   int // timeout for structured query tools
	MaxSQLRows      int // max rows from query_clickhouse
	StreamChunkSize int // chars per SSE chunk
}

type toolExecutor struct {
	chQuery *store.ClickHouse
	stats   func() statsSnap
	ndpi    func() []map[string]any
	pcap    pcapToolsConfig
	params  chatParams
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
		return te.queryDNSTx(args)
	case "query_http":
		return te.queryHTTPTx(args)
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
	case "analyze_pcap_tshark":
		return te.analyzeTshark(args)
	case "analyze_pcap_flowfeat":
		return te.analyzeFlowfeat(args)
	case "analyze_pcap_zeek":
		return te.analyzeZeek(args)
	case "query_clickhouse":
		return te.queryClickhouse(args)
	case "list_tables":
		return te.listTables(args)
	case "list_pcap_segments":
		return te.listPcapSegments(args)
	case "execute_code":
		return te.executeCode(args)
	case "render_chart":
		return `{"status":"chart_rendered","message":"图表已发送到前端渲染"}`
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

	ctx, cancel := context.WithTimeout(context.Background(), time.Duration(te.params.QueryTimeoutS)*time.Second)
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
			Category: f.Category, Risk: f.NdpiRisk,
		})
	}
	result, _ := json.Marshal(map[string]any{"total": total, "count": len(flows), "flows": summaries})
	return string(result)
}

func (te *toolExecutor) queryDNSTx(args map[string]any) string {
	if te.chQuery == nil {
		return `{"error":"ClickHouse 未连接"}`
	}
	q := store.TxQuery{}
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

	ctx, cancel := context.WithTimeout(context.Background(), time.Duration(te.params.QueryTimeoutS)*time.Second)
	defer cancel()

	txs, total, err := te.chQuery.QueryDNSTx(ctx, q)
	if err != nil {
		return fmt.Sprintf(`{"error":"%s"}`, err.Error())
	}
	result, _ := json.Marshal(map[string]any{"total": total, "count": len(txs), "transactions": txs})
	return string(result)
}

func (te *toolExecutor) queryHTTPTx(args map[string]any) string {
	if te.chQuery == nil {
		return `{"error":"ClickHouse 未连接"}`
	}
	q := store.TxQuery{}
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

	ctx, cancel := context.WithTimeout(context.Background(), time.Duration(te.params.QueryTimeoutS)*time.Second)
	defer cancel()

	txs, total, err := te.chQuery.QueryHTTPTx(ctx, q)
	if err != nil {
		return fmt.Sprintf(`{"error":"%s"}`, err.Error())
	}
	result, _ := json.Marshal(map[string]any{"total": total, "count": len(txs), "transactions": txs})
	return string(result)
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

	ctx, cancel := context.WithTimeout(context.Background(), time.Duration(te.params.QueryTimeoutS)*time.Second)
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
	ctx, cancel := context.WithTimeout(context.Background(), time.Duration(te.params.QueryTimeoutS)*time.Second)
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
		 FROM netsentry.session_flows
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

// ───── PCAP analysis tool executors ──────────────────────────────────────

// resolvePcapFile resolves a PCAP filename or path to a full path.
// If empty, returns the most recent sealed segment.
func (te *toolExecutor) resolvePcapFile(nameOrPath string) (string, error) {
	if nameOrPath == "" {
		// find most recent sealed .pcap in pcapDir
		if te.pcap.PcapDir == "" {
			return "", fmt.Errorf("PCAP 目录未配置")
		}
		return te.latestPcap()
	}
	// absolute path
	if filepath.IsAbs(nameOrPath) {
		if _, err := os.Stat(nameOrPath); err != nil {
			return "", fmt.Errorf("文件不存在: %s", nameOrPath)
		}
		return nameOrPath, nil
	}
	// try as filename under pcapDir (recursive)
	var found string
	_ = filepath.WalkDir(te.pcap.PcapDir, func(path string, d os.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return nil
		}
		if d.Name() == nameOrPath {
			found = path
			return filepath.SkipAll
		}
		return nil
	})
	if found != "" {
		return found, nil
	}
	return "", fmt.Errorf("未找到 PCAP 文件: %s", nameOrPath)
}

func (te *toolExecutor) latestPcap() (string, error) {
	type seg struct {
		path  string
		mtime time.Time
	}
	var segs []seg
	_ = filepath.WalkDir(te.pcap.PcapDir, func(path string, d os.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return nil
		}
		name := d.Name()
		if !strings.HasSuffix(name, ".pcap") || strings.HasSuffix(name, ".active") {
			return nil
		}
		info, err := d.Info()
		if err != nil {
			return nil
		}
		segs = append(segs, seg{path: path, mtime: info.ModTime()})
		return nil
	})
	if len(segs) == 0 {
		return "", fmt.Errorf("PCAP 目录中无已封口段: %s", te.pcap.PcapDir)
	}
	sort.Slice(segs, func(i, j int) bool { return segs[i].mtime.After(segs[j].mtime) })
	return segs[0].path, nil
}

// runToolCmd executes a command with timeout, captures combined output (capped).
func runToolCmd(ctx context.Context, name string, cmdArgs []string, maxOutput int, timeoutS int) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, time.Duration(timeoutS)*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, name, cmdArgs...)
	out, err := cmd.CombinedOutput()
	if len(out) > maxOutput {
		out = append(out[:maxOutput], []byte("\n...(truncated)")...)
	}
	if err != nil {
		return string(out), fmt.Errorf("%s: %w", name, err)
	}
	return string(out), nil
}

func (te *toolExecutor) analyzeTshark(args map[string]any) string {
	if te.pcap.TsharkBin == "" {
		return `{"error":"tshark 未安装。请安装: apt install tshark"}`
	}
	pcapFile, err := te.resolvePcapFile(llm.StringArg(args, "pcap_file", ""))
	if err != nil {
		return fmt.Sprintf(`{"error":"%s"}`, err.Error())
	}

	cmdArgs := []string{"-r", pcapFile, "-n"}

	if bpf := llm.StringArg(args, "bpf_filter", ""); bpf != "" {
		cmdArgs = append(cmdArgs, "-f", bpf)
	}
	if df := llm.StringArg(args, "display_filter", ""); df != "" {
		cmdArgs = append(cmdArgs, "-Y", df)
	}
	if fields := llm.StringArg(args, "fields", ""); fields != "" {
		cmdArgs = append(cmdArgs, "-T", "fields")
		for _, f := range strings.Split(fields, ",") {
			cmdArgs = append(cmdArgs, "-e", strings.TrimSpace(f))
		}
		cmdArgs = append(cmdArgs, "-E", "header=y", "-E", "separator=\t")
	}
	if da := llm.StringArg(args, "decode_as", ""); da != "" {
		cmdArgs = append(cmdArgs, "-d", da)
	}
	maxPkt := llm.IntArg(args, "max_packets", 100)
	cmdArgs = append(cmdArgs, "-c", fmt.Sprintf("%d", maxPkt))

	slog.Info("tshark tool", "cmd", te.pcap.TsharkBin, "args", cmdArgs)
	out, err := runToolCmd(context.Background(), te.pcap.TsharkBin, cmdArgs, 32000, te.params.ToolTimeoutS)
	if err != nil {
		return fmt.Sprintf(`{"error":"tshark 执行失败: %s","partial_output":"%s"}`,
			err.Error(), strings.ReplaceAll(out, `"`, `\"`))
	}

	// Count lines for summary
	lines := strings.Count(out, "\n")
	result, _ := json.Marshal(map[string]any{
		"pcap_file":     filepath.Base(pcapFile),
		"packets_shown": lines,
		"output":        out,
	})
	return string(result)
}

func (te *toolExecutor) analyzeFlowfeat(args map[string]any) string {
	if te.pcap.FlowfeatBin == "" {
		return `{"error":"netsentry-flowfeat 未配置"}`
	}
	pcapFile, err := te.resolvePcapFile(llm.StringArg(args, "pcap_file", ""))
	if err != nil {
		return fmt.Sprintf(`{"error":"%s"}`, err.Error())
	}

	// Create temp output dir
	outDir, err := os.MkdirTemp("", "flowfeat-llm-*")
	if err != nil {
		return fmt.Sprintf(`{"error":"创建临时目录失败: %s"}`, err.Error())
	}
	defer os.RemoveAll(outDir)

	cmdArgs := []string{"-i", pcapFile, "-o", outDir}
	if bpf := llm.StringArg(args, "bpf_filter", ""); bpf != "" {
		cmdArgs = append(cmdArgs, "-f", bpf)
	}
	if proto := llm.StringArg(args, "protocol", ""); proto != "" {
		cmdArgs = append(cmdArgs, "-p", proto)
	}
	if maxPkt := llm.IntArg(args, "max_packets", 0); maxPkt > 0 {
		cmdArgs = append(cmdArgs, "-m", fmt.Sprintf("%d", maxPkt))
	}

	slog.Info("flowfeat tool", "cmd", te.pcap.FlowfeatBin, "args", cmdArgs)
	execOut, err := runToolCmd(context.Background(), te.pcap.FlowfeatBin, cmdArgs, 8000, te.params.ToolTimeoutS)
	if err != nil {
		return fmt.Sprintf(`{"error":"flowfeat 执行失败: %s","output":"%s"}`,
			err.Error(), strings.ReplaceAll(execOut, `"`, `\"`))
	}

	// Read output logs — conn.log is the main output
	var connData string
	connLog := filepath.Join(outDir, "conn.log")
	// flowfeat creates a subdir based on input filename
	if _, err := os.Stat(connLog); os.IsNotExist(err) {
		// scan subdirs
		entries, _ := os.ReadDir(outDir)
		for _, e := range entries {
			if e.IsDir() {
				candidate := filepath.Join(outDir, e.Name(), "conn.log")
				if _, err := os.Stat(candidate); err == nil {
					connLog = candidate
					break
				}
			}
		}
	}
	if data, err := os.ReadFile(connLog); err == nil {
		connData = string(data)
		if len(connData) > 24000 {
			connData = connData[:24000] + "\n...(truncated)"
		}
	}

	result, _ := json.Marshal(map[string]any{
		"pcap_file":   filepath.Base(pcapFile),
		"tool_output": execOut,
		"conn_log":    connData,
	})
	return string(result)
}

func (te *toolExecutor) analyzeZeek(args map[string]any) string {
	if te.pcap.ZeekBin == "" {
		return `{"error":"Zeek 未安装。请配置 zeek.bin_path"}`
	}
	pcapFile, err := te.resolvePcapFile(llm.StringArg(args, "pcap_file", ""))
	if err != nil {
		return fmt.Sprintf(`{"error":"%s"}`, err.Error())
	}

	// Create temp output dir
	outDir, err := os.MkdirTemp("", "zeek-llm-*")
	if err != nil {
		return fmt.Sprintf(`{"error":"创建临时目录失败: %s"}`, err.Error())
	}
	defer os.RemoveAll(outDir)

	cmdArgs := []string{"-r", pcapFile}
	if bpf := llm.StringArg(args, "bpf_filter", ""); bpf != "" {
		cmdArgs = append(cmdArgs, "-f", bpf)
	}
	// Add scripts dir
	if te.pcap.ZeekScripts != "" {
		cmdArgs = append(cmdArgs, te.pcap.ZeekScripts+"/site/local.zeek")
	}
	// Extra user scripts
	if scripts := llm.StringArg(args, "scripts", ""); scripts != "" {
		for _, s := range strings.Split(scripts, ",") {
			cmdArgs = append(cmdArgs, strings.TrimSpace(s))
		}
	}

	slog.Info("zeek tool", "cmd", te.pcap.ZeekBin, "args", cmdArgs)
	cmd := exec.Command(te.pcap.ZeekBin, cmdArgs...)
	cmd.Dir = outDir
	execOut, _ := cmd.CombinedOutput()

	// Read generated logs
	logFilter := llm.StringArg(args, "log_filter", "")
	wantLogs := make(map[string]bool)
	if logFilter != "" {
		for _, l := range strings.Split(logFilter, ",") {
			wantLogs[strings.TrimSpace(l)+".log"] = true
		}
	}

	logs := make(map[string]string)
	entries, _ := os.ReadDir(outDir)
	for _, e := range entries {
		if e.IsDir() || !strings.HasSuffix(e.Name(), ".log") {
			continue
		}
		if len(wantLogs) > 0 && !wantLogs[e.Name()] {
			continue
		}
		data, err := readLogHead(filepath.Join(outDir, e.Name()), 200)
		if err == nil && data != "" {
			logs[e.Name()] = data
		}
	}

	result, _ := json.Marshal(map[string]any{
		"pcap_file":   filepath.Base(pcapFile),
		"zeek_output": string(execOut),
		"logs":        logs,
	})
	return string(result)
}

// readLogHead reads up to maxLines from a file, skipping comment lines.
func readLogHead(path string, maxLines int) (string, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer f.Close()

	var sb strings.Builder
	scanner := bufio.NewScanner(f)
	n := 0
	for scanner.Scan() && n < maxLines {
		line := scanner.Text()
		if strings.HasPrefix(line, "#") {
			continue
		}
		sb.WriteString(line)
		sb.WriteByte('\n')
		n++
	}
	if n >= maxLines {
		sb.WriteString("...(truncated)\n")
	}
	return sb.String(), nil
}

// ───── SQL & 元数据工具 ──────────────────────────────────────────────────

func (te *toolExecutor) queryClickhouse(args map[string]any) string {
	if te.chQuery == nil {
		return `{"error":"ClickHouse 未连接"}`
	}
	sql := llm.StringArg(args, "sql", "")
	if sql == "" {
		return `{"error":"sql 参数必填"}`
	}
	maxRows := llm.IntArg(args, "max_rows", 50)
	if maxRows > te.params.MaxSQLRows {
		maxRows = te.params.MaxSQLRows
	}

	ctx, cancel := context.WithTimeout(context.Background(), time.Duration(te.params.SQLTimeoutS)*time.Second)
	defer cancel()

	slog.Info("query_clickhouse tool", "sql", sql, "max_rows", maxRows)
	rows, err := te.chQuery.RawQuery(ctx, sql, maxRows)
	if err != nil {
		return fmt.Sprintf(`{"error":"SQL 执行失败: %s"}`, err.Error())
	}

	result, _ := json.Marshal(map[string]any{
		"row_count": len(rows),
		"rows":      rows,
	})
	// Truncate if too large for LLM context
	s := string(result)
	if len(s) > 32000 {
		s = s[:32000] + `..."(truncated)"}`
	}
	return s
}

func (te *toolExecutor) listTables(args map[string]any) string {
	if te.chQuery == nil {
		return `{"error":"ClickHouse 未连接"}`
	}
	table := llm.StringArg(args, "table", "")

	ctx, cancel := context.WithTimeout(context.Background(), time.Duration(te.params.SQLTimeoutS)*time.Second)
	defer cancel()

	if table != "" {
		// Return columns for a specific table
		rows, err := te.chQuery.RawQuery(ctx,
			fmt.Sprintf("DESCRIBE TABLE netsentry.%s", table), 200)
		if err != nil {
			return fmt.Sprintf(`{"error":"查询表结构失败: %s"}`, err.Error())
		}
		result, _ := json.Marshal(map[string]any{
			"table":   table,
			"columns": rows,
		})
		return string(result)
	}

	// List all tables with row counts
	rows, err := te.chQuery.RawQuery(ctx,
		"SELECT name, total_rows, total_bytes FROM system.tables WHERE database = 'netsentry' ORDER BY name", 100)
	if err != nil {
		return fmt.Sprintf(`{"error":"查询表列表失败: %s"}`, err.Error())
	}
	result, _ := json.Marshal(map[string]any{
		"database": "netsentry",
		"tables":   rows,
	})
	return string(result)
}

func (te *toolExecutor) listPcapSegments(args map[string]any) string {
	if te.pcap.PcapDir == "" {
		return `{"error":"PCAP 目录未配置"}`
	}
	limit := llm.IntArg(args, "limit", 20)

	type segInfo struct {
		Name    string `json:"name"`
		Size    int64  `json:"size_bytes"`
		ModTime string `json:"mod_time"`
	}
	var segs []segInfo

	_ = filepath.WalkDir(te.pcap.PcapDir, func(path string, d os.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return nil
		}
		name := d.Name()
		if !strings.HasSuffix(name, ".pcap") || strings.HasSuffix(name, ".active") {
			return nil
		}
		info, err := d.Info()
		if err != nil {
			return nil
		}
		segs = append(segs, segInfo{
			Name:    name,
			Size:    info.Size(),
			ModTime: info.ModTime().Format(time.RFC3339),
		})
		return nil
	})

	// Sort by mod time descending
	sort.Slice(segs, func(i, j int) bool { return segs[i].ModTime > segs[j].ModTime })
	if len(segs) > limit {
		segs = segs[:limit]
	}

	result, _ := json.Marshal(map[string]any{
		"pcap_dir":    te.pcap.PcapDir,
		"total_found": len(segs),
		"segments":    segs,
	})
	return string(result)
}

// ───── 代码执行工具 ──────────────────────────────────────────────────────

func (te *toolExecutor) executeCode(args map[string]any) string {
	code := llm.StringArg(args, "code", "")
	if code == "" {
		return `{"error":"code 参数不能为空"}`
	}

	// Timeout: default from config, cap at config max (or 120s hard ceiling)
	defaultTimeout := te.params.CodeTimeoutS
	if defaultTimeout <= 0 {
		defaultTimeout = 30
	}
	maxTimeout := defaultTimeout * 2
	if maxTimeout > 120 {
		maxTimeout = 120
	}
	timeout := llm.IntArg(args, "timeout", defaultTimeout)
	if timeout <= 0 {
		timeout = defaultTimeout
	}
	if timeout > maxTimeout {
		timeout = maxTimeout
	}

	// Optional stdin input
	input := llm.StringArg(args, "input", "")

	// Create temp script file
	tmpFile, err := os.CreateTemp("", "netsentry-code-*.py")
	if err != nil {
		return fmt.Sprintf(`{"error":"创建临时文件失败: %s"}`, err.Error())
	}
	defer os.Remove(tmpFile.Name())

	if _, err := tmpFile.WriteString(code); err != nil {
		tmpFile.Close()
		return fmt.Sprintf(`{"error":"写入代码失败: %s"}`, err.Error())
	}
	tmpFile.Close()

	// Execute with timeout
	ctx, cancel := context.WithTimeout(context.Background(), time.Duration(timeout)*time.Second)
	defer cancel()

	cmd := exec.CommandContext(ctx, "python3", tmpFile.Name())
	if input != "" {
		cmd.Stdin = strings.NewReader(input)
	}
	// Restrict environment
	cmd.Env = []string{
		"PATH=/usr/local/bin:/usr/bin:/bin",
		"HOME=/tmp",
		"PYTHONIOENCODING=utf-8",
		"LANG=en_US.UTF-8",
	}
	// Allow reading PCAP dir if configured
	if te.pcap.PcapDir != "" {
		cmd.Env = append(cmd.Env, "PCAP_DIR="+te.pcap.PcapDir)
	}

	out, err := cmd.CombinedOutput()

	// Cap output
	maxOutput := te.params.MaxOutputChars
	if maxOutput <= 0 {
		maxOutput = 16384
	}
	if len(out) > maxOutput {
		out = append(out[:maxOutput], []byte(fmt.Sprintf("\n...(output truncated at %dB)", maxOutput))...)
	}

	if err != nil {
		if ctx.Err() == context.DeadlineExceeded {
			return fmt.Sprintf(`{"error":"代码执行超时 (%ds)","partial_output":"%s"}`,
				timeout, strings.ReplaceAll(string(out), `"`, `\"`))
		}
		// Return error + any output (e.g. traceback)
		result, _ := json.Marshal(map[string]any{
			"error":  "执行失败: " + err.Error(),
			"output": string(out),
		})
		return string(result)
	}

	slog.Info("execute_code: success", "output_len", len(out))
	result, _ := json.Marshal(map[string]any{
		"status": "success",
		"output": string(out),
	})
	return string(result)
}

// ───── Chat HTTP handler ─────────────────────────────────────────────────

func chatHandler(chQuery *store.ClickHouse, statsSnapper func() statsSnap, ndpiSnapper func() []map[string]any, getLLMConfig func() llm.Config, pcapCfg pcapToolsConfig, params chatParams) http.HandlerFunc {
	executor := &toolExecutor{
		chQuery: chQuery,
		stats:   statsSnapper,
		ndpi:    ndpiSnapper,
		pcap:    pcapCfg,
		params:  params,
	}

	return func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			writeJSON(w, http.StatusMethodNotAllowed, map[string]string{"error": "POST required"})
			return
		}

		var req struct {
			Messages []llm.Message `json:"messages"`
			Stream   bool          `json:"stream"`
			Model    string        `json:"model,omitempty"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid JSON: " + err.Error()})
			return
		}

		cfg := getLLMConfig()
		if req.Model != "" {
			cfg.Model = req.Model
		}
		if cfg.Endpoint == "" {
			writeJSON(w, http.StatusServiceUnavailable, map[string]string{
				"error": "LLM 未配置。请在 config.yaml 中设置 llm.endpoint",
			})
			return
		}

		// SSE streaming mode
		if req.Stream {
			handleChatStream(w, r, cfg, req.Messages, executor)
			return
		}

		// Prepend system message
		messages := make([]llm.Message, 0, len(req.Messages)+1)
		messages = append(messages, llm.Message{Role: "system", Content: llm.SystemPrompt})
		messages = append(messages, req.Messages...)

		// Tool loop: call LLM → if tool_calls → execute → feed back → repeat
		maxRounds := executor.params.MaxRounds
		var finalContent string
		for round := 0; round < maxRounds; round++ {
			slog.Info("chat: LLM call", "round", round, "endpoint", cfg.Endpoint, "model", cfg.Model)
			resp, err := llm.Call(cfg, messages, llm.Schemas())
			if err != nil {
				slog.Error("chat: LLM call failed", "err", err, "round", round)
				writeJSON(w, http.StatusBadGateway, map[string]string{"error": "LLM 调用失败: " + err.Error()})
				return
			}

			if len(resp.Choices) == 0 {
				slog.Error("chat: LLM returned empty choices", "round", round)
				writeJSON(w, http.StatusBadGateway, map[string]string{"error": "LLM 返回空响应"})
				return
			}

			assistantMsg := resp.Choices[0].Message
			slog.Info("chat: LLM response",
				"round", round,
				"content_len", len(assistantMsg.Content),
				"tool_calls", len(assistantMsg.ToolCalls),
				"finish_reason", resp.Choices[0].FinishReason)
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
				slog.Info("chat: tool result", "tool", tc.Function.Name, "result_len", len(result))
				messages = append(messages, llm.Message{
					Role:       "tool",
					Content:    result,
					ToolCallID: tc.ID,
				})
			}
		}

		// If loop exhausted without final answer, force one last call without tools
		if finalContent == "" {
			slog.Info("chat: forcing final response (max rounds exhausted)")
			messages = append(messages, llm.Message{
				Role:    "user",
				Content: "请根据已收集的工具结果，直接给出最终分析总结。不要再调用工具。",
			})
			resp, err := llm.Call(cfg, messages, nil)
			if err == nil && len(resp.Choices) > 0 {
				finalContent = resp.Choices[0].Message.Content
			}
		}

		writeJSON(w, http.StatusOK, map[string]any{
			"content": finalContent,
		})
	}
}

// handleChatStream implements SSE streaming for the chat tool loop.
// Events:
//   - {"type":"tool_start","tool":"name","args":"..."}
//   - {"type":"tool_done","tool":"name","result_len":N}
//   - {"type":"delta","content":"..."} (streamed LLM tokens)
//   - {"type":"done"}
//   - {"type":"error","message":"..."}
func handleChatStream(w http.ResponseWriter, r *http.Request, cfg llm.Config, userMessages []llm.Message, executor *toolExecutor) {
	flusher, ok := w.(http.Flusher)
	if !ok {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "streaming not supported"})
		return
	}

	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("Connection", "keep-alive")
	w.Header().Set("X-Accel-Buffering", "no")
	w.WriteHeader(http.StatusOK)
	flusher.Flush()

	sendSSE := func(data any) {
		b, _ := json.Marshal(data)
		fmt.Fprintf(w, "data: %s\n\n", b)
		flusher.Flush()
	}

	messages := make([]llm.Message, 0, len(userMessages)+1)
	messages = append(messages, llm.Message{Role: "system", Content: llm.SystemPrompt})
	messages = append(messages, userMessages...)

	sendSSE(map[string]string{"type": "thinking", "content": "正在分析问题..."})

	// Token usage tracking
	var totalPrompt, totalCompletion, totalTokens int
	// Extract username from first user message for audit
	auditQuestion := ""
	auditUser := "anonymous"
	if len(userMessages) > 0 {
		auditQuestion = userMessages[len(userMessages)-1].Content
		if len(auditQuestion) > 200 {
			auditQuestion = auditQuestion[:200]
		}
	}
	if r.URL.Query().Get("user") != "" {
		auditUser = r.URL.Query().Get("user")
	}

	maxRounds := executor.params.MaxRounds
	for round := 0; round < maxRounds; round++ {
		resp, err := llm.Call(cfg, messages, llm.Schemas())
		if err != nil {
			sendSSE(map[string]string{"type": "error", "message": "LLM 调用失败: " + err.Error()})
			return
		}
		if len(resp.Choices) == 0 {
			sendSSE(map[string]string{"type": "error", "message": "LLM 返回空响应"})
			return
		}

		// Accumulate token usage
		totalPrompt += resp.Usage.PromptTokens
		totalCompletion += resp.Usage.CompletionTokens
		totalTokens += resp.Usage.TotalTokens

		assistantMsg := resp.Choices[0].Message
		messages = append(messages, assistantMsg)

		if len(assistantMsg.ToolCalls) == 0 {
			sendSSE(map[string]string{"type": "thinking", "content": "正在生成回答..."})
			streamContent(w, flusher, assistantMsg.Content, executor.params.StreamChunkSize)
			sendSSE(map[string]any{
				"type":              "done",
				"prompt_tokens":     totalPrompt,
				"completion_tokens": totalCompletion,
				"total_tokens":      totalTokens,
			})
			RecordTokenUsage(auditUser, cfg.APIKey, auditQuestion, round+1, totalPrompt, totalCompletion, totalTokens)
			return
		}

		// Send intermediate thinking if the assistant provided reasoning content
		if assistantMsg.Content != "" {
			sendSSE(map[string]string{"type": "thought", "content": assistantMsg.Content})
		}

		// Execute tools with progress events
		for _, tc := range assistantMsg.ToolCalls {
			toolDesc := describeToolCall(tc.Function.Name, tc.Function.Arguments)
			sendSSE(map[string]any{"type": "tool_start", "tool": tc.Function.Name, "args": tc.Function.Arguments, "desc": toolDesc})
			result := executor.execute(tc.Function.Name, tc.Function.Arguments)
			// Send truncated result preview for thinking display
			preview := result
			if len(preview) > 500 {
				preview = preview[:500] + "..."
			}
			sendSSE(map[string]any{"type": "tool_done", "tool": tc.Function.Name, "result_len": len(result), "preview": preview})
			// Emit chart event for render_chart tool
			if tc.Function.Name == "render_chart" {
				sendSSE(map[string]any{"type": "chart", "config": tc.Function.Arguments})
			}
			messages = append(messages, llm.Message{
				Role:       "tool",
				Content:    result,
				ToolCallID: tc.ID,
			})
		}
	}

	// Exhausted rounds — force final answer
	sendSSE(map[string]string{"type": "thinking", "content": "正在生成最终总结..."})
	messages = append(messages, llm.Message{
		Role:    "user",
		Content: "请根据已收集的工具结果，直接给出最终分析总结。不要再调用工具。",
	})
	resp, err := llm.Call(cfg, messages, nil)
	if err == nil && len(resp.Choices) > 0 {
		totalPrompt += resp.Usage.PromptTokens
		totalCompletion += resp.Usage.CompletionTokens
		totalTokens += resp.Usage.TotalTokens
		streamContent(w, flusher, resp.Choices[0].Message.Content, executor.params.StreamChunkSize)
	}
	sendSSE(map[string]any{
		"type":              "done",
		"prompt_tokens":     totalPrompt,
		"completion_tokens": totalCompletion,
		"total_tokens":      totalTokens,
	})
	RecordTokenUsage(auditUser, cfg.APIKey, auditQuestion, maxRounds, totalPrompt, totalCompletion, totalTokens)
}

// describeToolCall returns a human-readable description of a tool invocation.
func describeToolCall(name, argsJSON string) string {
	var args map[string]any
	if argsJSON != "" {
		_ = json.Unmarshal([]byte(argsJSON), &args)
	}
	switch name {
	case "query_sessions":
		return "查询网络会话记录"
	case "query_dns":
		return "查询 DNS 解析历史"
	case "query_http":
		return "查询 HTTP 请求历史"
	case "query_alerts":
		desc := "查询安全告警"
		if level, ok := args["level"].(string); ok {
			desc += " (级别: " + level + ")"
		}
		return desc
	case "get_top_talkers":
		desc := "获取流量 Top 排名"
		if field, ok := args["field"].(string); ok {
			desc += " (字段: " + field + ")"
		}
		return desc
	case "get_protocol_stats":
		return "获取协议分布统计"
	case "get_traffic_stats":
		return "获取实时流量概览"
	case "get_risk_flows":
		return "获取风险流量记录"
	case "query_clickhouse":
		if sql, ok := args["sql"].(string); ok {
			// Extract first meaningful part
			if len(sql) > 100 {
				sql = sql[:100] + "..."
			}
			return "执行 SQL 查询: " + sql
		}
		return "执行 ClickHouse SQL 查询"
	case "list_tables":
		if tbl, ok := args["table"].(string); ok && tbl != "" {
			return "查看表结构: " + tbl
		}
		return "列出数据库表结构"
	case "analyze_pcap_tshark":
		return "使用 TShark 分析 PCAP 文件"
	case "analyze_pcap_flowfeat":
		return "提取流量特征 (FlowFeat)"
	case "analyze_pcap_zeek":
		return "使用 Zeek 进行协议分析"
	case "list_pcap_segments":
		return "列出 PCAP 文件段"
	case "execute_code":
		if code, ok := args["code"].(string); ok {
			lines := strings.Count(code, "\n") + 1
			return fmt.Sprintf("执行 Python 代码 (%d 行)", lines)
		}
		return "执行 Python 分析代码"
	case "render_chart":
		if title, ok := args["title"].(string); ok {
			return "生成图表: " + title
		}
		return "生成可视化图表"
	default:
		return "调用 " + name
	}
}

// streamContent sends content in small chunks as SSE delta events for
// progressive rendering in the browser.
func streamContent(w http.ResponseWriter, flusher http.Flusher, content string, chunkSize int) {
	if content == "" {
		return
	}
	if chunkSize <= 0 {
		chunkSize = 80
	}
	runes := []rune(content)
	for i := 0; i < len(runes); i += chunkSize {
		end := i + chunkSize
		if end > len(runes) {
			end = len(runes)
		}
		chunk := string(runes[i:end])
		b, _ := json.Marshal(map[string]string{"type": "delta", "content": chunk})
		fmt.Fprintf(w, "data: %s\n\n", b)
		flusher.Flush()
	}
}
