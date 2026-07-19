package analysis

import "time"

// Config holds the analysis engine configuration.
type Config struct {
	Enabled  bool   `yaml:"enabled"`
	TenantID string `yaml:"-"` // injected from agent config
	ProbeID  string `yaml:"-"` // injected from agent config

	DNSAnomaly  DNSAnomalyConfig  `yaml:"dns_anomaly"`
	Beaconing   BeaconingConfig   `yaml:"beaconing"`
	DomainRisk  DomainRiskConfig  `yaml:"domain_risk"`
	Correlator  CorrelatorConfig  `yaml:"correlator"`
	DailyReport DailyReportConfig `yaml:"daily_report"`
}

type DNSAnomalyConfig struct {
	Enabled              bool    `yaml:"enabled"`
	IntervalSeconds      int     `yaml:"interval_seconds"`
	DGAThreshold         float64 `yaml:"dga_threshold"`
	DGAClusterMin        int     `yaml:"dga_cluster_min"`
	NXDomainRatioThresh  float64 `yaml:"nxdomain_ratio_threshold"`
	NXDomainMinQueries   int     `yaml:"nxdomain_min_queries"`
	TunnelQueryThreshold int     `yaml:"tunnel_query_threshold"`
	TunnelAvgLenThresh   float64 `yaml:"tunnel_avg_len_threshold"`
	MaxResults           int     `yaml:"max_results"`        // query LIMIT per sub-detector (default 50)
	CriticalThreshold    float64 `yaml:"critical_threshold"` // score >= this = critical (default 0.8)
}

type BeaconingConfig struct {
	Enabled           bool    `yaml:"enabled"`
	IntervalSeconds   int     `yaml:"interval_seconds"`
	MinConnections    int     `yaml:"min_connections"`
	MaxStddevSeconds  float64 `yaml:"max_stddev_seconds"`
	MaxJitter         float64 `yaml:"max_jitter"`         // stddev/avg threshold
	MaxResults        int     `yaml:"max_results"`        // query LIMIT (default 100)
	MinGapSeconds     float64 `yaml:"min_gap_seconds"`    // skip gaps below this (default 5)
	MaxGapSeconds     float64 `yaml:"max_gap_seconds"`    // ignore gaps above this (default 7200)
	EmitThreshold     float64 `yaml:"emit_threshold"`     // min score to emit event (default 0.5)
	CriticalThreshold float64 `yaml:"critical_threshold"` // score >= this = critical (default 0.8)
}

type DomainRiskConfig struct {
	Enabled          bool    `yaml:"enabled"`
	IntervalSeconds  int     `yaml:"interval_seconds"`
	TopN             int     `yaml:"top_n"`
	MinRiskThreshold float64 `yaml:"min_risk_threshold"` // emit only if risk >= this (default 0.2)
	WeightDGA        float64 `yaml:"weight_dga"`         // DGA signal weight (default 0.25)
	WeightIOC        float64 `yaml:"weight_ioc"`         // IOC match weight (default 0.20)
	WeightClient     float64 `yaml:"weight_client"`      // client distribution weight (default 0.15)
	WeightNXDomain   float64 `yaml:"weight_nxdomain"`    // NXDOMAIN ratio weight (default 0.10)
	WeightFrequency  float64 `yaml:"weight_frequency"`   // query frequency weight (default 0.15)
	WeightLength     float64 `yaml:"weight_length"`      // domain length weight (default 0.15)
	FrequencyDivisor float64 `yaml:"frequency_divisor"`  // normalize query_count by this (default 500)
}

type CorrelatorConfig struct {
	Enabled           bool    `yaml:"enabled"`
	LookbackSeconds   int     `yaml:"lookback_seconds"`
	MinStages         int     `yaml:"min_stages"`
	MaxAlerts         int     `yaml:"max_alerts"`         // LIMIT for alert queries (default 5000)
	MaxIOCHits        int     `yaml:"max_ioc_hits"`       // LIMIT for IOC hit queries (default 2000)
	CriticalThreshold float64 `yaml:"critical_threshold"` // normalized score >= this = critical (default 0.7)
	HighThreshold     float64 `yaml:"high_threshold"`     // normalized score >= this = high (default 0.4)
}

type DailyReportConfig struct {
	Enabled        bool    `yaml:"enabled"`
	Hour           int     `yaml:"hour"` // UTC hour to run (0-23)
	OutputDir      string  `yaml:"output_dir"`
	TopN           int     `yaml:"top_n"`           // top entities per category (default 10)
	WeightCritical float32 `yaml:"weight_critical"` // risk point per critical alert (default 10)
	WeightWarning  float32 `yaml:"weight_warning"`  // risk point per warning alert (default 2)
	WeightIOC      float32 `yaml:"weight_ioc"`      // risk point per IOC hit (default 5)
	WeightSuricata float32 `yaml:"weight_suricata"` // risk point per Suricata event (default 3)
	MaxRiskScore   float32 `yaml:"max_risk_score"`  // cap for daily risk score (default 100)
}

