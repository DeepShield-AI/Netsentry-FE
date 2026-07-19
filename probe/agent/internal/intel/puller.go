package intel

import (
	"bufio"
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"sync"
	"time"

	"github.com/ClickHouse/clickhouse-go/v2/lib/driver"
)

// PullerConfig configures the IOC puller.
type PullerConfig struct {
	ServerURL        string
	APIKey           string
	AgentID          uint32
	OrgID            uint16
	DataDir          string // local data dir, e.g. /var/lib/netsentry/intel
	RulesDir         string // rules root dir, e.g. /var/lib/netsentry/rules (subdirs: ip, dns, url, certificate, suricata)
	Interval         time.Duration
	SuricataRulesDir string // e.g. /opt/suricata/var/lib/suricata/rules
}

// PulledIOC is a single IOC entry from the server.
type PulledIOC struct {
	Indicator     string   `json:"indicator"`
	Type          string   `json:"type"`
	Sources       []string `json:"sources"`
	ThreatType    string   `json:"threat_type"`
	MalwareFamily string   `json:"malware_family"`
	Confidence    float32  `json:"confidence"`
	FirstSeen     int64    `json:"first_seen"`
	LastSeen      int64    `json:"last_seen"`
}

// PulledRule is a Suricata rule from the server.
type PulledRule struct {
	SID      uint32 `json:"sid"`
	Rev      uint16 `json:"rev"`
	Action   string `json:"action"`
	Msg      string `json:"msg"`
	RuleText string `json:"rule_text"`
	Source   string `json:"source"`
	Severity uint8  `json:"severity"`
}

// PulledWhitelist is a whitelist entry from the server.
type PulledWhitelist struct {
	EntryType  string `json:"entry_type"`
	EntryValue string `json:"entry_value"`
	Category   string `json:"category"`
	Provider   string `json:"provider"`
	Reason     string `json:"reason"`
}

// SourceInfo tracks per-source statistics.
type SourceInfo struct {
	Name      string `json:"name"`
	Count     int    `json:"count"`
	HitCount  int    `json:"hit_count"`
	SyncTime  string `json:"sync_time"`
	AutoSync  bool   `json:"auto_sync"`
	FeedCount int    `json:"feed_count,omitempty"` // number of upstream feeds merged
}

// SyncSettings holds the user-configurable sync schedule.
type SyncSettings struct {
	SyncTime string `json:"sync_time"` // HH:MM format, daily sync time
	Enabled  bool   `json:"enabled"`
}

// incrementalResponse is the server's pull API response shape.
type incrementalResponse struct {
	Items       json.RawMessage `json:"items"`
	NextSince   int64           `json:"next_since"`
	HasMore     bool            `json:"has_more"`
	Count       int             `json:"count"`
	SourceStats map[string]int  `json:"source_stats,omitempty"`
}

// Puller periodically pulls IOCs, rules, and whitelist from the DeepShield Server
// and caches them locally for fast in-agent matching.
type Puller struct {
	cfg    PullerConfig
	http   *http.Client
	logger *slog.Logger

	mu         sync.RWMutex
	iocIndex   map[string]*PulledIOC // canonical → IOC
	whitelists map[string]bool       // entry_value → true

	// Cursor timestamps for incremental pull
	iocSince       int64
	ruleSince      int64
	whitelistSince int64

	// Stats
	totalIOCs       int
	totalRules      int
	totalWhitelists int
	lastPullAt      time.Time
	lastPullError   string
	sourceStats     map[string]int // source_key → IOC count from last pull

	// Suricata rule file path
	suricataRulePath string

	// Sync schedule
	syncSettings SyncSettings
	syncNowCh    chan struct{}

	// ClickHouse persistence (optional)
	chConn driver.Conn
}

// NewPuller creates a new IOC puller.
func NewPuller(cfg PullerConfig, logger *slog.Logger) *Puller {
	if logger == nil {
		logger = slog.Default()
	}
	if cfg.Interval <= 0 {
		cfg.Interval = 5 * time.Minute
	}
	if cfg.DataDir == "" {
		cfg.DataDir = "/var/lib/netsentry/intel"
	}
	_ = os.MkdirAll(cfg.DataDir, 0755)

	// Initialize rules directory structure
	if cfg.RulesDir == "" {
		cfg.RulesDir = "/var/lib/netsentry/rules"
	}
	for _, sub := range []string{"ip", "dns", "url", "certificate", "suricata"} {
		_ = os.MkdirAll(filepath.Join(cfg.RulesDir, sub), 0755)
	}

	sslblPath := filepath.Join(cfg.RulesDir, "suricata", "sslbl.rules")
	if _, err := os.Stat(sslblPath); err != nil {
		// Fall back to old location
		sslblPath = filepath.Join(cfg.DataDir, "sslbl.rules")
	}

	p := &Puller{
		cfg:              cfg,
		http:             &http.Client{Timeout: 30 * time.Second},
		logger:           logger,
		iocIndex:         make(map[string]*PulledIOC),
		whitelists:       make(map[string]bool),
		sourceStats:      make(map[string]int),
		suricataRulePath: sslblPath,
		syncNowCh:        make(chan struct{}, 1),
		syncSettings:     SyncSettings{SyncTime: "03:00", Enabled: true},
	}
	p.loadSyncSettings()
	return p
}

