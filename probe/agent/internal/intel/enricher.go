package intel

import (
	"context"
	"log/slog"
	"sync"
	"time"

	"siteguard/probe/agent/internal/uplink"
)

// Enricher asynchronously queries the DeepShield Server's intel lookup API
// to check IP/domain reputation. Each lookup consumes tokens on the server.
// It deduplicates lookups for the same indicator within a TTL window.
type Enricher struct {
	client *uplink.Client
	mu     sync.Mutex
	seen   map[string]time.Time // indicator → last lookup time
	ttl    time.Duration
	logger *slog.Logger

	// Results are cached for the dashboard
	cacheMu sync.RWMutex
	hits    []IntelHit
	maxHits int
}

// IntelHit records a positive threat intelligence match.
type IntelHit struct {
	Indicator  string    `json:"indicator"`
	Type       string    `json:"type"`
	Source     string    `json:"source"`
	Severity   string    `json:"severity"`
	Confidence int       `json:"confidence"`
	LookedUpAt time.Time `json:"looked_up_at"`
	TokenCost  int       `json:"token_cost"`
}

// NewEnricher creates an intel enricher that queries the server.
func NewEnricher(client *uplink.Client, logger *slog.Logger) *Enricher {
	if logger == nil {
		logger = slog.Default()
	}
	return &Enricher{
		client:  client,
		seen:    make(map[string]time.Time),
		ttl:     5 * time.Minute,
		logger:  logger,
		maxHits: 1000,
	}
}

// LookupIP checks an IP against the server's threat intel database.
// Returns true if the IP is known-bad. Non-blocking: skips if recently checked.
func (e *Enricher) LookupIP(ip string) (hit bool) {
	if e.client == nil || ip == "" {
		return false
	}
	if e.recentlyChecked(ip) {
		return false
	}
	e.markChecked(ip)

	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()

		result, tokens, err := e.client.IntelLookupIP(ctx, ip)
		if err != nil {
			e.logger.Debug("[intel] IP lookup failed", "ip", ip, "err", err)
			return
		}
		if result.Found {
			e.logger.Info("[intel] IP hit", "ip", ip, "source", result.Source, "severity", result.Severity, "tokens", tokens)
			e.recordHit(IntelHit{
				Indicator:  ip,
				Type:       "ip",
				Source:     result.Source,
				Severity:   result.Severity,
				Confidence: result.Confidence,
				LookedUpAt: time.Now(),
				TokenCost:  tokens,
			})
		}
	}()
	return false // async, caller doesn't block
}

// LookupDomain checks a domain against the server's threat intel database.
// Returns true if the domain is known-bad. Non-blocking: skips if recently checked.
func (e *Enricher) LookupDomain(domain string) (hit bool) {
	if e.client == nil || domain == "" {
		return false
	}
	if e.recentlyChecked(domain) {
		return false
	}
	e.markChecked(domain)

	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()

		result, tokens, err := e.client.IntelLookupDomain(ctx, domain)
		if err != nil {
			e.logger.Debug("[intel] domain lookup failed", "domain", domain, "err", err)
			return
		}
		if result.Found {
			e.logger.Info("[intel] domain hit", "domain", domain, "source", result.Source, "severity", result.Severity, "tokens", tokens)
			e.recordHit(IntelHit{
				Indicator:  domain,
				Type:       "domain",
				Source:     result.Source,
				Severity:   result.Severity,
				Confidence: result.Confidence,
				LookedUpAt: time.Now(),
				TokenCost:  tokens,
			})
		}
	}()
	return false
}

// BatchLookup checks multiple indicators at once. Async, deduplicates.
func (e *Enricher) BatchLookup(indicators []string, iocType string) {
	if e.client == nil || len(indicators) == 0 {
		return
	}

	// Filter out recently-checked
	var toCheck []string
	for _, ind := range indicators {
		if ind != "" && !e.recentlyChecked(ind) {
			e.markChecked(ind)
			toCheck = append(toCheck, ind)
		}
	}
	if len(toCheck) == 0 {
		return
	}

	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()

		resp, err := e.client.IntelLookup(ctx, toCheck, iocType)
		if err != nil {
			e.logger.Debug("[intel] batch lookup failed", "count", len(toCheck), "err", err)
			return
		}

		for _, r := range resp.Results {
			if r.Found {
				e.logger.Info("[intel] batch hit", "indicator", r.Indicator, "type", r.Type, "source", r.Source)
				e.recordHit(IntelHit{
					Indicator:  r.Indicator,
					Type:       r.Type,
					Source:     r.Source,
					Severity:   r.Severity,
					Confidence: r.Confidence,
					LookedUpAt: time.Now(),
					TokenCost:  1,
				})
			}
		}
	}()
}

// RecentHits returns recent positive hits (for dashboard display).
func (e *Enricher) RecentHits() []IntelHit {
	e.cacheMu.RLock()
	defer e.cacheMu.RUnlock()
	out := make([]IntelHit, len(e.hits))
	copy(out, e.hits)
	return out
}

// GC removes stale dedup entries.
func (e *Enricher) GC() {
	e.mu.Lock()
	defer e.mu.Unlock()
	cutoff := time.Now().Add(-e.ttl)
	for k, t := range e.seen {
		if t.Before(cutoff) {
			delete(e.seen, k)
		}
	}
}

func (e *Enricher) recentlyChecked(indicator string) bool {
	e.mu.Lock()
	defer e.mu.Unlock()
	t, ok := e.seen[indicator]
	if !ok {
		return false
	}
	return time.Since(t) < e.ttl
}

func (e *Enricher) markChecked(indicator string) {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.seen[indicator] = time.Now()
}

func (e *Enricher) recordHit(h IntelHit) {
	e.cacheMu.Lock()
	defer e.cacheMu.Unlock()
	e.hits = append(e.hits, h)
	if len(e.hits) > e.maxHits {
		e.hits = e.hits[len(e.hits)-e.maxHits:]
	}
}
