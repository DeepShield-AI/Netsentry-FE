package analysis

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"math"
	"strings"
	"time"
	"unicode"

	"github.com/ClickHouse/clickhouse-go/v2/lib/driver"
)

// DNSAnomalyDetector runs periodic DNS anomaly analysis:
//   - DGA cluster detection
//   - NXDOMAIN storm detection
//   - DNS tunnel detection
type DNSAnomalyDetector struct {
	cfg  DNSAnomalyConfig
	conn driver.Conn
	emit func(*SecurityEvent)
	log  *slog.Logger
	meta struct{ tenantID, probeID string }
}

func NewDNSAnomalyDetector(cfg DNSAnomalyConfig, conn driver.Conn, tenantID, probeID string, emit func(*SecurityEvent), log *slog.Logger) *DNSAnomalyDetector {
	return &DNSAnomalyDetector{
		cfg:  cfg,
		conn: conn,
		emit: emit,
		log:  log,
		meta: struct{ tenantID, probeID string }{tenantID, probeID},
	}
}

// Run executes all DNS anomaly checks for the given time window.
func (d *DNSAnomalyDetector) Run(ctx context.Context) ([]DNSAnomalyResult, error) {
	now := time.Now()
	windowStart := now.Add(-time.Duration(d.cfg.IntervalSeconds) * time.Second)

	var results []DNSAnomalyResult

	// 1. DGA cluster detection
	dgaResults, err := d.detectDGAClusters(ctx, windowStart, now)
	if err != nil {
		d.log.Warn("dns_anomaly: dga cluster check failed", "err", err)
	} else {
		results = append(results, dgaResults...)
	}

	// 2. NXDOMAIN storm detection
	nxResults, err := d.detectNXDOMAINStorm(ctx, windowStart, now)
	if err != nil {
		d.log.Warn("dns_anomaly: nxdomain storm check failed", "err", err)
	} else {
		results = append(results, nxResults...)
	}

	// 3. DNS tunnel detection
	tunnelResults, err := d.detectDNSTunnel(ctx, windowStart, now)
	if err != nil {
		d.log.Warn("dns_anomaly: tunnel check failed", "err", err)
	} else {
		results = append(results, tunnelResults...)
	}

	// Emit security events
	for i := range results {
		r := &results[i]
		details, _ := json.Marshal(r)
		killChain := "c2"
		if r.AnomalyType == "nxdomain_storm" {
			killChain = "recon"
		}
		severity := "warning"
		if float64(r.Score) >= d.cfg.CriticalThreshold {
			severity = "critical"
		}
		d.emit(&SecurityEvent{
			TenantID:  d.meta.tenantID,
			ProbeID:   d.meta.probeID,
			Timestamp: now,
			EventType: "dns_anomaly",
			Severity:  severity,
			SrcIP:     r.ClientIP,
			Score:     r.Score,
			Details:   string(details),
			KillChain: killChain,
		})
	}

	if len(results) > 0 {
		d.log.Info("dns_anomaly: detections", "count", len(results))
	}
	return results, nil
}

// detectDGAClusters finds clients with many high-DGA-score domains in the window.
func (d *DNSAnomalyDetector) detectDGAClusters(ctx context.Context, from, to time.Time) ([]DNSAnomalyResult, error) {
	// Query: for each client IP, count distinct domains that look like DGA.
	// We compute DGA-likeness using domain length + digit ratio + entropy approximation.
	query := fmt.Sprintf(`
		SELECT client_ip,
		       groupArray(DISTINCT domain) AS domains,
		       count(DISTINCT domain) AS domain_count
		FROM netsentry.dns_transactions
		WHERE tenant_id = '%s'
		  AND probe_id = '%s'
		  AND query_ts >= toDateTime('%s')
		  AND query_ts <= toDateTime('%s')
		  AND domain != ''
		  AND (length(domain) > 15 OR domain LIKE '%%[0-9]%%[0-9]%%[0-9]%%')
		GROUP BY client_ip
		HAVING domain_count >= %d
		ORDER BY domain_count DESC
		LIMIT %d`,
		d.meta.tenantID, d.meta.probeID,
		from.Format("2006-01-02 15:04:05"), to.Format("2006-01-02 15:04:05"),
		d.cfg.DGAClusterMin, d.cfg.MaxResults)

	rows, err := d.conn.Query(ctx, query)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var results []DNSAnomalyResult
	for rows.Next() {
		var clientIP string
		var domains []string
		var domainCount uint64
		if err := rows.Scan(&clientIP, &domains, &domainCount); err != nil {
			continue
		}

		// Post-filter: compute actual DGA scores
		var highDGA []string
		for _, dom := range domains {
			if dgaScoreSimple(dom) >= d.cfg.DGAThreshold {
				highDGA = append(highDGA, dom)
			}
		}
		if len(highDGA) < d.cfg.DGAClusterMin {
			continue
		}

		// Limit stored domains to 20
		stored := highDGA
		if len(stored) > 20 {
			stored = stored[:20]
		}

		results = append(results, DNSAnomalyResult{
			ClientIP:    clientIP,
			AnomalyType: "dga_cluster",
			DomainCount: len(highDGA),
			Domains:     stored,
			Score:       float32(math.Min(1.0, float64(len(highDGA))/float64(d.cfg.DGAClusterMin*3))),
		})
	}
	return results, nil
}