// SetClickHouse attaches a ClickHouse connection for IOC persistence.
// Must be called before Run(). Creates the iocs_local table if needed.
func (p *Puller) SetClickHouse(conn driver.Conn) {
	p.chConn = conn
	if conn != nil {
		p.initIOCTable()
	}
}

func (p *Puller) initIOCTable() {
	ddl := `CREATE TABLE IF NOT EXISTS netsentry.iocs_local (
		indicator String,
		type      String,
		sources   Array(String),
		threat_type    String,
		malware_family String,
		confidence     Float32,
		first_seen     DateTime,
		last_seen      DateTime,
		imported_at    DateTime DEFAULT now()
	) ENGINE = ReplacingMergeTree(imported_at)
	ORDER BY (type, indicator)`

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if err := p.chConn.Exec(ctx, ddl); err != nil {
		p.logger.Error("[intel-puller] failed to create iocs_local table", "err", err)
	} else {
		p.logger.Info("[intel-puller] ClickHouse iocs_local table ready")
	}
}

// persistToClickHouse writes all current IOCs to ClickHouse.
func (p *Puller) persistToClickHouse() {
	if p.chConn == nil {
		return
	}
	p.mu.RLock()
	iocs := make([]*PulledIOC, 0, len(p.iocIndex))
	for _, ioc := range p.iocIndex {
		iocs = append(iocs, ioc)
	}
	p.mu.RUnlock()

	if len(iocs) == 0 {
		return
	}

	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()

	batch, err := p.chConn.PrepareBatch(ctx, "INSERT INTO netsentry.iocs_local (indicator, type, sources, threat_type, malware_family, confidence, first_seen, last_seen)")
	if err != nil {
		p.logger.Error("[intel-puller] CH batch prepare failed", "err", err)
		return
	}

	for _, ioc := range iocs {
		_ = batch.Append(
			ioc.Indicator,
			ioc.Type,
			ioc.Sources,
			ioc.ThreatType,
			ioc.MalwareFamily,
			ioc.Confidence,
			time.Unix(ioc.FirstSeen, 0),
			time.Unix(ioc.LastSeen, 0),
		)
	}

	if err := batch.Send(); err != nil {
		p.logger.Error("[intel-puller] CH batch send failed", "err", err)
	} else {
		p.logger.Info("[intel-puller] persisted IOCs to ClickHouse", "count", len(iocs))
	}
}

// loadFromClickHouse loads IOCs from ClickHouse into memory on startup.
func (p *Puller) loadFromClickHouse() {
	if p.chConn == nil {
		return
	}

	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()

	rows, err := p.chConn.Query(ctx, "SELECT indicator, type, sources, threat_type, malware_family, confidence, first_seen, last_seen FROM netsentry.iocs_local FINAL")
	if err != nil {
		p.logger.Warn("[intel-puller] CH load failed", "err", err)
		return
	}
	defer rows.Close()

	count := 0
	scanErrs := 0
	p.mu.Lock()
	for rows.Next() {
		var ioc PulledIOC
		var firstSeen, lastSeen time.Time
		if err := rows.Scan(&ioc.Indicator, &ioc.Type, &ioc.Sources, &ioc.ThreatType, &ioc.MalwareFamily, &ioc.Confidence, &firstSeen, &lastSeen); err != nil {
			scanErrs++
			if scanErrs <= 3 {
				p.logger.Warn("[intel-puller] CH scan error", "err", err)
			}
			continue
		}
		ioc.FirstSeen = firstSeen.Unix()
		ioc.LastSeen = lastSeen.Unix()
		p.iocIndex[ioc.Indicator] = &ioc
		count++
	}
	p.totalIOCs = len(p.iocIndex)

	// Rebuild sourceStats from loaded IOCs
	for _, ioc := range p.iocIndex {
		for _, src := range ioc.Sources {
			p.sourceStats[src]++
		}
	}
	p.mu.Unlock()

	if count > 0 {
		p.logger.Info("[intel-puller] loaded IOCs from ClickHouse", "count", count)
		p.mu.Lock()
		p.lastPullAt = time.Now()
		p.mu.Unlock()
	} else if scanErrs > 0 {
		p.logger.Warn("[intel-puller] CH load: 0 rows loaded", "scan_errors", scanErrs)
	}
}

