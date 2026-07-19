// Package results implements periodic ingestion of results files (IOC hits,
// Suricata eve.json) into ClickHouse and file retention (cleanup of old
// time-based directories beyond the configured retention window).
//
// Architecture:
//   - A single goroutine wakes every IntervalSeconds (default 60s)
//   - It walks results/ioc_hits/ and results/suricata/ time-based subdirs
//   - For each file, it tracks the last-read byte offset (in memory) and
//     reads only new lines appended since last sync
//   - New lines are batch-inserted into the corresponding ClickHouse table
//   - After sync, directories older than RetentionDays are removed
package results

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/ClickHouse/clickhouse-go/v2"
	"github.com/ClickHouse/clickhouse-go/v2/lib/driver"
)

// Config for the results syncer.
type Config struct {
	Enabled         bool
	IntervalSeconds int
	RetentionDays   int
	ResultsDir      string // base results directory (e.g. /home/ubuntu/NetSentry/results)
	DSN             string // ClickHouse DSN
	TenantID        string
	ProbeID         string
}

// Syncer manages periodic ingestion and cleanup of results files.
type Syncer struct {
	cfg     Config
	log     *slog.Logger
	conn    driver.Conn
	offsets map[string]int64 // file path → last read offset
}

// New creates a new Syncer. Call Run() to start the background loop.
func New(cfg Config, log *slog.Logger) *Syncer {
	return &Syncer{
		cfg:     cfg,
		log:     log,
		offsets: make(map[string]int64),
	}
}

// Run starts the sync loop. Blocks until ctx is cancelled.
func (s *Syncer) Run(ctx context.Context) {
	if !s.cfg.Enabled {
		return
	}

	// Connect to ClickHouse
	if err := s.connect(); err != nil {
		s.log.Error("results_syncer: failed to connect to ClickHouse", "err", err)
		return
	}
	defer s.conn.Close()

	// Ensure tables exist
	s.ensureTables(ctx)

	interval := time.Duration(s.cfg.IntervalSeconds) * time.Second
	if interval <= 0 {
		interval = 60 * time.Second
	}

	ticker := time.NewTicker(interval)
	defer ticker.Stop()

	s.log.Info("results_syncer: started",
		"interval", interval,
		"retention_days", s.cfg.RetentionDays,
		"results_dir", s.cfg.ResultsDir)

	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			s.syncOnce(ctx)
			s.cleanupOld()
		}
	}
}

func (s *Syncer) connect() error {
	opts, err := clickhouse.ParseDSN(s.cfg.DSN)
	if err != nil {
		return fmt.Errorf("parse DSN: %w", err)
	}
	conn, err := clickhouse.Open(opts)
	if err != nil {
		return fmt.Errorf("open: %w", err)
	}
	s.conn = conn
	return nil
}

func (s *Syncer) ensureTables(ctx context.Context) {
	ddlIOC := `CREATE TABLE IF NOT EXISTS netsentry.ioc_hits (
		tenant_id      LowCardinality(String),
		probe_id       LowCardinality(String),
		timestamp      DateTime64(3) CODEC(Delta, ZSTD(3)),
		src_ip         String,
		dst_ip         String,
		src_port       UInt16,
		dst_port       UInt16,
		protocol       LowCardinality(String),
		indicator      String,
		indicator_type LowCardinality(String),
		category       LowCardinality(String),
		confidence     Float32,
		sources        Array(String),
		domain         String,
		url            String,
		details        String
	) ENGINE = MergeTree
	PARTITION BY (tenant_id, toYYYYMM(timestamp))
	ORDER BY (tenant_id, probe_id, timestamp, indicator)
	TTL toDateTime(timestamp) + INTERVAL 180 DAY`

	ddlEve := `CREATE TABLE IF NOT EXISTS netsentry.suricata_events (
		tenant_id      LowCardinality(String),
		probe_id       LowCardinality(String),
		timestamp      DateTime64(3) CODEC(Delta, ZSTD(3)),
		event_type     LowCardinality(String),
		src_ip         String,
		src_port       UInt16,
		dst_ip         String,
		dst_port       UInt16,
		protocol       LowCardinality(String),
		alert_action   LowCardinality(String),
		alert_gid      UInt32,
		alert_sid      UInt32,
		alert_rev      UInt32,
		alert_severity UInt8,
		alert_category LowCardinality(String),
		alert_signature String,
		raw_json       String
	) ENGINE = MergeTree
	PARTITION BY (tenant_id, toYYYYMM(timestamp))
	ORDER BY (tenant_id, probe_id, timestamp, event_type)
	TTL toDateTime(timestamp) + INTERVAL 180 DAY`

	if err := s.conn.Exec(ctx, ddlIOC); err != nil {
		s.log.Warn("results_syncer: create ioc_hits table", "err", err)
	}
	if err := s.conn.Exec(ctx, ddlEve); err != nil {
		s.log.Warn("results_syncer: create suricata_events table", "err", err)
	}
}