// Defaults applies default values to zero-value config fields.
func (c *Config) Defaults() {
	// DNS Anomaly
	if c.DNSAnomaly.IntervalSeconds <= 0 {
		c.DNSAnomaly.IntervalSeconds = 300
	}
	if c.DNSAnomaly.DGAThreshold <= 0 {
		c.DNSAnomaly.DGAThreshold = 0.7
	}
	if c.DNSAnomaly.DGAClusterMin <= 0 {
		c.DNSAnomaly.DGAClusterMin = 5
	}
	if c.DNSAnomaly.NXDomainRatioThresh <= 0 {
		c.DNSAnomaly.NXDomainRatioThresh = 0.5
	}
	if c.DNSAnomaly.NXDomainMinQueries <= 0 {
		c.DNSAnomaly.NXDomainMinQueries = 100
	}
	if c.DNSAnomaly.TunnelQueryThreshold <= 0 {
		c.DNSAnomaly.TunnelQueryThreshold = 200
	}
	if c.DNSAnomaly.TunnelAvgLenThresh <= 0 {
		c.DNSAnomaly.TunnelAvgLenThresh = 40
	}
	if c.DNSAnomaly.MaxResults <= 0 {
		c.DNSAnomaly.MaxResults = 50
	}
	if c.DNSAnomaly.CriticalThreshold <= 0 {
		c.DNSAnomaly.CriticalThreshold = 0.8
	}

	// Beaconing
	if c.Beaconing.IntervalSeconds <= 0 {
		c.Beaconing.IntervalSeconds = 3600
	}
	if c.Beaconing.MinConnections <= 0 {
		c.Beaconing.MinConnections = 20
	}
	if c.Beaconing.MaxStddevSeconds <= 0 {
		c.Beaconing.MaxStddevSeconds = 2.0
	}
	if c.Beaconing.MaxJitter <= 0 {
		c.Beaconing.MaxJitter = 0.1
	}
	if c.Beaconing.MaxResults <= 0 {
		c.Beaconing.MaxResults = 100
	}
	if c.Beaconing.MinGapSeconds <= 0 {
		c.Beaconing.MinGapSeconds = 5
	}
	if c.Beaconing.MaxGapSeconds <= 0 {
		c.Beaconing.MaxGapSeconds = 7200
	}
	if c.Beaconing.EmitThreshold <= 0 {
		c.Beaconing.EmitThreshold = 0.5
	}
	if c.Beaconing.CriticalThreshold <= 0 {
		c.Beaconing.CriticalThreshold = 0.8
	}

	// Domain Risk
	if c.DomainRisk.IntervalSeconds <= 0 {
		c.DomainRisk.IntervalSeconds = 3600
	}
	if c.DomainRisk.TopN <= 0 {
		c.DomainRisk.TopN = 100
	}
	if c.DomainRisk.MinRiskThreshold <= 0 {
		c.DomainRisk.MinRiskThreshold = 0.2
	}
	if c.DomainRisk.WeightDGA <= 0 {
		c.DomainRisk.WeightDGA = 0.25
	}
	if c.DomainRisk.WeightIOC <= 0 {
		c.DomainRisk.WeightIOC = 0.20
	}
	if c.DomainRisk.WeightClient <= 0 {
		c.DomainRisk.WeightClient = 0.15
	}
	if c.DomainRisk.WeightNXDomain <= 0 {
		c.DomainRisk.WeightNXDomain = 0.10
	}
	if c.DomainRisk.WeightFrequency <= 0 {
		c.DomainRisk.WeightFrequency = 0.15
	}
	if c.DomainRisk.WeightLength <= 0 {
		c.DomainRisk.WeightLength = 0.15
	}
	if c.DomainRisk.FrequencyDivisor <= 0 {
		c.DomainRisk.FrequencyDivisor = 500
	}

	// Correlator
	if c.Correlator.LookbackSeconds <= 0 {
		c.Correlator.LookbackSeconds = 3600
	}
	if c.Correlator.MinStages <= 0 {
		c.Correlator.MinStages = 3
	}
	if c.Correlator.MaxAlerts <= 0 {
		c.Correlator.MaxAlerts = 5000
	}
	if c.Correlator.MaxIOCHits <= 0 {
		c.Correlator.MaxIOCHits = 2000
	}
	if c.Correlator.CriticalThreshold <= 0 {
		c.Correlator.CriticalThreshold = 0.7
	}
	if c.Correlator.HighThreshold <= 0 {
		c.Correlator.HighThreshold = 0.4
	}

	// Daily Report
	if c.DailyReport.Hour < 0 || c.DailyReport.Hour > 23 {
		c.DailyReport.Hour = 2
	}
	if c.DailyReport.OutputDir == "" {
		c.DailyReport.OutputDir = "results/reports"
	}
	if c.DailyReport.TopN <= 0 {
		c.DailyReport.TopN = 10
	}
	if c.DailyReport.WeightCritical <= 0 {
		c.DailyReport.WeightCritical = 10
	}
	if c.DailyReport.WeightWarning <= 0 {
		c.DailyReport.WeightWarning = 2
	}
	if c.DailyReport.WeightIOC <= 0 {
		c.DailyReport.WeightIOC = 5
	}
	if c.DailyReport.WeightSuricata <= 0 {
		c.DailyReport.WeightSuricata = 3
	}
	if c.DailyReport.MaxRiskScore <= 0 {
		c.DailyReport.MaxRiskScore = 100
	}
}

// Interval helpers
func (c *DNSAnomalyConfig) Interval() time.Duration {
	return time.Duration(c.IntervalSeconds) * time.Second
}
func (c *BeaconingConfig) Interval() time.Duration {
	return time.Duration(c.IntervalSeconds) * time.Second
}
func (c *DomainRiskConfig) Interval() time.Duration {
	return time.Duration(c.IntervalSeconds) * time.Second
}
