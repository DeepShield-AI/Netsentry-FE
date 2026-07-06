// Package mazu implements the MAZU flow-digest anomaly detection engine.
//
// Ported from NetVisor sniffer/internal/mazu. The algorithm mirrors P4 register
// semantics in software: per-packet statistic buckets, flow sequence extraction,
// 5×5 DFT feature matrix (FVG). Heavy inference (AE+OCSVM) is delegated to
// the DeepShield Server in the hybrid architecture.
package mazu

// Config exposes the subset of probe config that MAZU needs.
// Python-related fields are removed — inference is now server-side.
type Config struct {
	MazuWindowSec   float64 // detection window duration in seconds (default 5)
	MazuSampleFlows int     // max flows to sample per window (default 50)
	MazuDecayAlpha  float64 // EWMA decay for historical stats (default 0.7)
}

func (c *Config) GetMazuWindowSecFloat() float64 {
	if c.MazuWindowSec <= 0 {
		return 5.0
	}
	return c.MazuWindowSec
}
