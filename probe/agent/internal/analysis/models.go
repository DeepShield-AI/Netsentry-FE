// Package analysis implements the security analysis engine for NetSentry.
//
// Architecture:
//   - Scheduler drives periodic analysis tasks (L2 5-min, L3 hourly, L5 daily).
//   - Each analyzer reads from ClickHouse, produces SecurityEvent/DomainRisk/etc.
//   - Results are batch-inserted into dedicated ClickHouse tables.
//   - HTTP API exposes current analysis state and manual trigger endpoints.
package analysis

import "time"

// ─── Result models ────────────────────────────────────────────────────────────

// SecurityEvent is a detection result produced by any analyzer. Persisted to
// the security_events table and also forwarded to alert_logs if severity >= warning.
type SecurityEvent struct {
	TenantID  string    `json:"tenant_id" ch:"tenant_id"`
	ProbeID   string    `json:"probe_id" ch:"probe_id"`
	Timestamp time.Time `json:"timestamp" ch:"timestamp"`
	EventType string    `json:"event_type" ch:"event_type"` // dns_anomaly, beaconing, tls_anomaly, ...
	Severity  string    `json:"severity" ch:"severity"`     // info, warning, critical
	SrcIP     string    `json:"src_ip" ch:"src_ip"`
	DstIP     string    `json:"dst_ip,omitempty" ch:"dst_ip"`
	Domain    string    `json:"domain,omitempty" ch:"domain"`
	Port      uint16    `json:"port,omitempty" ch:"port"`
	Score     float32   `json:"score" ch:"score"`         // 0-1 confidence
	Details   string    `json:"details" ch:"details"`     // JSON blob with analyzer-specific info
	KillChain string    `json:"kill_chain" ch:"kill_chain"` // MITRE stage: recon, delivery, exploit, install, c2, lateral, exfil
}

// DomainRiskScore is the risk assessment for a single domain.
type DomainRiskScore struct {
	TenantID    string    `json:"tenant_id" ch:"tenant_id"`
	ProbeID     string    `json:"probe_id" ch:"probe_id"`
	Timestamp   time.Time `json:"timestamp" ch:"timestamp"`
	Domain      string    `json:"domain" ch:"domain"`
	RiskScore   float32   `json:"risk_score" ch:"risk_score"`
	DGAScore    float32   `json:"dga_score" ch:"dga_score"`
	IOCMatched  uint8     `json:"ioc_matched" ch:"ioc_matched"`
	ClientCount uint32    `json:"client_count" ch:"client_count"`
	QueryCount  uint32    `json:"query_count" ch:"query_count"`
	Factors     string    `json:"factors" ch:"factors"` // JSON: scoring breakdown
}

// IncidentChain is a correlated multi-stage attack event.
type IncidentChain struct {
	TenantID        string    `json:"tenant_id" ch:"tenant_id"`
	ProbeID         string    `json:"probe_id" ch:"probe_id"`
	IncidentID      uint64    `json:"incident_id" ch:"incident_id"`
	CreatedAt       time.Time `json:"created_at" ch:"created_at"`
	UpdatedAt       time.Time `json:"updated_at" ch:"updated_at"`
	Severity        string    `json:"severity" ch:"severity"` // low/medium/high/critical
	Score           float32   `json:"score" ch:"score"`
	KillChainStages []string  `json:"kill_chain_stages" ch:"kill_chain_stages"`
	InvolvedSrcIPs  []string  `json:"involved_src_ips" ch:"involved_src_ips"`
	InvolvedDstIPs  []string  `json:"involved_dst_ips" ch:"involved_dst_ips"`
	InvolvedDomains []string  `json:"involved_domains" ch:"involved_domains"`
	AlertIDs        []uint64  `json:"alert_ids" ch:"alert_ids"`
	Summary         string    `json:"summary" ch:"summary"`
}

// DailyStats is the per-day security posture summary.
type DailyStats struct {
	TenantID     string   `json:"tenant_id" ch:"tenant_id"`
	ProbeID      string   `json:"probe_id" ch:"probe_id"`
	Date         string   `json:"date" ch:"date"` // YYYY-MM-DD
	TotalFlows   uint64   `json:"total_flows" ch:"total_flows"`
	TotalBytes   uint64   `json:"total_bytes" ch:"total_bytes"`
	UniqueSrcIPs uint32   `json:"unique_src_ips" ch:"unique_src_ips"`
	UniqueDstIPs uint32   `json:"unique_dst_ips" ch:"unique_dst_ips"`
	AlertInfo    uint32   `json:"alert_info" ch:"alert_info"`
	AlertWarning uint32   `json:"alert_warning" ch:"alert_warning"`
	AlertCrit    uint32   `json:"alert_critical" ch:"alert_critical"`
	IOCHitCount  uint32   `json:"ioc_hit_count" ch:"ioc_hit_count"`
	SuricataCount uint32  `json:"suricata_count" ch:"suricata_count"`
	TopSrcIPs    []string `json:"top_src_ips" ch:"top_src_ips"`
	TopDstIPs    []string `json:"top_dst_ips" ch:"top_dst_ips"`
	TopDomains   []string `json:"top_domains" ch:"top_domains"`
	RiskScore    float32  `json:"risk_score" ch:"risk_score"`
}

// BeaconingResult is a detected periodic callback pattern.
type BeaconingResult struct {
	SrcIP      string  `json:"src_ip"`
	DstIP      string  `json:"dst_ip"`
	DstPort    uint16  `json:"dst_port"`
	ConnCount  int     `json:"conn_count"`
	AvgGapSec  float64 `json:"avg_gap_sec"`
	StdDevSec  float64 `json:"stddev_sec"`
	Jitter     float64 `json:"jitter"` // stddev/avg — lower = more suspicious
	Score      float32 `json:"score"`
}

// DNSAnomalyResult is a detected DNS anomaly.
type DNSAnomalyResult struct {
	ClientIP     string   `json:"client_ip"`
	AnomalyType  string   `json:"anomaly_type"` // dga_cluster, nxdomain_storm, dns_tunnel
	DomainCount  int      `json:"domain_count,omitempty"`
	Domains      []string `json:"domains,omitempty"`
	NXRatio      float64  `json:"nx_ratio,omitempty"`
	TotalQueries int      `json:"total_queries,omitempty"`
	AvgQueryLen  float64  `json:"avg_query_len,omitempty"`
	Score        float32  `json:"score"`
}