// Run starts the periodic pull loop. Blocks until ctx is cancelled.
func (p *Puller) Run(ctx context.Context) {
	// Load any persisted state
	p.loadState()

	// Count existing Suricata rules on disk
	p.countExistingRules()

	// Try loading from ClickHouse first (fast local data)
	p.loadFromClickHouse()

	// Initial pull
	p.pullAll(ctx)

	ticker := time.NewTicker(p.cfg.Interval)
	defer ticker.Stop()

	// Schedule checker runs every 30s to see if daily sync time has arrived
	scheduleTicker := time.NewTicker(30 * time.Second)
	defer scheduleTicker.Stop()
	var lastScheduledPull time.Time

	for {
		select {
		case <-ctx.Done():
			p.saveState()
			return
		case <-p.syncNowCh:
			p.pullAll(ctx)
		case <-ticker.C:
			p.pullAll(ctx)
		case <-scheduleTicker.C:
			p.mu.RLock()
			settings := p.syncSettings
			p.mu.RUnlock()
			if settings.Enabled && settings.SyncTime != "" {
				now := time.Now()
				hh, mm := parseHHMM(settings.SyncTime)
				scheduled := time.Date(now.Year(), now.Month(), now.Day(), hh, mm, 0, 0, now.Location())
				// Trigger if within 60s window and haven't triggered today
				if now.After(scheduled) && now.Sub(scheduled) < 60*time.Second &&
					(lastScheduledPull.IsZero() || lastScheduledPull.Day() != now.Day()) {
					p.logger.Info("[intel-puller] scheduled daily sync triggered", "time", settings.SyncTime)
					p.pullAll(ctx)
					lastScheduledPull = now
				}
			}
		}
	}
}

// SyncNow triggers an immediate pull cycle.
func (p *Puller) SyncNow() {
	select {
	case p.syncNowCh <- struct{}{}:
	default:
	}
}

// GetSyncSettings returns the current sync schedule settings.
func (p *Puller) GetSyncSettings() SyncSettings {
	p.mu.RLock()
	defer p.mu.RUnlock()
	return p.syncSettings
}

// SetSyncSettings updates the sync schedule and persists it.
func (p *Puller) SetSyncSettings(s SyncSettings) {
	p.mu.Lock()
	p.syncSettings = s
	p.mu.Unlock()
	p.saveSyncSettings()
}

// GetSources returns intel libraries grouped by IOC type.
// The DeepShield Server merges multiple upstream feeds into unified databases,
// so each entry represents one merged library (e.g. "malicious_ip").
func (p *Puller) GetSources() []SourceInfo {
	p.mu.RLock()
	defer p.mu.RUnlock()

	// Aggregate by IOC type
	typeCounts := make(map[string]int)
	for _, ioc := range p.iocIndex {
		typeCounts[ioc.Type]++
	}

	syncTimeStr := ""
	if !p.lastPullAt.IsZero() {
		syncTimeStr = p.lastPullAt.Format("2006-01-02 15:04:05")
	}

	var sources []SourceInfo
	for iocType, count := range typeCounts {
		sources = append(sources, SourceInfo{
			Name:     "malicious_" + iocType,
			Count:    count,
			HitCount: 0,
			SyncTime: syncTimeStr,
			AutoSync: p.syncSettings.Enabled,
		})
	}

	// Count upstream feed sources for reference
	feedCount := len(p.sourceStats)
	if feedCount > 0 && len(sources) > 0 {
		// Attach feed count info to the first entry (for display purposes)
		sources[0].FeedCount = feedCount
	}

	// Add Suricata rules as a source entry
	if p.totalRules > 0 {
		sources = append(sources, SourceInfo{
			Name:     "suricata_rules",
			Count:    p.totalRules,
			HitCount: 0,
			SyncTime: syncTimeStr,
			AutoSync: p.syncSettings.Enabled,
		})
	}

	// Add whitelist as a source entry
	if p.totalWhitelists > 0 {
		sources = append(sources, SourceInfo{
			Name:     "whitelist",
			Count:    p.totalWhitelists,
			HitCount: 0,
			SyncTime: syncTimeStr,
			AutoSync: p.syncSettings.Enabled,
		})
	}

	return sources
}

// ImportResult holds the result of a manual import operation.
type ImportResult struct {
	Type        string         `json:"type"`
	Total       int            `json:"total"`
	NewCount    int            `json:"new_count"`
	SourceStats map[string]int `json:"source_stats"`
	Duration    string         `json:"duration"`
	Error       string         `json:"error,omitempty"`
}

// ImportByType pulls all IOCs of a specific type from the server (full import, ignores cursor).
// This is used for "manual import" from the UI.
func (p *Puller) ImportByType(ctx context.Context, iocType string) ImportResult {
	start := time.Now()
	result := ImportResult{
		Type:        iocType,
		SourceStats: make(map[string]int),
	}

	prevCount := 0
	p.mu.RLock()
	for _, ioc := range p.iocIndex {
		if ioc.Type == iocType {
			prevCount++
		}
	}
	p.mu.RUnlock()

	total := 0
	var since int64 // always start from 0 for full import

	for {
		url := fmt.Sprintf("%s/api/v1/agent/iocs?since=%d&type=%s&limit=10000", p.cfg.ServerURL, since, iocType)
		resp, err := p.doGet(ctx, url)
		if err != nil {
			result.Error = err.Error()
			result.Duration = time.Since(start).String()
			p.logger.Error("[intel-puller] import failed", "type", iocType, "err", err)
			return result
		}

		var items []PulledIOC
		if err := json.Unmarshal(resp.Items, &items); err != nil {
			result.Error = fmt.Sprintf("unmarshal: %v", err)
			result.Duration = time.Since(start).String()
			return result
		}

		// Accumulate source stats
		for src, cnt := range resp.SourceStats {
			result.SourceStats[src] += cnt
		}

		p.mu.Lock()
		for i := range items {
			items[i].Type = iocType
			p.iocIndex[items[i].Indicator] = &items[i]
		}
		p.totalIOCs = len(p.iocIndex)
		// Update source stats
		for src, cnt := range resp.SourceStats {
			p.sourceStats[src] += cnt
		}
		p.mu.Unlock()

		total += len(items)
		since = resp.NextSince

		p.logger.Info("[intel-puller] import progress", "type", iocType, "batch", len(items), "total_so_far", total)

		if !resp.HasMore || resp.Count == 0 {
			break
		}
	}

	// Calculate new count
	newCount := 0
	p.mu.RLock()
	for _, ioc := range p.iocIndex {
		if ioc.Type == iocType {
			newCount++
		}
	}
	p.mu.RUnlock()

	result.Total = total
	result.NewCount = newCount - prevCount
	result.Duration = time.Since(start).String()

	p.mu.Lock()
	p.lastPullAt = time.Now()
	p.lastPullError = ""
	p.mu.Unlock()
	p.saveState()

	// Persist to ClickHouse for durability
	p.persistToClickHouse()

	// Generate IOC dataset files and merge into Suricata rules
	p.GenerateIOCDatasets()
	p.MergeRulesIntoSuricata()

	p.logger.Info("[intel-puller] import complete", "type", iocType, "total", total, "new", result.NewCount, "duration", result.Duration)
	return result
}

