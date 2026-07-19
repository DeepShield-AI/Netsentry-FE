package analysis

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"sort"
	"strings"
	"sync/atomic"
	"time"

	"github.com/ClickHouse/clickhouse-go/v2/lib/driver"
)

// Kill Chain stage weights (higher = more severe).
var stageWeight = map[string]float64{
	"recon":    1,
	"delivery": 2,
	"exploit":  3,
	"install":  4,
	"c2":       5,
	"lateral":  4,
	"exfil":    5,
}

// IncidentCorrelator performs multi-source attack chain correlation.
// When multiple weak signals align on the same source IP across multiple
// Kill Chain stages, it synthesizes a high-confidence incident.
type IncidentCorrelator struct {
	cfg       CorrelatorConfig
	conn      driver.Conn
	emitEvent func(*SecurityEvent)
	emitChain func(*IncidentChain)
	log       *slog.Logger
	meta      struct{ tenantID, probeID string }
	nextID    atomic.Uint64
}

func NewIncidentCorrelator(cfg CorrelatorConfig, conn driver.Conn, tenantID, probeID string,
	emitEvent func(*SecurityEvent), emitChain func(*IncidentChain), log *slog.Logger) *IncidentCorrelator {
	return &IncidentCorrelator{
		cfg:       cfg,
		conn:      conn,
		emitEvent: emitEvent,
		emitChain: emitChain,
		log:       log,
		meta:      struct{ tenantID, probeID string }{tenantID, probeID},
	}
}

// alertRow is a simplified alert from ClickHouse queries.
type alertRow struct {
	Timestamp time.Time
	RuleName  string
	RuleType  string
	SrcIP     string
	DstIP     string
	Domain    string
	Level     string
}

// Run performs correlation analysis over the lookback window.
func (c *IncidentCorrelator) Run(ctx context.Context) ([]IncidentChain, error) {
	now := time.Now()
	lookback := now.Add(-time.Duration(c.cfg.LookbackSeconds) * time.Second)

	// Step 1: Gather all alerts/events in the lookback window
	alerts, err := c.fetchAlerts(ctx, lookback, now)
	if err != nil {
		return nil, fmt.Errorf("correlator: fetch alerts: %w", err)
	}

	// Step 2: Gather IOC hits
	iocHits, err := c.fetchIOCHits(ctx, lookback, now)
	if err != nil {
		c.log.Warn("correlator: fetch ioc_hits failed", "err", err)
	}
	alerts = append(alerts, iocHits...)

	// Step 3: Gather security_events (our own detections)
	secEvents, err := c.fetchSecurityEvents(ctx, lookback, now)
	if err != nil {
		c.log.Warn("correlator: fetch security_events failed", "err", err)
	}
	alerts = append(alerts, secEvents...)

	if len(alerts) == 0 {
		return nil, nil
	}

	// Step 4: Group by source IP
	byIP := make(map[string][]alertRow)
	for _, a := range alerts {
		if a.SrcIP != "" {
			byIP[a.SrcIP] = append(byIP[a.SrcIP], a)
		}
	}

	// Step 5: For each IP, check Kill Chain stage coverage
	var chains []IncidentChain
	for srcIP, ipAlerts := range byIP {
		stages := c.mapToKillChain(ipAlerts)
		if len(stages) < c.cfg.MinStages {
			continue
		}

		// Build incident
		chain := c.buildIncident(srcIP, ipAlerts, stages, now)
		chains = append(chains, chain)
		c.emitChain(&chain)

		// Also emit as a high-severity security event
		details, _ := json.Marshal(map[string]any{
			"stages":       stages,
			"alert_count":  len(ipAlerts),
			"involved_ips": chain.InvolvedDstIPs,
			"domains":      chain.InvolvedDomains,
		})
		c.emitEvent(&SecurityEvent{
			TenantID:  c.meta.tenantID,
			ProbeID:   c.meta.probeID,
			Timestamp: now,
			EventType: "attack_chain",
			Severity:  chain.Severity,
			SrcIP:     srcIP,
			Score:     chain.Score,
			Details:   string(details),
			KillChain: strings.Join(stages, ","),
		})
	}

	if len(chains) > 0 {
		c.log.Info("correlator: incidents detected", "count", len(chains))
	}
	return chains, nil
}

