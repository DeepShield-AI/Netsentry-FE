package pipeline

import "sync"

// ipIntern is a concurrent string deduplication cache for IP addresses.
// On a typical network the number of unique IPs is bounded (< 50K), so
// after a short warm-up phase every ipFromBytes call hits the fast-path
// (sync.Map.Load = one atomic pointer read, zero allocation).
//
// This eliminates millions of redundant string allocations per second:
// at 10Mpps with 5K unique IPs, 99.95% of ipFromBytes calls become
// free pointer loads instead of 15-byte heap allocations.
//
// Safe for concurrent use from multiple pump goroutines.
type ipIntern struct {
	m sync.Map // map[string]string
}

// Intern returns a canonical copy of s. If s was seen before, the
// previously-allocated string is returned (zero new allocation).
func (ip *ipIntern) Intern(s string) string {
	if s == "" {
		return ""
	}
	if existing, ok := ip.m.Load(s); ok {
		return existing.(string)
	}
	// Slow path: first time seeing this IP. LoadOrStore ensures only one
	// copy survives across concurrent goroutines.
	actual, _ := ip.m.LoadOrStore(s, s)
	return actual.(string)
}