// AllIOCTypes lists the IOC types available for import from DeepShield Server.
var AllIOCTypes = []string{"ip", "domain", "url", "hash", "ip_range"}

// ImportAll pulls all IOC types from the server. Returns aggregated result.
func (p *Puller) ImportAll(ctx context.Context) ImportResult {
	start := time.Now()
	result := ImportResult{
		Type:        "all",
		SourceStats: make(map[string]int),
	}

	prevTotal := 0
	p.mu.RLock()
	prevTotal = len(p.iocIndex)
	p.mu.RUnlock()

	for _, iocType := range AllIOCTypes {
		sub := p.importByTypeBatch(ctx, iocType)
		if sub.Error != "" {
			p.logger.Warn("[intel-puller] import-all: type failed", "type", iocType, "err", sub.Error)
			continue
		}
		result.Total += sub.Total
		for src, cnt := range sub.SourceStats {
			result.SourceStats[src] += cnt
		}
	}

	p.mu.RLock()
	result.NewCount = len(p.iocIndex) - prevTotal
	p.mu.RUnlock()
	result.Duration = time.Since(start).String()

	p.mu.Lock()
	p.lastPullAt = time.Now()
	p.lastPullError = ""
	p.mu.Unlock()
	p.saveState()

	// Persist all to ClickHouse
	p.persistToClickHouse()

	// Generate IOC dataset files and merge into Suricata rules
	p.GenerateIOCDatasets()
	p.MergeRulesIntoSuricata()

	p.logger.Info("[intel-puller] import-all complete", "total", result.Total, "new", result.NewCount, "duration", result.Duration)
	return result
}

// importByTypeBatch is the internal batch import (no persistence call, no state update).
func (p *Puller) importByTypeBatch(ctx context.Context, iocType string) ImportResult {
	result := ImportResult{
		Type:        iocType,
		SourceStats: make(map[string]int),
	}
	total := 0
	var since int64

	for {
		url := fmt.Sprintf("%s/api/v1/agent/iocs?since=%d&type=%s&limit=10000", p.cfg.ServerURL, since, iocType)
		resp, err := p.doGet(ctx, url)
		if err != nil {
			result.Error = err.Error()
			return result
		}

		var items []PulledIOC
		if err := json.Unmarshal(resp.Items, &items); err != nil {
			result.Error = fmt.Sprintf("unmarshal: %v", err)
			return result
		}

		for src, cnt := range resp.SourceStats {
			result.SourceStats[src] += cnt
		}

		p.mu.Lock()
		for i := range items {
			items[i].Type = iocType
			p.iocIndex[items[i].Indicator] = &items[i]
		}
		p.totalIOCs = len(p.iocIndex)
		for src, cnt := range resp.SourceStats {
			p.sourceStats[src] += cnt
		}
		p.mu.Unlock()

		total += len(items)
		since = resp.NextSince

		p.logger.Info("[intel-puller] import progress", "type", iocType, "batch", len(items), "total_so_far", total)

		if !resp.HasMore || resp.Count == 0 {
			break
		}
	}

	result.Total = total
	return result
}

func parseHHMM(s string) (int, int) {
	var hh, mm int
	fmt.Sscanf(s, "%d:%d", &hh, &mm)
	return hh, mm
}

// MatchIP checks if an IP is in the pulled IOC set. Thread-safe.
func (p *Puller) MatchIP(ip string) *PulledIOC {
	p.mu.RLock()
	defer p.mu.RUnlock()
	return p.iocIndex[ip]
}

// MatchDomain checks if a domain is in the pulled IOC set. Thread-safe.
func (p *Puller) MatchDomain(domain string) *PulledIOC {
	p.mu.RLock()
	defer p.mu.RUnlock()
	return p.iocIndex[domain]
}

// MatchIndicator checks any indicator type. Thread-safe.
func (p *Puller) MatchIndicator(indicator string) *PulledIOC {
	p.mu.RLock()
	defer p.mu.RUnlock()
	return p.iocIndex[indicator]
}