func (s *Syncer) syncOnce(ctx context.Context) {
	// Sync IOC hits
	iocDir := filepath.Join(s.cfg.ResultsDir, "ioc_hits")
	s.syncDir(ctx, iocDir, "ioc_hits.jsonl", s.insertIOCHits)

	// Sync Suricata eve.json
	sureDir := filepath.Join(s.cfg.ResultsDir, "suricata")
	s.syncDir(ctx, sureDir, "eve.json", s.insertEveEvents)
}

// syncDir walks the time-based subdirectories looking for `filename`,
// reads new lines from each, and calls insertFn to batch-insert them.
func (s *Syncer) syncDir(ctx context.Context, baseDir, filename string, insertFn func(context.Context, [][]byte)) {
	// Walk YYYY-MM-DD/HH/ subdirs
	entries, err := os.ReadDir(baseDir)
	if err != nil {
		return
	}
	for _, dayEntry := range entries {
		if !dayEntry.IsDir() {
			// Also handle flat files (legacy, e.g. old ioc_hits.jsonl in base)
			if dayEntry.Name() == filename {
				path := filepath.Join(baseDir, filename)
				s.readNewLines(ctx, path, insertFn)
			}
			continue
		}
		dayDir := filepath.Join(baseDir, dayEntry.Name())
		hourEntries, err := os.ReadDir(dayDir)
		if err != nil {
			continue
		}
		for _, hourEntry := range hourEntries {
			if !hourEntry.IsDir() {
				continue
			}
			path := filepath.Join(dayDir, hourEntry.Name(), filename)
			s.readNewLines(ctx, path, insertFn)
		}
	}
}

func (s *Syncer) readNewLines(ctx context.Context, path string, insertFn func(context.Context, [][]byte)) {
	info, err := os.Stat(path)
	if err != nil {
		return
	}
	offset := s.offsets[path]
	if info.Size() <= offset {
		return // no new data
	}

	f, err := os.Open(path)
	if err != nil {
		return
	}
	defer f.Close()

	if offset > 0 {
		if _, err := f.Seek(offset, 0); err != nil {
			return
		}
	}

	var lines [][]byte
	scanner := bufio.NewScanner(f)
	scanner.Buffer(make([]byte, 256*1024), 256*1024)
	for scanner.Scan() {
		line := scanner.Bytes()
		if len(line) == 0 {
			continue
		}
		cp := make([]byte, len(line))
		copy(cp, line)
		lines = append(lines, cp)
	}

	// Update offset to current file position
	newOffset, _ := f.Seek(0, 1) // current position after scanning
	if newOffset == 0 {
		newOffset = info.Size()
	}
	s.offsets[path] = newOffset

	if len(lines) > 0 {
		insertFn(ctx, lines)
	}
}

// ── IOC Hits insertion ──────────────────────────────────────────────────────