// mapToKillChain maps a set of alerts to Kill Chain stages.
func (c *IncidentCorrelator) mapToKillChain(alerts []alertRow) []string {
	stageSet := make(map[string]bool)
	for _, a := range alerts {
		stage := classifyAlertStage(a)
		if stage != "" {
			stageSet[stage] = true
		}
	}
	stages := make([]string, 0, len(stageSet))
	for s := range stageSet {
		stages = append(stages, s)
	}
	sort.Strings(stages)
	return stages
}

// classifyAlertStage assigns a Kill Chain stage to an alert based on its type.
func classifyAlertStage(a alertRow) string {
	name := strings.ToLower(a.RuleName + " " + a.RuleType)
	switch {
	case strings.Contains(name, "scan") || strings.Contains(name, "recon") || strings.Contains(name, "enum"):
		return "recon"
	case strings.Contains(name, "ioc") || strings.Contains(name, "malicious") || strings.Contains(name, "threat"):
		return "delivery"
	case strings.Contains(name, "exploit") || strings.Contains(name, "cve") || strings.Contains(name, "vuln"):
		return "exploit"
	case strings.Contains(name, "shell") || strings.Contains(name, "backdoor") || strings.Contains(name, "install"):
		return "install"
	case strings.Contains(name, "beacon") || strings.Contains(name, "c2") || strings.Contains(name, "tunnel") || strings.Contains(name, "dga"):
		return "c2"
	case strings.Contains(name, "lateral") || strings.Contains(name, "ssh_brute") || strings.Contains(name, "internal"):
		return "lateral"
	case strings.Contains(name, "exfil") || strings.Contains(name, "upload") || strings.Contains(name, "data_leak"):
		return "exfil"
	}
	// Map by alert level
	if a.Level == "critical" {
		return "exploit"
	}
	return ""
}

// buildIncident constructs an IncidentChain from grouped alerts.
func (c *IncidentCorrelator) buildIncident(srcIP string, alerts []alertRow, stages []string, now time.Time) IncidentChain {
	dstIPs := make(map[string]bool)
	domains := make(map[string]bool)
	for _, a := range alerts {
		if a.DstIP != "" {
			dstIPs[a.DstIP] = true
		}
		if a.Domain != "" {
			domains[a.Domain] = true
		}
	}

	// Compute score
	var score float64
	for _, stage := range stages {
		w, ok := stageWeight[stage]
		if !ok {
			w = 1
		}
		score += w
	}
	// Normalize: max possible = sum of all weights = 24
	normalizedScore := float32(score / 24.0)
	if normalizedScore > 1.0 {
		normalizedScore = 1.0
	}

	severity := "medium"
	if float64(normalizedScore) >= c.cfg.CriticalThreshold {
		severity = "critical"
	} else if float64(normalizedScore) >= c.cfg.HighThreshold {
		severity = "high"
	}

	dstList := mapKeys(dstIPs)
	domList := mapKeys(domains)

	summary := fmt.Sprintf("Multi-stage attack from %s covering %d Kill Chain stages (%s). "+
		"%d related alerts, %d destination IPs, %d domains involved.",
		srcIP, len(stages), strings.Join(stages, " → "),
		len(alerts), len(dstList), len(domList))

	return IncidentChain{
		TenantID:        c.meta.tenantID,
		ProbeID:         c.meta.probeID,
		IncidentID:      c.nextID.Add(1),
		CreatedAt:       now,
		UpdatedAt:       now,
		Severity:        severity,
		Score:           normalizedScore,
		KillChainStages: stages,
		InvolvedSrcIPs:  []string{srcIP},
		InvolvedDstIPs:  dstList,
		InvolvedDomains: domList,
		Summary:         summary,
	}
}