// IOCMatchResult holds the results of a batched MatchAll lookup.
// Fields are nil when no match is found. All pointers are safe to read
// outside the lock — PulledIOC is immutable after insertion.
type IOCMatchResult struct {
	SrcIP    *PulledIOC
	DstIP    *PulledIOC
	Domain   *PulledIOC
	URL      *PulledIOC
	CertHash *PulledIOC
}

// MatchAll performs all IOC lookups (src IP, dst IP, domain, URL, cert hash)
// in a single RLock critical section. This eliminates 4 redundant lock
// acquire/release cycles compared to calling MatchIP/MatchDomain/MatchIndicator
// individually (~250ns → ~50ns lock overhead).
// Empty strings are skipped (nil result for that field).
func (p *Puller) MatchAll(srcIP, dstIP, domain, url, certHash string) IOCMatchResult {
	p.mu.RLock()
	defer p.mu.RUnlock()

	var r IOCMatchResult
	if srcIP != "" {
		r.SrcIP = p.iocIndex[srcIP]
	}
	if dstIP != "" {
		r.DstIP = p.iocIndex[dstIP]
	}
	if domain != "" {
		r.Domain = p.iocIndex[domain]
	}
	if url != "" {
		r.URL = p.iocIndex[url]
	}
	if certHash != "" {
		r.CertHash = p.iocIndex[certHash]
	}
	return r
}

// IsWhitelisted checks if an indicator is whitelisted.
func (p *Puller) IsWhitelisted(indicator string) bool {
	p.mu.RLock()
	defer p.mu.RUnlock()
	return p.whitelists[indicator]
}

// InjectTestIOC inserts an IOC into the in-memory index. For test use only.
func (p *Puller) InjectTestIOC(indicator, iocType string, sources []string, threatType string, confidence float32) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.iocIndex[indicator] = &PulledIOC{
		Indicator:  indicator,
		Type:       iocType,
		Sources:    sources,
		ThreatType: threatType,
		Confidence: confidence,
	}
	p.totalIOCs = len(p.iocIndex)
}

// countExistingRules counts rule lines in the existing Suricata rule file.
func (p *Puller) countExistingRules() {
	data, err := os.ReadFile(p.suricataRulePath)
	if err != nil {
		return
	}
	lines := 0
	for _, b := range data {
		if b == '\n' {
			lines++
		}
	}
	if lines > 0 {
		p.mu.Lock()
		p.totalRules = lines
		p.mu.Unlock()
		p.logger.Info("[intel-puller] loaded existing Suricata rules from disk", "count", lines)
	}
}

// Stats returns puller statistics.
func (p *Puller) Stats() map[string]interface{} {
	p.mu.RLock()
	defer p.mu.RUnlock()
	return map[string]interface{}{
		"total_iocs":       p.totalIOCs,
		"total_rules":      p.totalRules,
		"total_whitelists": p.totalWhitelists,
		"last_pull_at":     p.lastPullAt.Format(time.RFC3339),
		"last_pull_error":  p.lastPullError,
		"ioc_since":        p.iocSince,
		"rule_since":       p.ruleSince,
		"sync_settings":    p.syncSettings,
		"source_count":     len(p.sourceStats),
	}
}

// SuricataRulePath returns the path to the local Suricata rules file.
func (p *Puller) SuricataRulePath() string {
	return p.suricataRulePath
}

func (p *Puller) pullAll(ctx context.Context) {
	p.logger.Info("[intel-puller] starting pull cycle")

	// Pull IOCs
	iocCount, err := p.pullIOCs(ctx)
	if err != nil {
		p.logger.Warn("[intel-puller] IOC pull failed", "err", err)
		p.mu.Lock()
		p.lastPullError = fmt.Sprintf("ioc: %v", err)
		p.mu.Unlock()
	} else {
		p.logger.Info("[intel-puller] IOCs pulled", "new", iocCount, "total", p.totalIOCs)
	}

	// Pull Suricata rules
	ruleCount, err := p.pullSuricataRules(ctx)
	if err != nil {
		p.logger.Warn("[intel-puller] rule pull failed", "err", err)
	} else if ruleCount > 0 {
		p.logger.Info("[intel-puller] Suricata rules pulled", "new", ruleCount, "total", p.totalRules)
	}

	// Pull whitelist
	wlCount, err := p.pullWhitelist(ctx)
	if err != nil {
		p.logger.Warn("[intel-puller] whitelist pull failed", "err", err)
	} else if wlCount > 0 {
		p.logger.Info("[intel-puller] whitelist pulled", "new", wlCount, "total", p.totalWhitelists)
	}

	p.mu.Lock()
	p.lastPullAt = time.Now()
	if err == nil {
		p.lastPullError = ""
	}
	p.mu.Unlock()

	p.saveState()

	// Persist to ClickHouse if new IOCs were pulled
	if iocCount > 0 {
		p.persistToClickHouse()
	}

	// Generate IOC dataset files for Suricata and merge all rules
	p.GenerateIOCDatasets()
	p.MergeRulesIntoSuricata()
}