func (s *Syncer) insertIOCHits(ctx context.Context, lines [][]byte) {
	batch, err := s.conn.PrepareBatch(ctx, `INSERT INTO netsentry.ioc_hits (
		tenant_id, probe_id, timestamp, src_ip, dst_ip, src_port, dst_port,
		protocol, indicator, indicator_type, category, confidence, sources, domain, url, details
	)`)
	if err != nil {
		s.log.Warn("results_syncer: prepare ioc_hits batch", "err", err)
		return
	}

	count := 0
	for _, line := range lines {
		var rec map[string]any
		if err := json.Unmarshal(line, &rec); err != nil {
			continue
		}

		ts := parseTimestamp(rec, "ts")
		srcIP := getString(rec, "src_ip")
		dstIP := getString(rec, "dst_ip")
		srcPort := getUint16(rec, "src_port")
		dstPort := getUint16(rec, "dst_port")
		proto := getString(rec, "protocol")
		indicator := getString(rec, "indicator")
		iocType := getString(rec, "type")
		category := getString(rec, "category")
		confidence := getFloat32(rec, "confidence")
		sources := getStringArray(rec, "sources")
		domain := getString(rec, "domain")
		url := getString(rec, "url")
		details := string(line)

		if err := batch.Append(
			s.cfg.TenantID, s.cfg.ProbeID, ts,
			srcIP, dstIP, srcPort, dstPort, proto,
			indicator, iocType, category, confidence, sources,
			domain, url, details,
		); err != nil {
			continue
		}
		count++
	}

	if count > 0 {
		if err := batch.Send(); err != nil {
			s.log.Warn("results_syncer: send ioc_hits batch", "err", err, "rows", count)
		} else {
			s.log.Info("results_syncer: ingested ioc_hits", "rows", count)
		}
	}
}

// ── Suricata eve.json insertion ─────────────────────────────────────────────

func (s *Syncer) insertEveEvents(ctx context.Context, lines [][]byte) {
	batch, err := s.conn.PrepareBatch(ctx, `INSERT INTO netsentry.suricata_events (
		tenant_id, probe_id, timestamp, event_type, src_ip, src_port,
		dst_ip, dst_port, protocol, alert_action, alert_gid, alert_sid,
		alert_rev, alert_severity, alert_category, alert_signature, raw_json
	)`)
	if err != nil {
		s.log.Warn("results_syncer: prepare suricata_events batch", "err", err)
		return
	}

	count := 0
	for _, line := range lines {
		var rec map[string]any
		if err := json.Unmarshal(line, &rec); err != nil {
			continue
		}

		ts := parseEveTimestamp(rec)
		eventType := getString(rec, "event_type")
		srcIP := getString(rec, "src_ip")
		srcPort := getUint16(rec, "src_port")
		dstIP := getString(rec, "dest_ip")
		dstPort := getUint16(rec, "dest_port")
		proto := getString(rec, "proto")

		var action, category, signature string
		var gid, sid, rev uint32
		var severity uint8

		if alertObj, ok := rec["alert"].(map[string]any); ok {
			action = getString(alertObj, "action")
			gid = getUint32(alertObj, "gid")
			sid = getUint32(alertObj, "signature_id")
			rev = getUint32(alertObj, "rev")
			severity = uint8(getUint32(alertObj, "severity"))
			category = getString(alertObj, "category")
			signature = getString(alertObj, "signature")
		}

		if err := batch.Append(
			s.cfg.TenantID, s.cfg.ProbeID, ts, eventType,
			srcIP, srcPort, dstIP, dstPort, proto,
			action, gid, sid, rev, severity, category, signature,
			string(line),
		); err != nil {
			continue
		}
		count++
	}

	if count > 0 {
		if err := batch.Send(); err != nil {
			s.log.Warn("results_syncer: send suricata_events batch", "err", err, "rows", count)
		} else {
			s.log.Info("results_syncer: ingested suricata_events", "rows", count)
		}
	}
}

