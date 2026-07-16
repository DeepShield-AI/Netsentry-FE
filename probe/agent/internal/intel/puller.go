package intel

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"sync"
	"time"
)

// PullerConfig configures the IOC puller.
type PullerConfig struct {
	ServerURL string
	APIKey    string
	AgentID   uint32
	OrgID     uint16
	DataDir   string // local data dir, e.g. /var/lib/netsentry/intel
	Interval  time.Duration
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

// incrementalResponse is the server's pull API response shape.
type incrementalResponse struct {
	Items     json.RawMessage `json:"items"`
	NextSince int64           `json:"next_since"`
	HasMore   bool            `json:"has_more"`
	Count     int             `json:"count"`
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

	// Suricata rule file path
	suricataRulePath string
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

	return &Puller{
		cfg:              cfg,
		http:             &http.Client{Timeout: 30 * time.Second},
		logger:           logger,
		iocIndex:         make(map[string]*PulledIOC),
		whitelists:       make(map[string]bool),
		suricataRulePath: filepath.Join(cfg.DataDir, "sslbl.rules"),
	}
}

// Run starts the periodic pull loop. Blocks until ctx is cancelled.
func (p *Puller) Run(ctx context.Context) {
	// Load any persisted state
	p.loadState()

	// Initial pull
	p.pullAll(ctx)

	ticker := time.NewTicker(p.cfg.Interval)
	defer ticker.Stop()

	for {
		select {
		case <-ctx.Done():
			p.saveState()
			return
		case <-ticker.C:
			p.pullAll(ctx)
		}
	}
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

// IsWhitelisted checks if an indicator is whitelisted.
func (p *Puller) IsWhitelisted(indicator string) bool {
	p.mu.RLock()
	defer p.mu.RUnlock()
	return p.whitelists[indicator]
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
}

func (p *Puller) pullIOCs(ctx context.Context) (int, error) {
	total := 0
	since := p.iocSince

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
	p.mu.Unlock()
	return total, nil
}

func (p *Puller) pullSuricataRules(ctx context.Context) (int, error) {
	url := fmt.Sprintf("%s/api/v1/agent/rules/suricata?since=%d&limit=5000", p.cfg.ServerURL, p.ruleSince)
	resp, err := p.doGet(ctx, url)
	if err != nil {
		return 0, err
	}

	var items []PulledRule
	if err := json.Unmarshal(resp.Items, &items); err != nil {
		return 0, fmt.Errorf("unmarshal rules: %w", err)
	}

	if len(items) == 0 {
		return 0, nil
	}

	// Write rules to file for Suricata to load
	f, err := os.OpenFile(p.suricataRulePath, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0644)
	if err != nil {
		return 0, fmt.Errorf("open rule file: %w", err)
	}
	defer f.Close()

	for _, r := range items {
		if r.RuleText != "" {
			fmt.Fprintln(f, r.RuleText)
		}
	}

	p.mu.Lock()
	p.totalRules += len(items)
	p.ruleSince = resp.NextSince
	p.mu.Unlock()

	return len(items), nil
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
