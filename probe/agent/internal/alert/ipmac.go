// ipmac.go: lightweight IP↔MAC binding tracker for ARP spoofing / rogue
// device detection.
//
// Campus/LAN asset visibility problem: the capture layer already parses
// ARP sender IP/MAC per packet, but nothing previously kept track of
// which MAC last claimed a given IP. This tracker keeps a bounded
// in-memory map and reports a conflict whenever an IP's claimed MAC
// changes — the classic ARP spoofing / gateway-impersonation signature,
// also useful for flagging duplicate-IP misconfigurations.
//
// This is a best-effort heuristic (not a cryptographic guarantee): a
// legitimate NIC swap, DHCP lease change, or failover will also trigger
// one conflict. That's an acceptable SIEM-style trade-off — flag for
// investigation, don't silently drop signal.
package alert

import "sync"

// IPMACWatcher tracks the last-seen MAC for each IP address observed via
// ARP and reports a conflict when the same IP suddenly claims a
// different MAC. Bounded to MaxEntries via oldest-first eviction to
// avoid unbounded growth from a busy or spoofed network.
type IPMACWatcher struct {
	mu      sync.Mutex
	entries map[string]ipmacEntry
	order   []string // insertion order, for O(1)-amortised eviction
	max     int
}

type ipmacEntry struct {
	mac string
}

// DefaultIPMACMaxEntries bounds memory on a busy /16 campus network:
// enough for tens of thousands of distinct hosts.
const DefaultIPMACMaxEntries = 65536

// NewIPMACWatcher creates a watcher. max <= 0 uses DefaultIPMACMaxEntries.
func NewIPMACWatcher(max int) *IPMACWatcher {
	if max <= 0 {
		max = DefaultIPMACMaxEntries
	}
	return &IPMACWatcher{
		entries: make(map[string]ipmacEntry, 1024),
		max:     max,
	}
}

// Check records the (ip, mac) observation and reports whether it
// conflicts with a previously recorded MAC for the same IP. Returns
// (conflict=false, "") on first sighting or when the MAC matches the
// last-known binding. Empty ip/mac are ignored (returns no conflict).
func (w *IPMACWatcher) Check(ip, mac string) (conflict bool, oldMAC string) {
	if ip == "" || mac == "" {
		return false, ""
	}
	w.mu.Lock()
	defer w.mu.Unlock()

	prev, ok := w.entries[ip]
	if !ok {
		w.entries[ip] = ipmacEntry{mac: mac}
		w.order = append(w.order, ip)
		if len(w.order) > w.max {
			// Evict oldest. Amortised O(1): the map lookup below simply
			// misses if this ip was already overwritten since insertion.
			victim := w.order[0]
			w.order = w.order[1:]
			delete(w.entries, victim)
		}
		return false, ""
	}
	if prev.mac == mac {
		return false, ""
	}
	// Conflict: update to the new claim (so we don't re-alert every
	// packet — only on each *change*) and report the old value.
	w.entries[ip] = ipmacEntry{mac: mac}
	return true, prev.mac
}

// Len returns the current number of tracked IP→MAC bindings.
func (w *IPMACWatcher) Len() int {
	w.mu.Lock()
	defer w.mu.Unlock()
	return len(w.entries)
}