func (p *Puller) pullIOCs(ctx context.Context) (int, error) {
	total := 0
	since := p.iocSince
	allSourceStats := make(map[string]int)

	for {
		url := fmt.Sprintf("%s/api/v1/agent/iocs?since=%d&limit=10000", p.cfg.ServerURL, since)
		resp, err := p.doGet(ctx, url)
		if err != nil {
			return total, err
		}

		var items []PulledIOC
		if err := json.Unmarshal(resp.Items, &items); err != nil {
			return total, fmt.Errorf("unmarshal items: %w", err)
		}

		// Accumulate source stats from server response
		for src, cnt := range resp.SourceStats {
			allSourceStats[src] += cnt
		}

		p.mu.Lock()
		for i := range items {
			p.iocIndex[items[i].Indicator] = &items[i]
		}
		p.totalIOCs = len(p.iocIndex)
		p.mu.Unlock()

		total += len(items)
		since = resp.NextSince

		if !resp.HasMore || resp.Count == 0 {
			break
		}
	}

	p.mu.Lock()
	p.iocSince = since
	if len(allSourceStats) > 0 {
		for src, cnt := range allSourceStats {
			p.sourceStats[src] += cnt
		}
	}
	p.mu.Unlock()
	return total, nil
}

func (p *Puller) pullSuricataRules(ctx context.Context) (int, error) {
	total := 0
	since := p.ruleSince

	for {
		url := fmt.Sprintf("%s/api/v1/agent/rules/suricata?since=%d&limit=5000", p.cfg.ServerURL, since)
		resp, err := p.doGet(ctx, url)
		if err != nil {
			return total, err
		}

		var items []PulledRule
		if err := json.Unmarshal(resp.Items, &items); err != nil {
			return total, fmt.Errorf("unmarshal rules: %w", err)
		}

		if len(items) == 0 {
			break
		}

		// Write rules to file for Suricata to load
		f, err := os.OpenFile(p.suricataRulePath, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0644)
		if err != nil {
			return total, fmt.Errorf("open rule file: %w", err)
		}
		for _, r := range items {
			if r.RuleText != "" {
				fmt.Fprintln(f, r.RuleText)
			}
		}
		f.Close()

		total += len(items)
		since = resp.NextSince

		p.logger.Info("[intel-puller] Suricata rules progress", "batch", len(items), "total_so_far", total)

		if !resp.HasMore || resp.Count == 0 {
			break
		}
	}

	if total > 0 {
		p.mu.Lock()
		p.totalRules += total
		p.ruleSince = since
		p.mu.Unlock()
	}

	return total, nil
}

var reSID = regexp.MustCompile(`sid:(\d+)`)
var reRev = regexp.MustCompile(`rev:(\d+)`)

// MergeRulesIntoSuricata merges DeepShield-pulled rules into the local
// suricata-update rule file, deduplicating by SID and keeping the higher rev.
func (p *Puller) MergeRulesIntoSuricata() {
	if p.cfg.SuricataRulesDir == "" {
		return
	}

	_ = os.MkdirAll(p.cfg.SuricataRulesDir, 0755)
	localPath := filepath.Join(p.cfg.SuricataRulesDir, "suricata.rules")

	// Parse local ET Open rules (may not exist on first run before suricata-update)
	localRules, err := parseRuleFile(localPath)
	if err != nil {
		localRules = make(map[int]parsedRule)
	}

	// Collect all DeepShield rule sources to merge
	suricataDir := filepath.Join(p.cfg.RulesDir, "suricata")
	if p.cfg.RulesDir == "" {
		suricataDir = p.cfg.DataDir
	}
	dsSources := []string{
		p.suricataRulePath,                                  // SSLBL rules
		filepath.Join(suricataDir, "ds-ioc.rules"),          // IOC dataset rules
		filepath.Join(suricataDir, "extra-community.rules"), // Community CVE rules
	}

	// Merge: local as base, DeepShield adds or upgrades
	added, updated := 0, 0
	for _, dsPath := range dsSources {
		dsRules, err := parseRuleFile(dsPath)
		if err != nil {
			continue // file may not exist yet
		}
		for sid, dr := range dsRules {
			if existing, ok := localRules[sid]; !ok {
				localRules[sid] = dr
				added++
			} else if dr.rev > existing.rev {
				localRules[sid] = dr
				updated++
			}
		}
	}

	if added == 0 && updated == 0 {
		p.logger.Info("[intel-puller] merge: no new rules to merge")
		return
	}

	// Write merged output sorted by SID
	sids := make([]int, 0, len(localRules))
	for sid := range localRules {
		sids = append(sids, sid)
	}
	sort.Ints(sids)

	tmpPath := localPath + ".tmp"
	f, err := os.Create(tmpPath)
	if err != nil {
		p.logger.Warn("[intel-puller] merge: cannot create temp file", "err", err)
		return
	}
	w := bufio.NewWriter(f)
	for _, sid := range sids {
		w.WriteString(localRules[sid].text)
		w.WriteByte('\n')
	}
	w.Flush()
	f.Close()

	if err := os.Rename(tmpPath, localPath); err != nil {
		p.logger.Warn("[intel-puller] merge: rename failed", "err", err)
		return
	}

	p.mu.Lock()
	p.totalRules = len(localRules)
	p.mu.Unlock()

	p.logger.Info("[intel-puller] merged rules into Suricata",
		"total", len(localRules), "added", added, "updated", updated)
}