func (c *IncidentCorrelator) fetchAlerts(ctx context.Context, from, to time.Time) ([]alertRow, error) {
	query := fmt.Sprintf(`
		SELECT timestamp, rule_name, rule_type, src_ip, dst_ip, domain, alert_level
		FROM netsentry.alert_logs
		WHERE tenant_id = '%s' AND probe_id = '%s'
		  AND timestamp >= toDateTime('%s')
		  AND timestamp <= toDateTime('%s')
		ORDER BY timestamp
		LIMIT %d`,
		c.meta.tenantID, c.meta.probeID,
		from.Format("2006-01-02 15:04:05"), to.Format("2006-01-02 15:04:05"),
		c.cfg.MaxAlerts)

	rows, err := c.conn.Query(ctx, query)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var results []alertRow
	for rows.Next() {
		var a alertRow
		if err := rows.Scan(&a.Timestamp, &a.RuleName, &a.RuleType, &a.SrcIP, &a.DstIP, &a.Domain, &a.Level); err != nil {
			continue
		}
		results = append(results, a)
	}
	return results, nil
}

func (c *IncidentCorrelator) fetchIOCHits(ctx context.Context, from, to time.Time) ([]alertRow, error) {
	query := fmt.Sprintf(`
		SELECT timestamp, indicator_type, indicator, src_ip, dst_ip, ''
		FROM netsentry.ioc_hits
		WHERE tenant_id = '%s' AND probe_id = '%s'
		  AND timestamp >= toDateTime('%s')
		  AND timestamp <= toDateTime('%s')
		LIMIT %d`,
		c.meta.tenantID, c.meta.probeID,
		from.Format("2006-01-02 15:04:05"), to.Format("2006-01-02 15:04:05"),
		c.cfg.MaxIOCHits)

	rows, err := c.conn.Query(ctx, query)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var results []alertRow
	for rows.Next() {
		var ts time.Time
		var iocType, indicator, srcIP, dstIP, extra string
		if err := rows.Scan(&ts, &iocType, &indicator, &srcIP, &dstIP, &extra); err != nil {
			continue
		}
		domain := ""
		if iocType == "domain" {
			domain = indicator
		}
		results = append(results, alertRow{
			Timestamp: ts,
			RuleName:  "ioc_hit_" + iocType,
			RuleType:  "ioc",
			SrcIP:     srcIP,
			DstIP:     dstIP,
			Domain:    domain,
			Level:     "warning",
		})
	}
	return results, nil
}

func (c *IncidentCorrelator) fetchSecurityEvents(ctx context.Context, from, to time.Time) ([]alertRow, error) {
	query := fmt.Sprintf(`
		SELECT timestamp, event_type, severity, src_ip, dst_ip, domain, kill_chain
		FROM netsentry.security_events
		WHERE tenant_id = '%s' AND probe_id = '%s'
		  AND timestamp >= toDateTime('%s')
		  AND timestamp <= toDateTime('%s')
		LIMIT %d`,
		c.meta.tenantID, c.meta.probeID,
		from.Format("2006-01-02 15:04:05"), to.Format("2006-01-02 15:04:05"),
		c.cfg.MaxIOCHits)

	rows, err := c.conn.Query(ctx, query)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var results []alertRow
	for rows.Next() {
		var ts time.Time
		var eventType, severity, srcIP, dstIP, domain, killChain string
		if err := rows.Scan(&ts, &eventType, &severity, &srcIP, &dstIP, &domain, &killChain); err != nil {
			continue
		}
		results = append(results, alertRow{
			Timestamp: ts,
			RuleName:  eventType,
			RuleType:  killChain,
			SrcIP:     srcIP,
			DstIP:     dstIP,
			Domain:    domain,
			Level:     severity,
		})
	}
	return results, nil
}

func mapKeys(m map[string]bool) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}
