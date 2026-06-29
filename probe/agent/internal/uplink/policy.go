package uplink

import (
	"math/rand"
	"strings"
)

// UploadMode defines how a table's data is handled for uplink.
type UploadMode int

const (
	// UploadFull sends all rows to the server.
	UploadFull UploadMode = iota
	// UploadNone discards all rows (local only).
	UploadNone
	// UploadSummary sends aggregated summaries instead of raw rows.
	UploadSummary
	// UploadSample sends a random fraction of rows.
	UploadSample
)

// UploadPolicy defines per-table upload behaviour.
type UploadPolicy struct {
	Mode       UploadMode
	SampleRate float64 // 0.0–1.0, used when Mode == UploadSample
}

// PolicyConfig maps table names to their upload policies.
type PolicyConfig map[string]UploadPolicy

// DefaultPolicy returns the production-recommended policy config:
//   - alert_logs, dns_sessions, http_sessions, tls_sessions: full (high security value, low volume)
//   - dns_transactions, http_transactions: full
//   - session_flows: summary (aggregated; raw volume too high)
//   - l2_frames: none (local-only)
//   - icmp_sessions: sample 10%
//   - everything else: none
func DefaultPolicy() PolicyConfig {
	return PolicyConfig{
		"alert_logs":        {Mode: UploadFull},
		"dns_sessions":      {Mode: UploadFull},
		"http_sessions":     {Mode: UploadFull},
		"tls_sessions":      {Mode: UploadFull},
		"dns_transactions":  {Mode: UploadFull},
		"http_transactions": {Mode: UploadFull},
		"session_flows":     {Mode: UploadSummary},
		"l2_frames":         {Mode: UploadNone},
		"icmp_sessions":     {Mode: UploadSample, SampleRate: 0.1},
	}
}

// ParsePolicy parses a policy string from config.
// Formats: "full", "none", "summary", "sample_10" (= 10%).
func ParsePolicy(s string) UploadPolicy {
	s = strings.TrimSpace(strings.ToLower(s))
	switch {
	case s == "full":
		return UploadPolicy{Mode: UploadFull}
	case s == "none":
		return UploadPolicy{Mode: UploadNone}
	case s == "summary":
		return UploadPolicy{Mode: UploadSummary}
	case strings.HasPrefix(s, "sample"):
		rate := 0.01
		// parse "sample_10" → 10%
		parts := strings.Split(s, "_")
		if len(parts) == 2 {
			var pct float64
			for _, ch := range parts[1] {
				if ch >= '0' && ch <= '9' {
					pct = pct*10 + float64(ch-'0')
				}
			}
			if pct > 0 && pct <= 100 {
				rate = pct / 100.0
			}
		}
		return UploadPolicy{Mode: UploadSample, SampleRate: rate}
	default:
		return UploadPolicy{Mode: UploadNone}
	}
}

// ShouldSend returns true if the row should be uploaded based on the policy.
func (p UploadPolicy) ShouldSend() bool {
	switch p.Mode {
	case UploadFull:
		return true
	case UploadNone:
		return false
	case UploadSample:
		return rand.Float64() < p.SampleRate
	case UploadSummary:
		// Summary rows are handled separately by the aggregator;
		// raw rows should not be sent.
		return false
	default:
		return false
	}
}

// GetPolicy returns the policy for a table, falling back to UploadNone.
func (pc PolicyConfig) GetPolicy(table string) UploadPolicy {
	if p, ok := pc[table]; ok {
		return p
	}
	return UploadPolicy{Mode: UploadNone}
}