type parsedRule struct {
	text string
	rev  int
}

func parseRuleFile(path string) (map[int]parsedRule, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()

	rules := make(map[int]parsedRule)
	scanner := bufio.NewScanner(f)
	scanner.Buffer(make([]byte, 0, 256*1024), 256*1024) // allow long lines
	for scanner.Scan() {
		line := scanner.Text()
		if line == "" || line[0] == '#' {
			continue
		}
		sm := reSID.FindStringSubmatch(line)
		if sm == nil {
			continue
		}
		sid, _ := strconv.Atoi(sm[1])
		rev := 0
		if rm := reRev.FindStringSubmatch(line); rm != nil {
			rev, _ = strconv.Atoi(rm[1])
		}
		if existing, ok := rules[sid]; !ok || rev > existing.rev {
			rules[sid] = parsedRule{text: line, rev: rev}
		}
	}
	return rules, scanner.Err()
}

// GenerateIOCDatasets writes IOC dataset files and corresponding Suricata rules
// so that Suricata can match traffic against all malicious IPs, domains, URLs, and hashes.
// Files are written into the rules/ directory structure: rules/{ip,dns,url,certificate,suricata}/
func (p *Puller) GenerateIOCDatasets() {
	if p.cfg.SuricataRulesDir == "" {
		return
	}

	rulesDir := p.cfg.RulesDir
	dataDir := p.cfg.DataDir
	p.mu.RLock()
	defer p.mu.RUnlock()

	// Classify IOCs by type
	ips := make([]string, 0, 32000)
	domains := make([]string, 0, 8000)
	urls := make([]string, 0, 4000)
	hashes := make([]string, 0, 8000)

	for indicator, ioc := range p.iocIndex {
		// Skip whitelisted
		if p.whitelists[indicator] {
			continue
		}
		switch ioc.Type {
		case "ip":
			ips = append(ips, indicator)
		case "domain":
			domains = append(domains, indicator)
		case "url":
			urls = append(urls, indicator)
		case "hash":
			hashes = append(hashes, indicator)
		}
	}

	// resolveDir returns the subdirectory under rules/, falling back to dataDir
	resolveDir := func(sub string) string {
		if rulesDir != "" {
			d := filepath.Join(rulesDir, sub)
			_ = os.MkdirAll(d, 0755)
			return d
		}
		return dataDir
	}

	ipDir := resolveDir("ip")
	dnsDir := resolveDir("dns")
	urlDir := resolveDir("url")
	certDir := resolveDir("certificate")
	suricataDir := resolveDir("suricata")

	// Write dataset files
	writeRawDataset := func(dir, name string, items []string) string {
		path := filepath.Join(dir, "ds-"+name+".list")
		f, err := os.Create(path)
		if err != nil {
			p.logger.Warn("[intel-puller] dataset: cannot create", "file", path, "err", err)
			return ""
		}
		w := bufio.NewWriter(f)
		for _, item := range items {
			w.WriteString(item)
			w.WriteByte('\n')
		}
		w.Flush()
		f.Close()
		return path
	}

	// Suricata string datasets require base64 encoded values
	writeB64Dataset := func(dir, name string, items []string) string {
		path := filepath.Join(dir, "ds-"+name+".list")
		f, err := os.Create(path)
		if err != nil {
			p.logger.Warn("[intel-puller] dataset: cannot create", "file", path, "err", err)
			return ""
		}
		w := bufio.NewWriter(f)
		for _, item := range items {
			encoded := base64.StdEncoding.EncodeToString([]byte(item))
			w.WriteString(encoded)
			w.WriteByte('\n')
		}
		w.Flush()
		f.Close()
		return path
	}

	ipFile := writeRawDataset(ipDir, "malicious-ips", ips)
	domainFile := writeB64Dataset(dnsDir, "malicious-domains", domains)
	_ = writeB64Dataset(urlDir, "malicious-urls", urls)
	hashFile := writeRawDataset(certDir, "malicious-hashes", hashes)

	// Generate rules file using Suricata dataset keyword
	// ip.src / ip.dst are sticky buffers for IP matching (Suricata 7+)
	// dns.query / tls.sni are sticky buffers for string matching
	rulesPath := filepath.Join(suricataDir, "ds-ioc.rules")
	f, err := os.Create(rulesPath)
	if err != nil {
		p.logger.Warn("[intel-puller] dataset: cannot create rules", "err", err)
		return
	}
	w := bufio.NewWriter(f)

	// SID range: 9900001-9900010 (reserved for DeepShield IOC datasets)
	sid := 9900001

	if ipFile != "" && len(ips) > 0 {
		// Outbound: detect connections TO malicious IPs
		fmt.Fprintf(w, "alert tcp $HOME_NET any -> any any (msg:\"DeepShield: Outbound to malicious IP\"; "+
			"ip.dst; dataset:isset,ds-malicious-ips,type ip,load %s; "+
			"classtype:trojan-activity; sid:%d; rev:1;)\n", ipFile, sid)
		sid++
		// Inbound: detect connections FROM malicious IPs
		fmt.Fprintf(w, "alert tcp any any -> $HOME_NET any (msg:\"DeepShield: Inbound from malicious IP\"; "+
			"ip.src; dataset:isset,ds-malicious-ips,type ip,load %s; "+
			"classtype:trojan-activity; sid:%d; rev:1;)\n", ipFile, sid)
		sid++
	}

	if domainFile != "" && len(domains) > 0 {
		fmt.Fprintf(w, "alert dns $HOME_NET any -> any any (msg:\"DeepShield: Malicious domain query\"; "+
			"dns.query; dataset:isset,ds-malicious-domains,type string,load %s; "+
			"classtype:domain-c2; sid:%d; rev:1;)\n", domainFile, sid)
		sid++
		// Also catch TLS SNI to malicious domains
		fmt.Fprintf(w, "alert tls $HOME_NET any -> any any (msg:\"DeepShield: TLS to malicious domain\"; "+
			"tls.sni; dataset:isset,ds-malicious-domains,type string,load %s; "+
			"classtype:domain-c2; sid:%d; rev:1;)\n", domainFile, sid)
		sid++
	}

	if hashFile != "" && len(hashes) > 0 {
		// MD5 file hash matching (requires file extraction enabled)
		fmt.Fprintf(w, "alert http any any -> $HOME_NET any (msg:\"DeepShield: Malicious file hash detected\"; "+
			"filemd5:%s; "+
			"classtype:trojan-activity; sid:%d; rev:1;)\n", hashFile, sid)
		sid++
		fmt.Fprintf(w, "alert smtp any any -> $HOME_NET any (msg:\"DeepShield: Malicious file hash in email\"; "+
			"filemd5:%s; "+
			"classtype:trojan-activity; sid:%d; rev:1;)\n", hashFile, sid)
		sid++
	}

	w.Flush()
	f.Close()

	p.logger.Info("[intel-puller] IOC datasets generated",
		"ips", len(ips), "domains", len(domains), "urls", len(urls), "hashes", len(hashes),
		"rules_file", rulesPath)
}

