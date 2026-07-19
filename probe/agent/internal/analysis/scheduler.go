package analysis

import (
	"context"
	"fmt"
	"log/slog"
	"sync"
	"time"

	"github.com/ClickHouse/clickhouse-go/v2/lib/driver"
)

// Engine is the top-level security analysis orchestrator.
// It owns all analyzers, runs them on their configured intervals,
// and manages result persistence.
type Engine struct {
	cfg  Config
	conn driver.Conn
	log  *slog.Logger

	// Analyzers
	dnsDetector *DNSAnomalyDetector
	beaconing   *BeaconingDetector
	domainRisk  *DomainRiskScorer
	correlator  *IncidentCorrelator
	dailyReport *DailyReportGenerator

	// Result buffers for batch insert
	mu            sync.Mutex
	eventBuf      []*SecurityEvent
	domainRiskBuf []*DomainRiskScore
	incidentBuf   []*IncidentChain
	dailyStatsBuf []*DailyStats

	// Flush callback (wired to ClickHouse batch insert)
	flushEvents     func(context.Context, []*SecurityEvent) error
	flushDomainRisk func(context.Context, []*DomainRiskScore) error
	flushIncidents  func(context.Context, []*IncidentChain) error
	flushDailyStats func(context.Context, []*DailyStats) error

	// Latest results (exposed via API)
	latestMu         sync.RWMutex
	latestDNS        []DNSAnomalyResult
	latestBeaconing  []BeaconingResult
	latestDomainRisk []DomainRiskScore
	latestIncidents  []IncidentChain
	latestDailyStats *DailyStats
}

// NewEngine creates and configures the analysis engine.
func NewEngine(cfg Config, conn driver.Conn, log *slog.Logger,
	flushEvents func(context.Context, []*SecurityEvent) error,
	flushDomainRisk func(context.Context, []*DomainRiskScore) error,
	flushIncidents func(context.Context, []*IncidentChain) error,
	flushDailyStats func(context.Context, []*DailyStats) error,
) *Engine {
	cfg.Defaults()

	e := &Engine{
		cfg:             cfg,
		conn:            conn,
		log:             log,
		flushEvents:     flushEvents,
		flushDomainRisk: flushDomainRisk,
		flushIncidents:  flushIncidents,
		flushDailyStats: flushDailyStats,
	}

	emitEvent := func(ev *SecurityEvent) {
		e.mu.Lock()
		e.eventBuf = append(e.eventBuf, ev)
		e.mu.Unlock()
	}
	emitDomainRisk := func(dr *DomainRiskScore) {
		e.mu.Lock()
		e.domainRiskBuf = append(e.domainRiskBuf, dr)
		e.mu.Unlock()
	}
	emitIncident := func(ic *IncidentChain) {
		e.mu.Lock()
		e.incidentBuf = append(e.incidentBuf, ic)
		e.mu.Unlock()
	}
	emitDaily := func(ds *DailyStats) {
		e.mu.Lock()
		e.dailyStatsBuf = append(e.dailyStatsBuf, ds)
		e.mu.Unlock()
	}

	if cfg.DNSAnomaly.Enabled {
		e.dnsDetector = NewDNSAnomalyDetector(cfg.DNSAnomaly, conn, cfg.TenantID, cfg.ProbeID, emitEvent, log.With("analyzer", "dns"))
	}
	if cfg.Beaconing.Enabled {
		e.beaconing = NewBeaconingDetector(cfg.Beaconing, conn, cfg.TenantID, cfg.ProbeID, emitEvent, log.With("analyzer", "beaconing"))
	}
	if cfg.DomainRisk.Enabled {
		e.domainRisk = NewDomainRiskScorer(cfg.DomainRisk, conn, cfg.TenantID, cfg.ProbeID, emitDomainRisk, log.With("analyzer", "domain_risk"))
	}
	if cfg.Correlator.Enabled {
		e.correlator = NewIncidentCorrelator(cfg.Correlator, conn, cfg.TenantID, cfg.ProbeID, emitEvent, emitIncident, log.With("analyzer", "correlator"))
	}
	if cfg.DailyReport.Enabled {
		e.dailyReport = NewDailyReportGenerator(cfg.DailyReport, conn, cfg.TenantID, cfg.ProbeID, emitDaily, log.With("analyzer", "daily_report"))
	}

	return e
}

