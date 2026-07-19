package analysis

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"math"
	"time"

	"github.com/ClickHouse/clickhouse-go/v2/lib/driver"
)

// DomainRiskScorer computes risk scores for domains based on multiple signals:
//   - DGA score (entropy, character distribution)
//   - IOC match status
//   - Client distribution anomaly
//   - NXDOMAIN ratio
//   - Query frequency
type DomainRiskScorer struct {
	cfg  DomainRiskConfig
	conn driver.Conn
	emit func(*DomainRiskScore)
	log  *slog.Logger
	meta struct{ tenantID, probeID string }
}

func NewDomainRiskScorer(cfg DomainRiskConfig, conn driver.Conn, tenantID, probeID string, emit func(*DomainRiskScore), log *slog.Logger) *DomainRiskScorer {
	return &DomainRiskScorer{
		cfg:  cfg,
		conn: conn,
		emit: emit,
		log:  log,
		meta: struct{ tenantID, probeID string }{tenantID, probeID},
	}
}

// Run computes domain risk scores for the past window and persists them.
func (d *DomainRiskScorer) Run(ctx context.Context) ([]DomainRiskScore, error) {
	now := time.Now()
	windowStart := now.Add(-time.Duration(d.cfg.IntervalSeconds) * time.Second)

	// Step 1: Get domain statistics from DNS transactions
	query := fmt.Sprintf(`
		SELECT domain,
		       count() AS query_count,
		       uniq(client_ip) AS client_count,
		       countIf(rcode = 3) AS nx_count,
		       avg(length(domain)) AS avg_len
		FROM netsentry.dns_transactions
		WHERE tenant_id = '%s'
		  AND probe_id = '%s'
		  AND query_ts >= toDateTime('%s')
		  AND query_ts <= toDateTime('%s')
		  AND domain != ''
		GROUP BY domain
		HAVING query_count >= 3
		ORDER BY query_count DESC
		LIMIT %d`,
		d.meta.tenantID, d.meta.probeID,
		windowStart.Format("2006-01-02 15:04:05"), now.Format("2006-01-02 15:04:05"),
		d.cfg.TopN)

	rows, err := d.conn.Query(ctx, query)
	if err != nil {
		return nil, fmt.Errorf("domain_risk query: %w", err)
	}
	defer rows.Close()

	type domainStats struct {
		domain      string
		queryCount  uint64
		clientCount uint64
		nxCount     uint64
		avgLen      float64
	}

	var domains []domainStats
	for rows.Next() {
		var ds domainStats
		if err := rows.Scan(&ds.domain, &ds.queryCount, &ds.clientCount, &ds.nxCount, &ds.avgLen); err != nil {
			continue
		}
		domains = append(domains, ds)
	}
	rows.Close()

	// Step 2: Check IOC matches
	iocMatches := make(map[string]bool)
	if len(domains) > 0 {
		domainNames := make([]string, len(domains))
		for i, ds := range domains {
			domainNames[i] = ds.domain
		}
		iocMatches = d.checkIOCMatches(ctx, domainNames)
	}

	// Step 3: Compute risk scores
	var results []DomainRiskScore
	for _, ds := range domains {
		dgaScore := float32(dgaScoreSimple(ds.domain))
		nxRatio := float64(0)
		if ds.queryCount > 0 {
			nxRatio = float64(ds.nxCount) / float64(ds.queryCount)
		}

		factors := map[string]float64{
			"dga_score":       float64(dgaScore),
			"ioc_match":       0,
			"client_anomaly":  0,
			"nxdomain_ratio":  nxRatio,
			"query_frequency": 0,
			"length_anomaly":  0,
		}

		var riskScore float64

		// DGA component
		riskScore += float64(dgaScore) * d.cfg.WeightDGA

		// IOC match
		if iocMatches[ds.domain] {
			riskScore += d.cfg.WeightIOC
			factors["ioc_match"] = 1.0
		}

		// Client distribution anomaly: single client = more suspicious
		if ds.clientCount == 1 {
			riskScore += d.cfg.WeightClient
			factors["client_anomaly"] = 1.0
		} else if ds.clientCount <= 3 {
			val := d.cfg.WeightClient * (1.0 - float64(ds.clientCount-1)/3.0)
			riskScore += val
			factors["client_anomaly"] = val / d.cfg.WeightClient
		}

		// NXDOMAIN ratio
		if nxRatio > 0.5 {
			riskScore += d.cfg.WeightNXDomain
		} else if nxRatio > 0.1 {
			riskScore += d.cfg.WeightNXDomain * (nxRatio - 0.1) / 0.4
		}

		// Query frequency anomaly
		qfScore := math.Min(1.0, float64(ds.queryCount)/d.cfg.FrequencyDivisor)
		riskScore += qfScore * d.cfg.WeightFrequency
		factors["query_frequency"] = qfScore

		// Length anomaly
		lenScore := 0.0
		if ds.avgLen > 50 {
			lenScore = 1.0
		} else if ds.avgLen > 30 {
			lenScore = (ds.avgLen - 30) / 20.0
		}
		riskScore += lenScore * d.cfg.WeightLength
		factors["length_anomaly"] = lenScore

		if riskScore > 1.0 {
			riskScore = 1.0
		}

		// Only emit domains with meaningful risk
		if riskScore < d.cfg.MinRiskThreshold {
			continue
		}

		factorsJSON, _ := json.Marshal(factors)
		iocBit := uint8(0)
		if iocMatches[ds.domain] {
			iocBit = 1
		}

		result := DomainRiskScore{
			TenantID:    d.meta.tenantID,
			ProbeID:     d.meta.probeID,
			Timestamp:   now,
			Domain:      ds.domain,
			RiskScore:   float32(riskScore),
			DGAScore:    dgaScore,
			IOCMatched:  iocBit,
			ClientCount: uint32(ds.clientCount),
			QueryCount:  uint32(ds.queryCount),
			Factors:     string(factorsJSON),
		}
		results = append(results, result)
		d.emit(&result)
	}

	if len(results) > 0 {
		d.log.Info("domain_risk: scored", "count", len(results), "high_risk", countHighRisk(results))
	}
	return results, nil
}

// checkIOCMatches checks if domains appear in the IOC table.
func (d *DomainRiskScorer) checkIOCMatches(ctx context.Context, domains []string) map[string]bool {
	result := make(map[string]bool)
	// Build IN clause (batch of up to 100)
	batch := domains
	if len(batch) > 100 {
		batch = batch[:100]
	}

	var domainList string
	for i, dom := range batch {
		if i > 0 {
			domainList += ","
		}
		domainList += "'" + escapeSingleQuote(dom) + "'"
	}

	query := fmt.Sprintf(`
		SELECT DISTINCT indicator
		FROM netsentry.iocs_local
		WHERE indicator IN (%s)
		  AND indicator_type = 'domain'`,
		domainList)

	rows, err := d.conn.Query(ctx, query)
	if err != nil {
		d.log.Warn("domain_risk: ioc check failed", "err", err)
		return result
	}
	defer rows.Close()

	for rows.Next() {
		var indicator string
		if err := rows.Scan(&indicator); err == nil {
			result[indicator] = true
		}
	}
	return result
}

func countHighRisk(scores []DomainRiskScore) int {
	n := 0
	for i := range scores {
		if scores[i].RiskScore > 0.7 {
			n++
		}
	}
	return n
}

func escapeSingleQuote(s string) string {
	result := make([]byte, 0, len(s))
	for i := 0; i < len(s); i++ {
		if s[i] == '\'' {
			result = append(result, '\\', '\'')
		} else {
			result = append(result, s[i])
		}
	}
	return string(result)
}
