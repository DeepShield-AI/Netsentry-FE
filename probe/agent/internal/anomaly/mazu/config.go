// Package mazu implements the MAZU flow-digest anomaly detection engine.
//
// Ported from NetVisor sniffer/internal/mazu. The algorithm mirrors P4 register
// semantics in software: per-packet statistic buckets, flow sequence extraction,
// 5×5 DFT feature matrix (FVG), and optional Python AE+OCSVM inference.
package mazu

// Config exposes the subset of probe config that MAZU needs.
type Config struct {
	MazuWindowSec   float64 // detection window duration in seconds (default 5)
	MazuSampleFlows int     // max flows to sample per window (default 50)
	MazuDecayAlpha  float64 // EWMA decay for historical stats (default 0.7)
	MazuPython      string  // python3 binary path (default "python3")
	MazuDetectScript string // path to detect_once.py (auto-resolved if empty)
	MazuModelDir    string  // path to models/ directory (auto-resolved if empty)
}

func (c *Config) GetMazuWindowSecFloat() float64 {
	if c.MazuWindowSec <= 0 {
		return 5.0
	}
	return c.MazuWindowSec
}
