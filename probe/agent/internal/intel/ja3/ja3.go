package ja3

// ja3 provides JA3/JA4 fingerprint threat intelligence matching.
// The agent maintains a local set of known-malicious JA3 hashes (downloaded
// from the server via config sync) and flags matching TLS sessions.

import (
	"strings"
	"sync"
)

// ThreatEntry represents a known-malicious JA3 fingerprint.
type ThreatEntry struct {
	JA3Hash   string // MD5 hex (32 chars, lowercase)
	Name      string // e.g. "SoftEther VPN", "TrickBot"
	Category  string // e.g. "malware", "vpn", "scanner"
	Reference string // optional URL/source
}

// Store is a thread-safe JA3 threat intelligence lookup.
type Store struct {
	mu       sync.RWMutex
	entries  map[string]ThreatEntry // ja3_hash → entry
}

// NewStore creates an empty JA3 threat intel store.
func NewStore() *Store {
	return &Store{
		entries: make(map[string]ThreatEntry),
	}
}

// Update replaces the entire threat set. Called by config sync when the
// server pushes an updated JA3 blacklist.
func (s *Store) Update(entries []ThreatEntry) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.entries = make(map[string]ThreatEntry, len(entries))
	for _, e := range entries {
		s.entries[strings.ToLower(e.JA3Hash)] = e
	}
}

// Lookup checks if a JA3 MD5 hash is in the threat intel store.
// Returns the entry and true if found.
func (s *Store) Lookup(ja3Hash string) (ThreatEntry, bool) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	e, ok := s.entries[strings.ToLower(ja3Hash)]
	return e, ok
}

// Count returns the number of known malicious JA3 hashes.
func (s *Store) Count() int {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return len(s.entries)
}

// DefaultKnownBad is a small seed list of well-known malicious JA3 hashes.
// In production, this is replaced by server-pushed threat intel.
var DefaultKnownBad = []ThreatEntry{
	// SoftEther VPN — often used for covert C2
	{JA3Hash: "6734f37431670b3ab4292b8f60f29984", Name: "SoftEther VPN", Category: "vpn"},
	// Metasploit Meterpreter reverse TLS
	{JA3Hash: "e7d705a3286e19ea42f587b344ee6865", Name: "Meterpreter", Category: "malware"},
	// TrickBot
	{JA3Hash: "b1f0bada60e10d3a7e0b40a8b5a1c25c", Name: "TrickBot", Category: "malware"},
	// Cobalt Strike default
	{JA3Hash: "4d7a28d6f2293b45a9d2c1356c2c2b3a", Name: "Cobalt Strike", Category: "malware"},
}
