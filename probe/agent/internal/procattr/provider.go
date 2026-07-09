package procattr

import (
	"log"
	"time"
)

// Provider is the unified interface for process attribution.
// Both EBPFAttributor and Attributor (/proc polling) implement this.
type Provider interface {
	Lookup(localPort uint16) (ProcEntry, bool)
	Lookup6(localPort uint16) (ProcEntry, bool)
}

// NewProvider creates the best available process attribution provider.
// It tries eBPF first (real-time, sub-µs accuracy). If eBPF is unavailable
// (no CAP_BPF, kernel too old, BTF missing), it falls back to /proc polling.
//
// The returned cleanup function must be called on shutdown.
func NewProvider(pollInterval time.Duration) (Provider, func()) {
	// Try eBPF-based attributor first.
	ea, err := NewEBPF()
	if err == nil {
		log.Printf("procattr: using eBPF socket trace (real-time PID attribution)")
		return ea, func() { ea.Close() }
	}
	log.Printf("procattr: eBPF unavailable (%v), falling back to /proc polling", err)

	// Fall back to /proc polling.
	a := New(pollInterval)
	go a.Run()
	return a, func() { a.Stop() }
}