func (p *Puller) pullWhitelist(ctx context.Context) (int, error) {
	url := fmt.Sprintf("%s/api/v1/agent/whitelist?since=%d&limit=5000", p.cfg.ServerURL, p.whitelistSince)
	resp, err := p.doGet(ctx, url)
	if err != nil {
		return 0, err
	}

	var items []PulledWhitelist
	if err := json.Unmarshal(resp.Items, &items); err != nil {
		return 0, fmt.Errorf("unmarshal whitelist: %w", err)
	}

	p.mu.Lock()
	for _, wl := range items {
		p.whitelists[wl.EntryValue] = true
	}
	p.totalWhitelists = len(p.whitelists)
	p.whitelistSince = resp.NextSince
	p.mu.Unlock()

	return len(items), nil
}

func (p *Puller) doGet(ctx context.Context, url string) (*incrementalResponse, error) {
	req, err := http.NewRequestWithContext(ctx, "GET", url, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("X-Api-Key", p.cfg.APIKey)
	req.Header.Set("X-Agent-ID", fmt.Sprintf("%d", p.cfg.AgentID))
	req.Header.Set("X-Org-ID", fmt.Sprintf("%d", p.cfg.OrgID))

	resp, err := p.http.Do(req)
	if err != nil {
		return nil, fmt.Errorf("http: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode >= 300 {
		body, _ := io.ReadAll(resp.Body)
		return nil, fmt.Errorf("server %d: %s", resp.StatusCode, string(body))
	}

	var result incrementalResponse
	if err := json.NewDecoder(resp.Body).Decode(&result); err != nil {
		return nil, fmt.Errorf("decode: %w", err)
	}
	return &result, nil
}

// State file for persistence across restarts.
type pullerState struct {
	IOCSince       int64 `json:"ioc_since"`
	RuleSince      int64 `json:"rule_since"`
	WhitelistSince int64 `json:"whitelist_since"`
}

func (p *Puller) stateFile() string {
	return filepath.Join(p.cfg.DataDir, "puller_state.json")
}

func (p *Puller) saveState() {
	state := pullerState{
		IOCSince:       p.iocSince,
		RuleSince:      p.ruleSince,
		WhitelistSince: p.whitelistSince,
	}
	data, _ := json.Marshal(state)
	_ = os.WriteFile(p.stateFile(), data, 0600)
}

func (p *Puller) loadState() {
	data, err := os.ReadFile(p.stateFile())
	if err != nil {
		return
	}
	var state pullerState
	if json.Unmarshal(data, &state) == nil {
		p.iocSince = state.IOCSince
		p.ruleSince = state.RuleSince
		p.whitelistSince = state.WhitelistSince
	}
}

func (p *Puller) syncSettingsFile() string {
	return filepath.Join(p.cfg.DataDir, "sync_settings.json")
}

func (p *Puller) saveSyncSettings() {
	data, _ := json.Marshal(p.syncSettings)
	_ = os.WriteFile(p.syncSettingsFile(), data, 0600)
}

func (p *Puller) loadSyncSettings() {
	data, err := os.ReadFile(p.syncSettingsFile())
	if err != nil {
		return
	}
	var s SyncSettings
	if json.Unmarshal(data, &s) == nil {
		p.syncSettings = s
	}
}
