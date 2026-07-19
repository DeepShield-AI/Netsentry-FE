package analysis

import (
	"testing"
	"time"
)

func TestConfig_Defaults(t *testing.T) {
	cfg := Config{}
	cfg.Defaults()

	if cfg.DNSAnomaly.IntervalSeconds != 300 {
		t.Errorf("DNSAnomaly.IntervalSeconds = %d, want 300", cfg.DNSAnomaly.IntervalSeconds)
	}
	if cfg.DNSAnomaly.DGAThreshold != 0.7 {
		t.Errorf("DNSAnomaly.DGAThreshold = %f, want 0.7", cfg.DNSAnomaly.DGAThreshold)
	}
	if cfg.DNSAnomaly.MaxResults != 50 {
		t.Errorf("DNSAnomaly.MaxResults = %d, want 50", cfg.DNSAnomaly.MaxResults)
	}
	if cfg.DNSAnomaly.CriticalThreshold != 0.8 {
		t.Errorf("DNSAnomaly.CriticalThreshold = %f, want 0.8", cfg.DNSAnomaly.CriticalThreshold)
	}
	if cfg.Beaconing.MinConnections != 20 {
		t.Errorf("Beaconing.MinConnections = %d, want 20", cfg.Beaconing.MinConnections)
	}
	if cfg.Beaconing.MaxJitter != 0.1 {
		t.Errorf("Beaconing.MaxJitter = %f, want 0.1", cfg.Beaconing.MaxJitter)
	}
	if cfg.Beaconing.MinGapSeconds != 5 {
		t.Errorf("Beaconing.MinGapSeconds = %f, want 5", cfg.Beaconing.MinGapSeconds)
	}
	if cfg.Beaconing.MaxGapSeconds != 7200 {
		t.Errorf("Beaconing.MaxGapSeconds = %f, want 7200", cfg.Beaconing.MaxGapSeconds)
	}
	if cfg.Beaconing.EmitThreshold != 0.5 {
		t.Errorf("Beaconing.EmitThreshold = %f, want 0.5", cfg.Beaconing.EmitThreshold)
	}
	if cfg.DomainRisk.TopN != 100 {
		t.Errorf("DomainRisk.TopN = %d, want 100", cfg.DomainRisk.TopN)
	}
	if cfg.DomainRisk.WeightDGA != 0.25 {
		t.Errorf("DomainRisk.WeightDGA = %f, want 0.25", cfg.DomainRisk.WeightDGA)
	}
	if cfg.DomainRisk.FrequencyDivisor != 500 {
		t.Errorf("DomainRisk.FrequencyDivisor = %f, want 500", cfg.DomainRisk.FrequencyDivisor)
	}
	if cfg.Correlator.MinStages != 3 {
		t.Errorf("Correlator.MinStages = %d, want 3", cfg.Correlator.MinStages)
	}
	if cfg.Correlator.MaxAlerts != 5000 {
		t.Errorf("Correlator.MaxAlerts = %d, want 5000", cfg.Correlator.MaxAlerts)
	}
	if cfg.Correlator.CriticalThreshold != 0.7 {
		t.Errorf("Correlator.CriticalThreshold = %f, want 0.7", cfg.Correlator.CriticalThreshold)
	}
	if cfg.DailyReport.TopN != 10 {
		t.Errorf("DailyReport.TopN = %d, want 10", cfg.DailyReport.TopN)
	}
	if cfg.DailyReport.WeightCritical != 10 {
		t.Errorf("DailyReport.WeightCritical = %f, want 10", cfg.DailyReport.WeightCritical)
	}
	if cfg.DailyReport.MaxRiskScore != 100 {
		t.Errorf("DailyReport.MaxRiskScore = %f, want 100", cfg.DailyReport.MaxRiskScore)
	}
	// Hour=0 is valid (midnight), so Defaults() won't override it
	if cfg.DailyReport.Hour != 0 {
		t.Errorf("DailyReport.Hour = %d, want 0 (zero-value left alone)", cfg.DailyReport.Hour)
	}
}

