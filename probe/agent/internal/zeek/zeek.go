// Package zeek implements offline PCAP analysis using Zeek and ingestion
// of the resulting JSON logs into ClickHouse.
//
// Architecture:
//   - A ticker fires every interval_seconds.
//   - On tick, sealed PCAP segments that haven't been processed are discovered.
//   - Each segment is processed via `zeek -r <segment> <scripts>`.
//   - Resulting JSON logs (conn/dns/http/ssl/files) are parsed and batch-inserted
//     into ClickHouse zeek_* tables.
//   - A marker file (<segment>.zeek-done) prevents reprocessing.
package zeek

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"
)

// Config holds Zeek batch processor configuration.
type Config struct {
	Enabled            bool   `yaml:"enabled"`
	BinPath            string `yaml:"bin_path"`
	ScriptsDir         string `yaml:"scripts_dir"`
	IntervalSeconds    int    `yaml:"interval_seconds"`
	WorkDir            string `yaml:"work_dir"`
	LogFormat          string `yaml:"log_format"`
	MaxSegmentsPerTick int    `yaml:"max_segments_per_tick"`
	RetainLogsDays     int    `yaml:"retain_logs_days"`
}

// LogWriter is the interface the agent store must implement for Zeek ingestion.
type LogWriter interface {
	WriteZeekConn(ctx context.Context, rows []ConnRecord) error
	WriteZeekDNS(ctx context.Context, rows []DNSRecord) error
	WriteZeekHTTP(ctx context.Context, rows []HTTPRecord) error
	WriteZeekSSL(ctx context.Context, rows []SSLRecord) error
	WriteZeekFiles(ctx context.Context, rows []FileRecord) error
}

// Processor is the Zeek batch processor.
type Processor struct {
	cfg      Config
	pcapDir  string
	tenantID string
	probeID  string
	writer   LogWriter
	mu       sync.Mutex
	stop     chan struct{}
}

// NewProcessor creates a new Zeek batch processor.
func NewProcessor(cfg Config, pcapDir, tenantID, probeID string, writer LogWriter) *Processor {
	return &Processor{
		cfg:      cfg,
		pcapDir:  pcapDir,
		tenantID: tenantID,
		probeID:  probeID,
		writer:   writer,
		stop:     make(chan struct{}),
	}
}

// Start begins the periodic Zeek processing loop.
func (p *Processor) Start(ctx context.Context) {
	if !p.cfg.Enabled {
		slog.Info("zeek processor disabled")
		return
	}
	if _, err := exec.LookPath(p.cfg.BinPath); err != nil {
		slog.Warn("zeek binary not found, processor disabled", "path", p.cfg.BinPath, "err", err)
		return
	}

	interval := time.Duration(p.cfg.IntervalSeconds) * time.Second
	if interval <= 0 {
		interval = 5 * time.Minute
	}

	slog.Info("zeek processor started",
		"interval", interval,
		"pcap_dir", p.pcapDir,
		"work_dir", p.cfg.WorkDir,
	)

	go func() {
		ticker := time.NewTicker(interval)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-p.stop:
				return
			case <-ticker.C:
				p.processTick(ctx)
			}
		}
	}()
}

// Stop halts the processor.
func (p *Processor) Stop() {
	close(p.stop)
}

// processTick finds unprocessed PCAP segments and runs Zeek on them.
func (p *Processor) processTick(ctx context.Context) {
	p.mu.Lock()
	defer p.mu.Unlock()

	segments, err := p.findUnprocessedSegments()
	if err != nil {
		slog.Error("zeek: failed to find segments", "err", err)
		return
	}
	if len(segments) == 0 {
		return
	}

	max := p.cfg.MaxSegmentsPerTick
	if max > 0 && len(segments) > max {
		segments = segments[:max]
	}

	slog.Info("zeek: processing segments", "count", len(segments))

	for _, seg := range segments {
		select {
		case <-ctx.Done():
			return
		default:
		}

		if err := p.processSegment(ctx, seg); err != nil {
			slog.Error("zeek: segment processing failed", "segment", filepath.Base(seg), "err", err)
			continue
		}
		// Mark as processed.
		_ = os.WriteFile(seg+".zeek-done", []byte(time.Now().Format(time.RFC3339)), 0644)
	}

	// Cleanup old Zeek work dirs.
	p.cleanupOldLogs()
}

// findUnprocessedSegments returns sealed PCAP files without a .zeek-done marker.
func (p *Processor) findUnprocessedSegments() ([]string, error) {
	entries, err := os.ReadDir(p.pcapDir)
	if err != nil {
		return nil, err
	}

	var segments []string
	for _, e := range entries {
		name := e.Name()
		if !strings.HasSuffix(name, ".pcap") {
			continue
		}
		full := filepath.Join(p.pcapDir, name)
		// Skip if marker exists.
		if _, err := os.Stat(full + ".zeek-done"); err == nil {
			continue
		}
		// Skip if file is still being written (check if .active marker exists).
		if _, err := os.Stat(full + ".active"); err == nil {
			continue
		}
		segments = append(segments, full)
	}

	sort.Strings(segments)
	return segments, nil
}