// Run starts the analysis scheduler. Blocks until ctx is cancelled.
func (e *Engine) Run(ctx context.Context) {
	e.log.Info("analysis engine started",
		"dns_anomaly", e.dnsDetector != nil,
		"beaconing", e.beaconing != nil,
		"domain_risk", e.domainRisk != nil,
		"correlator", e.correlator != nil,
		"daily_report", e.dailyReport != nil)

	// Create per-analyzer tickers
	var wg sync.WaitGroup

	if e.dnsDetector != nil {
		wg.Add(1)
		go func() {
			defer wg.Done()
			e.runPeriodic(ctx, "dns_anomaly", e.cfg.DNSAnomaly.Interval(), func(ctx context.Context) {
				results, _ := e.dnsDetector.Run(ctx)
				e.latestMu.Lock()
				e.latestDNS = results
				e.latestMu.Unlock()
			})
		}()
	}

	if e.beaconing != nil {
		wg.Add(1)
		go func() {
			defer wg.Done()
			e.runPeriodic(ctx, "beaconing", e.cfg.Beaconing.Interval(), func(ctx context.Context) {
				results, _ := e.beaconing.Run(ctx)
				e.latestMu.Lock()
				e.latestBeaconing = results
				e.latestMu.Unlock()
			})
		}()
	}

	if e.domainRisk != nil {
		wg.Add(1)
		go func() {
			defer wg.Done()
			e.runPeriodic(ctx, "domain_risk", e.cfg.DomainRisk.Interval(), func(ctx context.Context) {
				results, _ := e.domainRisk.Run(ctx)
				e.latestMu.Lock()
				e.latestDomainRisk = results
				e.latestMu.Unlock()
			})
		}()
	}

	if e.correlator != nil {
		wg.Add(1)
		go func() {
			defer wg.Done()
			// Correlator runs at same cadence as beaconing (or every 30 min)
			interval := e.cfg.Beaconing.Interval()
			if interval < 30*time.Minute {
				interval = 30 * time.Minute
			}
			e.runPeriodic(ctx, "correlator", interval, func(ctx context.Context) {
				results, _ := e.correlator.Run(ctx)
				e.latestMu.Lock()
				e.latestIncidents = results
				e.latestMu.Unlock()
			})
		}()
	}

	if e.dailyReport != nil {
		wg.Add(1)
		go func() {
			defer wg.Done()
			e.runDaily(ctx)
		}()
	}

	// Flush goroutine: periodically persist buffered results
	wg.Add(1)
	go func() {
		defer wg.Done()
		e.runFlush(ctx)
	}()

	wg.Wait()
	// Final flush
	e.flush(context.Background())
	e.log.Info("analysis engine stopped")
}

// runPeriodic runs fn on the given interval until ctx is done.
func (e *Engine) runPeriodic(ctx context.Context, name string, interval time.Duration, fn func(context.Context)) {
	// Run once immediately
	tctx, cancel := context.WithTimeout(ctx, interval/2)
	fn(tctx)
	cancel()

	ticker := time.NewTicker(interval)
	defer ticker.Stop()

	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			tctx, cancel := context.WithTimeout(ctx, interval/2)
			fn(tctx)
			cancel()
		}
	}
}

// runDaily runs the daily report at the configured hour.
func (e *Engine) runDaily(ctx context.Context) {
	for {
		now := time.Now()
		// Next run at cfg.DailyReport.Hour:00:00 tomorrow (or today if not yet passed)
		next := time.Date(now.Year(), now.Month(), now.Day(), e.cfg.DailyReport.Hour, 0, 0, 0, now.Location())
		if now.After(next) {
			next = next.AddDate(0, 0, 1)
		}
		waitDur := next.Sub(now)

		select {
		case <-ctx.Done():
			return
		case <-time.After(waitDur):
			tctx, cancel := context.WithTimeout(ctx, 5*time.Minute)
			stats, _ := e.dailyReport.Run(tctx, "")
			cancel()
			if stats != nil {
				e.latestMu.Lock()
				e.latestDailyStats = stats
				e.latestMu.Unlock()
			}
		}
	}
}

// runFlush periodically persists buffered results to ClickHouse.
func (e *Engine) runFlush(ctx context.Context) {
	ticker := time.NewTicker(10 * time.Second)
	defer ticker.Stop()

	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			e.flush(ctx)
		}
	}
}