// detectNXDOMAINStorm finds clients with abnormally high NXDOMAIN ratios.
func (d *DNSAnomalyDetector) detectNXDOMAINStorm(ctx context.Context, from, to time.Time) ([]DNSAnomalyResult, error) {
	query := fmt.Sprintf(`
		SELECT client_ip,
		       count() AS total,
		       countIf(rcode = 3) AS nx_count
		FROM netsentry.dns_transactions
		WHERE tenant_id = '%s'
		  AND probe_id = '%s'
		  AND query_ts >= toDateTime('%s')
		  AND query_ts <= toDateTime('%s')
		GROUP BY client_ip
		HAVING total >= %d AND nx_count * 1.0 / total >= %f
		ORDER BY nx_count DESC
		LIMIT %d`,
		d.meta.tenantID, d.meta.probeID,
		from.Format("2006-01-02 15:04:05"), to.Format("2006-01-02 15:04:05"),
		d.cfg.NXDomainMinQueries, d.cfg.NXDomainRatioThresh, d.cfg.MaxResults)

	rows, err := d.conn.Query(ctx, query)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var results []DNSAnomalyResult
	for rows.Next() {
		var clientIP string
		var total, nxCount uint64
		if err := rows.Scan(&clientIP, &total, &nxCount); err != nil {
			continue
		}
		ratio := float64(nxCount) / float64(total)
		results = append(results, DNSAnomalyResult{
			ClientIP:     clientIP,
			AnomalyType:  "nxdomain_storm",
			NXRatio:      math.Round(ratio*1000) / 1000,
			TotalQueries: int(total),
			Score:        float32(math.Min(1.0, ratio*1.2)),
		})
	}
	return results, nil
}

// detectDNSTunnel finds domains with high query volume + long query names (tunneling indicator).
func (d *DNSAnomalyDetector) detectDNSTunnel(ctx context.Context, from, to time.Time) ([]DNSAnomalyResult, error) {
	query := fmt.Sprintf(`
		SELECT client_ip,
		       splitByChar('.', domain)[length(splitByChar('.', domain))-1] AS sld,
		       count() AS query_count,
		       avg(length(domain)) AS avg_len
		FROM netsentry.dns_transactions
		WHERE tenant_id = '%s'
		  AND probe_id = '%s'
		  AND query_ts >= toDateTime('%s')
		  AND query_ts <= toDateTime('%s')
		  AND domain != ''
		GROUP BY client_ip, sld
		HAVING query_count >= %d AND avg_len >= %f
		ORDER BY query_count DESC
		LIMIT %d`,
		d.meta.tenantID, d.meta.probeID,
		from.Format("2006-01-02 15:04:05"), to.Format("2006-01-02 15:04:05"),
		d.cfg.TunnelQueryThreshold, d.cfg.TunnelAvgLenThresh, d.cfg.MaxResults)

	rows, err := d.conn.Query(ctx, query)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var results []DNSAnomalyResult
	for rows.Next() {
		var clientIP, sld string
		var queryCount uint64
		var avgLen float64
		if err := rows.Scan(&clientIP, &sld, &queryCount, &avgLen); err != nil {
			continue
		}
		score := float32(math.Min(1.0, (avgLen/60.0)*0.5+(float64(queryCount)/1000.0)*0.5))
		results = append(results, DNSAnomalyResult{
			ClientIP:     clientIP,
			AnomalyType:  "dns_tunnel",
			Domains:      []string{sld},
			TotalQueries: int(queryCount),
			AvgQueryLen:  math.Round(avgLen*10) / 10,
			Score:        score,
		})
	}
	return results, nil
}

// dgaScoreSimple is a lightweight DGA scorer for post-filtering.
func dgaScoreSimple(domain string) float64 {
	labels := strings.Split(strings.ToLower(domain), ".")
	if len(labels) < 2 {
		return 0
	}
	sld := labels[len(labels)-2]
	if len(sld) == 0 {
		return 0
	}

	entropy := shannonEntropyStr(sld)
	digitR := digitRatioStr(sld)

	var score float64
	if entropy > 4.0 {
		score += 0.35
	} else if entropy > 3.5 {
		score += 0.35 * (entropy - 3.5) / 0.5
	}
	if len(sld) > 25 {
		score += 0.20
	} else if len(sld) > 15 {
		score += 0.20 * float64(len(sld)-15) / 10.0
	}
	if digitR > 0.5 {
		score += 0.20
	} else if digitR > 0.2 {
		score += 0.20 * (digitR - 0.2) / 0.3
	}
	if len(labels) > 6 {
		score += 0.15
	} else if len(labels) > 4 {
		score += 0.15 * float64(len(labels)-4) / 2.0
	}
	if score > 1.0 {
		score = 1.0
	}
	return score
}

func shannonEntropyStr(s string) float64 {
	if len(s) == 0 {
		return 0
	}
	freq := make(map[rune]int)
	for _, r := range s {
		freq[r]++
	}
	n := float64(len(s))
	var h float64
	for _, c := range freq {
		p := float64(c) / n
		h -= p * math.Log2(p)
	}
	return h
}

func digitRatioStr(s string) float64 {
	if len(s) == 0 {
		return 0
	}
	digits := 0
	for _, r := range s {
		if unicode.IsDigit(r) {
			digits++
		}
	}
	return float64(digits) / float64(len(s))
}