// processSegment runs Zeek on a single PCAP file and ingests the output.
func (p *Processor) processSegment(ctx context.Context, pcapPath string) error {
	// Create a per-segment work directory.
	segName := strings.TrimSuffix(filepath.Base(pcapPath), ".pcap")
	workDir := filepath.Join(p.cfg.WorkDir, segName)
	if err := os.MkdirAll(workDir, 0755); err != nil {
		return fmt.Errorf("create work dir: %w", err)
	}

	// Run Zeek.
	scriptPath := filepath.Join(p.cfg.ScriptsDir, "local.zeek")
	cmd := exec.CommandContext(ctx, p.cfg.BinPath, "-r", pcapPath, scriptPath)
	cmd.Dir = workDir
	cmd.Env = append(os.Environ(), "ZEEK_LOG_SUFFIX=.log")

	output, err := cmd.CombinedOutput()
	if err != nil {
		return fmt.Errorf("zeek exec: %w (output: %s)", err, string(output))
	}

	// Ingest each log type.
	segment := filepath.Base(pcapPath)
	if err := p.ingestConnLog(ctx, workDir, segment); err != nil {
		slog.Warn("zeek: conn.log ingest failed", "err", err)
	}
	if err := p.ingestDNSLog(ctx, workDir, segment); err != nil {
		slog.Warn("zeek: dns.log ingest failed", "err", err)
	}
	if err := p.ingestHTTPLog(ctx, workDir, segment); err != nil {
		slog.Warn("zeek: http.log ingest failed", "err", err)
	}
	if err := p.ingestSSLLog(ctx, workDir, segment); err != nil {
		slog.Warn("zeek: ssl.log ingest failed", "err", err)
	}
	if err := p.ingestFilesLog(ctx, workDir, segment); err != nil {
		slog.Warn("zeek: files.log ingest failed", "err", err)
	}

	slog.Debug("zeek: segment done", "segment", segment)
	return nil
}

// cleanupOldLogs removes Zeek work directories older than retain_logs_days.
func (p *Processor) cleanupOldLogs() {
	if p.cfg.RetainLogsDays <= 0 {
		return
	}
	cutoff := time.Now().AddDate(0, 0, -p.cfg.RetainLogsDays)
	entries, err := os.ReadDir(p.cfg.WorkDir)
	if err != nil {
		return
	}
	for _, e := range entries {
		if !e.IsDir() {
			continue
		}
		info, err := e.Info()
		if err != nil {
			continue
		}
		if info.ModTime().Before(cutoff) {
			os.RemoveAll(filepath.Join(p.cfg.WorkDir, e.Name()))
		}
	}
}

// ─── Log ingestion helpers ──────────────────────────────────────────────────

func (p *Processor) ingestConnLog(ctx context.Context, dir, segment string) error {
	records, err := parseJSONLog[ConnRecord](filepath.Join(dir, "conn.log"))
	if err != nil {
		return err
	}
	for i := range records {
		records[i].TenantID = p.tenantID
		records[i].ProbeID = p.probeID
		records[i].PcapSegment = segment
	}
	if len(records) == 0 {
		return nil
	}
	return p.writer.WriteZeekConn(ctx, records)
}

func (p *Processor) ingestDNSLog(ctx context.Context, dir, segment string) error {
	records, err := parseJSONLog[DNSRecord](filepath.Join(dir, "dns.log"))
	if err != nil {
		return err
	}
	for i := range records {
		records[i].TenantID = p.tenantID
		records[i].ProbeID = p.probeID
		records[i].PcapSegment = segment
	}
	if len(records) == 0 {
		return nil
	}
	return p.writer.WriteZeekDNS(ctx, records)
}

func (p *Processor) ingestHTTPLog(ctx context.Context, dir, segment string) error {
	records, err := parseJSONLog[HTTPRecord](filepath.Join(dir, "http.log"))
	if err != nil {
		return err
	}
	for i := range records {
		records[i].TenantID = p.tenantID
		records[i].ProbeID = p.probeID
		records[i].PcapSegment = segment
	}
	if len(records) == 0 {
		return nil
	}
	return p.writer.WriteZeekHTTP(ctx, records)
}

func (p *Processor) ingestSSLLog(ctx context.Context, dir, segment string) error {
	records, err := parseJSONLog[SSLRecord](filepath.Join(dir, "ssl.log"))
	if err != nil {
		return err
	}
	for i := range records {
		records[i].TenantID = p.tenantID
		records[i].ProbeID = p.probeID
		records[i].PcapSegment = segment
	}
	if len(records) == 0 {
		return nil
	}
	return p.writer.WriteZeekSSL(ctx, records)
}

func (p *Processor) ingestFilesLog(ctx context.Context, dir, segment string) error {
	records, err := parseJSONLog[FileRecord](filepath.Join(dir, "files.log"))
	if err != nil {
		return err
	}
	for i := range records {
		records[i].TenantID = p.tenantID
		records[i].ProbeID = p.probeID
		records[i].PcapSegment = segment
	}
	if len(records) == 0 {
		return nil
	}
	return p.writer.WriteZeekFiles(ctx, records)
}

// parseJSONLog reads a Zeek JSON log file line by line.
func parseJSONLog[T any](path string) ([]T, error) {
	f, err := os.Open(path)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, nil
		}
		return nil, err
	}
	defer f.Close()

	var records []T
	scanner := bufio.NewScanner(f)
	scanner.Buffer(make([]byte, 1024*1024), 1024*1024)
	for scanner.Scan() {
		line := scanner.Bytes()
		if len(line) == 0 || line[0] == '#' {
			continue
		}
		var r T
		if err := json.Unmarshal(line, &r); err != nil {
			continue // skip malformed lines
		}
		records = append(records, r)
	}
	return records, scanner.Err()
}