func (e *Engine) flush(ctx context.Context) {
	e.mu.Lock()
	events := e.eventBuf
	domainRisks := e.domainRiskBuf
	incidents := e.incidentBuf
	dailyStats := e.dailyStatsBuf
	e.eventBuf = nil
	e.domainRiskBuf = nil
	e.incidentBuf = nil
	e.dailyStatsBuf = nil
	e.mu.Unlock()

	if len(events) > 0 && e.flushEvents != nil {
		if err := e.flushEvents(ctx, events); err != nil {
			e.log.Warn("analysis: flush events failed", "count", len(events), "err", err)
		}
	}
	if len(domainRisks) > 0 && e.flushDomainRisk != nil {
		if err := e.flushDomainRisk(ctx, domainRisks); err != nil {
			e.log.Warn("analysis: flush domain_risk failed", "count", len(domainRisks), "err", err)
		}
	}
	if len(incidents) > 0 && e.flushIncidents != nil {
		if err := e.flushIncidents(ctx, incidents); err != nil {
			e.log.Warn("analysis: flush incidents failed", "count", len(incidents), "err", err)
		}
	}
	if len(dailyStats) > 0 && e.flushDailyStats != nil {
		if err := e.flushDailyStats(ctx, dailyStats); err != nil {
			e.log.Warn("analysis: flush daily_stats failed", "count", len(dailyStats), "err", err)
		}
	}
}

// ─── API accessors ────────────────────────────────────────────────────────────

func (e *Engine) LatestDNSAnomalies() []DNSAnomalyResult {
	e.latestMu.RLock()
	defer e.latestMu.RUnlock()
	return e.latestDNS
}

func (e *Engine) LatestBeaconing() []BeaconingResult {
	e.latestMu.RLock()
	defer e.latestMu.RUnlock()
	return e.latestBeaconing
}

func (e *Engine) LatestDomainRisk() []DomainRiskScore {
	e.latestMu.RLock()
	defer e.latestMu.RUnlock()
	return e.latestDomainRisk
}

func (e *Engine) LatestIncidents() []IncidentChain {
	e.latestMu.RLock()
	defer e.latestMu.RUnlock()
	return e.latestIncidents
}

func (e *Engine) LatestDailyStats() *DailyStats {
	e.latestMu.RLock()
	defer e.latestMu.RUnlock()
	return e.latestDailyStats
}

// RunManual triggers a specific analyzer on-demand (for API use).
// Results are also cached in the latest* fields so the status/list APIs reflect them.
func (e *Engine) RunManual(ctx context.Context, analyzer string) (any, error) {
	switch analyzer {
	case "dns_anomaly":
		if e.dnsDetector == nil {
			return nil, fmt.Errorf("dns_anomaly not enabled")
		}
		results, err := e.dnsDetector.Run(ctx)
		if err == nil {
			e.latestMu.Lock()
			e.latestDNS = results
			e.latestMu.Unlock()
		}
		return results, err
	case "beaconing":
		if e.beaconing == nil {
			return nil, fmt.Errorf("beaconing not enabled")
		}
		results, err := e.beaconing.Run(ctx)
		if err == nil {
			e.latestMu.Lock()
			e.latestBeaconing = results
			e.latestMu.Unlock()
		}
		return results, err
	case "domain_risk":
		if e.domainRisk == nil {
			return nil, fmt.Errorf("domain_risk not enabled")
		}
		results, err := e.domainRisk.Run(ctx)
		if err == nil {
			e.latestMu.Lock()
			e.latestDomainRisk = results
			e.latestMu.Unlock()
		}
		return results, err
	case "correlator":
		if e.correlator == nil {
			return nil, fmt.Errorf("correlator not enabled")
		}
		results, err := e.correlator.Run(ctx)
		if err == nil {
			e.latestMu.Lock()
			e.latestIncidents = results
			e.latestMu.Unlock()
		}
		return results, err
	case "daily_report":
		if e.dailyReport == nil {
			return nil, fmt.Errorf("daily_report not enabled")
		}
		stats, err := e.dailyReport.Run(ctx, "")
		if err == nil && stats != nil {
			e.latestMu.Lock()
			e.latestDailyStats = stats
			e.latestMu.Unlock()
		}
		return stats, err
	default:
		return nil, fmt.Errorf("unknown analyzer: %s", analyzer)
	}
}