// ── File retention cleanup ──────────────────────────────────────────────────

func (s *Syncer) cleanupOld() {
	if s.cfg.RetentionDays <= 0 {
		return
	}
	cutoff := time.Now().AddDate(0, 0, -s.cfg.RetentionDays)
	cutoffDate := cutoff.Format("2006-01-02")

	for _, subdir := range []string{"ioc_hits", "suricata"} {
		baseDir := filepath.Join(s.cfg.ResultsDir, subdir)
		entries, err := os.ReadDir(baseDir)
		if err != nil {
			continue
		}

		// Collect date directories and sort them
		var dateDirs []string
		for _, e := range entries {
			if !e.IsDir() {
				continue
			}
			// Validate it looks like a date directory (YYYY-MM-DD)
			if len(e.Name()) == 10 && e.Name()[4] == '-' && e.Name()[7] == '-' {
				dateDirs = append(dateDirs, e.Name())
			}
		}
		sort.Strings(dateDirs)

		for _, d := range dateDirs {
			if d < cutoffDate {
				dirPath := filepath.Join(baseDir, d)
				if err := os.RemoveAll(dirPath); err != nil {
					s.log.Warn("results_syncer: cleanup failed", "dir", dirPath, "err", err)
				} else {
					s.log.Info("results_syncer: cleaned old results", "dir", dirPath)
					// Remove tracked offsets for deleted files
					for k := range s.offsets {
						if strings.HasPrefix(k, dirPath) {
							delete(s.offsets, k)
						}
					}
				}
			}
		}
	}
}

// ── Helper functions ────────────────────────────────────────────────────────

func parseTimestamp(rec map[string]any, key string) time.Time {
	if v, ok := rec[key]; ok {
		switch t := v.(type) {
		case string:
			if ts, err := time.Parse(time.RFC3339Nano, t); err == nil {
				return ts
			}
			if ts, err := time.Parse("2006-01-02T15:04:05.000000", t); err == nil {
				return ts
			}
		case float64:
			sec := int64(t)
			nsec := int64((t - float64(sec)) * 1e9)
			return time.Unix(sec, nsec)
		}
	}
	return time.Now()
}

func parseEveTimestamp(rec map[string]any) time.Time {
	if v, ok := rec["timestamp"]; ok {
		if s, ok := v.(string); ok {
			// Suricata format: "2024-01-15T10:30:45.123456+0800"
			for _, layout := range []string{
				"2006-01-02T15:04:05.999999-0700",
				"2006-01-02T15:04:05.999999Z0700",
				"2006-01-02T15:04:05.999999Z",
				time.RFC3339Nano,
			} {
				if ts, err := time.Parse(layout, s); err == nil {
					return ts
				}
			}
		}
	}
	return time.Now()
}

func getString(m map[string]any, key string) string {
	if v, ok := m[key]; ok {
		if s, ok := v.(string); ok {
			return s
		}
	}
	return ""
}

func getUint16(m map[string]any, key string) uint16 {
	if v, ok := m[key]; ok {
		if f, ok := v.(float64); ok {
			return uint16(f)
		}
	}
	return 0
}

func getUint32(m map[string]any, key string) uint32 {
	if v, ok := m[key]; ok {
		if f, ok := v.(float64); ok {
			return uint32(f)
		}
	}
	return 0
}

func getFloat32(m map[string]any, key string) float32 {
	if v, ok := m[key]; ok {
		if f, ok := v.(float64); ok {
			return float32(f)
		}
	}
	return 0
}

func getStringArray(m map[string]any, key string) []string {
	if v, ok := m[key]; ok {
		if arr, ok := v.([]any); ok {
			out := make([]string, 0, len(arr))
			for _, item := range arr {
				if s, ok := item.(string); ok {
					out = append(out, s)
				}
			}
			return out
		}
	}
	return nil
}