func TestConfig_DoesNotOverrideExplicit(t *testing.T) {
	cfg := Config{
		DNSAnomaly: DNSAnomalyConfig{IntervalSeconds: 600, DGAThreshold: 0.9},
		Beaconing:  BeaconingConfig{MinConnections: 50},
	}
	cfg.Defaults()

	if cfg.DNSAnomaly.IntervalSeconds != 600 {
		t.Errorf("should not override explicit IntervalSeconds")
	}
	if cfg.DNSAnomaly.DGAThreshold != 0.9 {
		t.Errorf("should not override explicit DGAThreshold")
	}
	if cfg.Beaconing.MinConnections != 50 {
		t.Errorf("should not override explicit MinConnections")
	}
}

func TestDGAScoreSimple(t *testing.T) {
	tests := []struct {
		domain string
		minS   float64
		maxS   float64
	}{
		{"google.com", 0, 0.3},             // normal
		{"facebook.com", 0, 0.3},           // normal
		{"a1b2c3d4e5f6g7h8.com", 0.4, 1.0}, // DGA-like (SLD is the random part)
		{"xkcd.com", 0, 0.4},               // short, normal
	}
	for _, tc := range tests {
		score := dgaScoreSimple(tc.domain)
		if score < tc.minS || score > tc.maxS {
			t.Errorf("dgaScoreSimple(%q) = %f, want [%f, %f]", tc.domain, score, tc.minS, tc.maxS)
		}
	}
}

func TestClassifyAlertStage(t *testing.T) {
	tests := []struct {
		alert alertRow
		want  string
	}{
		{alertRow{RuleName: "port_scan_detected", RuleType: "anomaly"}, "recon"},
		{alertRow{RuleName: "ioc_hit_domain", RuleType: "ioc"}, "delivery"},
		{alertRow{RuleName: "beaconing", RuleType: "c2_detection"}, "c2"},
		{alertRow{RuleName: "ssh_brute_force", RuleType: "lateral_movement"}, "lateral"},
		{alertRow{RuleName: "data_exfil_large_upload", RuleType: "exfil"}, "exfil"},
		{alertRow{RuleName: "cve_2024_1234", RuleType: "exploit"}, "exploit"},
	}
	for _, tc := range tests {
		got := classifyAlertStage(tc.alert)
		if got != tc.want {
			t.Errorf("classifyAlertStage(%q/%q) = %q, want %q",
				tc.alert.RuleName, tc.alert.RuleType, got, tc.want)
		}
	}
}

func TestIntervalHelpers(t *testing.T) {
	dns := DNSAnomalyConfig{IntervalSeconds: 300}
	if dns.Interval() != 5*time.Minute {
		t.Errorf("DNS interval = %v, want 5m", dns.Interval())
	}

	beacon := BeaconingConfig{IntervalSeconds: 3600}
	if beacon.Interval() != time.Hour {
		t.Errorf("Beaconing interval = %v, want 1h", beacon.Interval())
	}
}

func TestShannonEntropy(t *testing.T) {
	// "aaaa" has entropy 0
	if e := shannonEntropyStr("aaaa"); e != 0 {
		t.Errorf("entropy('aaaa') = %f, want 0", e)
	}
	// "ab" has entropy 1.0
	if e := shannonEntropyStr("ab"); e < 0.99 || e > 1.01 {
		t.Errorf("entropy('ab') = %f, want ~1.0", e)
	}
	// random-looking string should have high entropy
	if e := shannonEntropyStr("a1b2c3d4e5f6g7"); e < 3.0 {
		t.Errorf("entropy of random-like string = %f, want > 3.0", e)
	}
}

func TestEscapeSingleQuote(t *testing.T) {
	if got := escapeSingleQuote("it's"); got != "it\\'s" {
		t.Errorf("escapeSingleQuote(\"it's\") = %q", got)
	}
	if got := escapeSingleQuote("normal"); got != "normal" {
		t.Errorf("escapeSingleQuote(\"normal\") = %q", got)
	}
}
