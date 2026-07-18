package main

import (
	"context"
	"encoding/json"
	"net/http"
	"strconv"
	"time"

	"netsentry/probe/agent/internal/store"
)

// ══════════════════════════════════════════════════════════════════════════════
// /sec2/cert-analysis — Certificate analysis from tls_sessions
// ══════════════════════════════════════════════════════════════════════════════

func sec2CertAnalysisHandler(ch *store.ClickHouse) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if ch == nil {
			json.NewEncoder(w).Encode(map[string]any{"error": "clickhouse not available"})
			return
		}
		ctx, cancel := context.WithTimeout(r.Context(), 10*time.Second)
		defer cancel()
		conn := ch.Conn()

		// Stats: count by category using cert_subject and cert_not_after
		type stats struct {
			Total        int64 `json:"total"`
			WithCert     int64 `json:"with_cert"`
			Expired      int64 `json:"expired"`
			ExpiringSoon int64 `json:"expiring_soon"`
			Normal       int64 `json:"normal"`
			SelfSigned   int64 `json:"self_signed"`
			CAIssued     int64 `json:"ca_issued"`
		}
		var s stats
		conn.QueryRow(ctx, `SELECT
			toInt64(count()) as total,
			toInt64(countIf(sni != '')) as with_cert,
			toInt64(countIf(cert_not_after < now() AND cert_not_after > '1970-01-02')) as expired,
			toInt64(countIf(cert_not_after >= now() AND cert_not_after <= now() + INTERVAL 30 DAY AND cert_not_after > '1970-01-02')) as expiring_soon,
			toInt64(countIf(cert_not_after > now() + INTERVAL 30 DAY)) as normal,
			toInt64(countIf(cert_self_signed = 1)) as self_signed,
			toInt64(countIf(cert_issuer != '')) as ca_issued
			FROM netsentry.tls_sessions`).Scan(
			&s.Total, &s.WithCert, &s.Expired, &s.ExpiringSoon, &s.Normal, &s.SelfSigned, &s.CAIssued)

		// Recent TLS sessions with SNI (as "certificates seen")
		type certEntry struct {
			SNI        string `json:"sni"`
			DstIP      string `json:"dst_ip"`
			DstPort    uint16 `json:"dst_port"`
			TLSVersion string `json:"tls_version"`
			Subject    string `json:"cert_subject"`
			Issuer     string `json:"cert_issuer"`
			NotBefore  string `json:"not_before"`
			NotAfter   string `json:"not_after"`
			SelfSigned bool   `json:"self_signed"`
			Timestamp  string `json:"timestamp"`
		}
		var certs []certEntry

		rows, err := conn.Query(ctx, `SELECT
			sni, dst_ip, dst_port, tls_version, cert_subject, cert_issuer,
			formatDateTime(cert_not_before, '%Y-%m-%d %H:%i:%S'),
			formatDateTime(cert_not_after, '%Y-%m-%d %H:%i:%S'),
			cert_self_signed,
			formatDateTime(timestamp, '%Y-%m-%d %H:%i:%S')
			FROM netsentry.tls_sessions
			WHERE sni != ''
			ORDER BY timestamp DESC LIMIT 100`)
		if err == nil {
			for rows.Next() {
				var c certEntry
				var ss uint8
				if rows.Scan(&c.SNI, &c.DstIP, &c.DstPort, &c.TLSVersion, &c.Subject, &c.Issuer, &c.NotBefore, &c.NotAfter, &ss, &c.Timestamp) == nil {
					c.SelfSigned = ss == 1
					certs = append(certs, c)
				}
			}
			rows.Close()
		}

		// Top SNIs by frequency
		type sniStat struct {
			SNI   string `json:"sni"`
			Count int64  `json:"count"`
		}
		var topSNIs []sniStat
		rows2, err := conn.Query(ctx, `SELECT sni, toInt64(count()) as cnt
			FROM netsentry.tls_sessions WHERE sni != ''
			GROUP BY sni ORDER BY cnt DESC LIMIT 20`)
		if err == nil {
			for rows2.Next() {
				var item sniStat
				if rows2.Scan(&item.SNI, &item.Count) == nil {
					topSNIs = append(topSNIs, item)
				}
			}
			rows2.Close()
		}

		// TLS version distribution
		type verDist struct {
			Version string `json:"version"`
			Count   int64  `json:"count"`
		}
		var versions []verDist
		rows3, err := conn.Query(ctx, `SELECT tls_version, toInt64(count()) as cnt
			FROM netsentry.tls_sessions WHERE tls_version != ''
			GROUP BY tls_version ORDER BY cnt DESC LIMIT 10`)
		if err == nil {
			for rows3.Next() {
				var item verDist
				if rows3.Scan(&item.Version, &item.Count) == nil {
					versions = append(versions, item)
				}
			}
			rows3.Close()
		}

		json.NewEncoder(w).Encode(map[string]any{
			"stats":        s,
			"certs":        certs,
			"top_snis":     topSNIs,
			"tls_versions": versions,
		})
	}
}

// ══════════════════════════════════════════════════════════════════════════════
// /sec2/dns-tunnel — DNS tunnel detection from dns_transactions + alerts
// ══════════════════════════════════════════════════════════════════════════════

func sec2DnsTunnelHandler(ch *store.ClickHouse) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if ch == nil {
			json.NewEncoder(w).Encode(map[string]any{"error": "clickhouse not available"})
			return
		}
		ctx, cancel := context.WithTimeout(r.Context(), 10*time.Second)
		defer cancel()
		conn := ch.Conn()

		limitStr := r.URL.Query().Get("limit")
		limit := 50
		if v, err := strconv.Atoi(limitStr); err == nil && v > 0 && v <= 200 {
			limit = v
		}

		// Overview stats
		type overview struct {
			TotalDNS      int64 `json:"total_dns"`
			Last24h       int64 `json:"last_24h"`
			UniqueDomains int64 `json:"unique_domains"`
			DNSAlerts     int64 `json:"dns_alerts"`
		}
		var ov overview
		conn.QueryRow(ctx, `SELECT toInt64(count()), toInt64(countIf(query_ts >= now() - INTERVAL 24 HOUR)),
			toInt64(uniqExact(domain)), 0 FROM netsentry.dns_transactions`).Scan(
			&ov.TotalDNS, &ov.Last24h, &ov.UniqueDomains, &ov.DNSAlerts)
		conn.QueryRow(ctx, `SELECT toInt64(count()) FROM netsentry.alert_logs
			WHERE rule_type='suricata' AND rule_name LIKE '%DNS%'`).Scan(&ov.DNSAlerts)

		// Top source IPs
		type ipStat struct {
			IP    string `json:"ip"`
			Count int64  `json:"count"`
		}
		var topSrcIPs []ipStat
		rows, err := conn.Query(ctx, `SELECT client_ip, toInt64(count()) as cnt
			FROM netsentry.dns_transactions
			GROUP BY client_ip ORDER BY cnt DESC LIMIT 10`)
		if err == nil {
			for rows.Next() {
				var item ipStat
				if rows.Scan(&item.IP, &item.Count) == nil {
					topSrcIPs = append(topSrcIPs, item)
				}
			}
			rows.Close()
		}

		// Top destination IPs (DNS servers)
		var topDstIPs []ipStat
		rows2, err := conn.Query(ctx, `SELECT server_ip, toInt64(count()) as cnt
			FROM netsentry.dns_transactions
			GROUP BY server_ip ORDER BY cnt DESC LIMIT 10`)
		if err == nil {
			for rows2.Next() {
				var item ipStat
				if rows2.Scan(&item.IP, &item.Count) == nil {
					topDstIPs = append(topDstIPs, item)
				}
			}
			rows2.Close()
		}

		// Top domains
		type domainStat struct {
			Domain string `json:"domain"`
			Count  int64  `json:"count"`
		}
		var topDomains []domainStat
		rows3, err := conn.Query(ctx, `SELECT domain, toInt64(count()) as cnt
			FROM netsentry.dns_transactions
			GROUP BY domain ORDER BY cnt DESC LIMIT 20`)
		if err == nil {
			for rows3.Next() {
				var item domainStat
				if rows3.Scan(&item.Domain, &item.Count) == nil {
					topDomains = append(topDomains, item)
				}
			}
			rows3.Close()
		}

		// Recent DNS sessions
		type dnsSession struct {
			Time       string `json:"time"`
			ClientIP   string `json:"client_ip"`
			ServerIP   string `json:"server_ip"`
			ServerPort uint16 `json:"server_port"`
			Domain     string `json:"domain"`
			QueryType  string `json:"query_type"`
			Rcode      string `json:"rcode_text"`
			Direction  string `json:"direction"`
		}
		var sessions []dnsSession
		rows4, err := conn.Query(ctx, `SELECT
			formatDateTime(query_ts, '%Y-%m-%d %H:%i:%S'),
			client_ip, server_ip, server_port, domain, query_type, rcode_text, direction
			FROM netsentry.dns_transactions
			ORDER BY query_ts DESC LIMIT ?`, limit)
		if err == nil {
			for rows4.Next() {
				var s dnsSession
				if rows4.Scan(&s.Time, &s.ClientIP, &s.ServerIP, &s.ServerPort, &s.Domain, &s.QueryType, &s.Rcode, &s.Direction) == nil {
					sessions = append(sessions, s)
				}
			}
			rows4.Close()
		}

		// Hourly trend (last 24h)
		type trendBucket struct {
			Time  string `json:"time"`
			Count int64  `json:"count"`
		}
		var trend []trendBucket
		rows5, err := conn.Query(ctx, `SELECT formatDateTime(toStartOfHour(query_ts), '%H:%i') as h,
			toInt64(count()) as cnt
			FROM netsentry.dns_transactions
			WHERE query_ts >= now() - INTERVAL 24 HOUR
			GROUP BY h ORDER BY h`)
		if err == nil {
			for rows5.Next() {
				var b trendBucket
				if rows5.Scan(&b.Time, &b.Count) == nil {
					trend = append(trend, b)
				}
			}
			rows5.Close()
		}

		json.NewEncoder(w).Encode(map[string]any{
			"overview":    ov,
			"top_src_ips": topSrcIPs,
			"top_dst_ips": topDstIPs,
			"top_domains": topDomains,
			"sessions":    sessions,
			"trend":       trend,
		})
	}
}

// ══════════════════════════════════════════════════════════════════════════════
// /sec2/passive-domain — Passive domain intelligence from domain_profiles
// ══════════════════════════════════════════════════════════════════════════════

func sec2PassiveDomainHandler(ch *store.ClickHouse) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if ch == nil {
			json.NewEncoder(w).Encode(map[string]any{"error": "clickhouse not available"})
			return
		}
		ctx, cancel := context.WithTimeout(r.Context(), 10*time.Second)
		defer cancel()
		conn := ch.Conn()

		// Overview
		type overview struct {
			TotalDomains int64   `json:"total_domains"`
			TotalQueries int64   `json:"total_queries"`
			AvgDGAScore  float64 `json:"avg_dga_score"`
			SuspDomains  int64   `json:"susp_domains"`
		}
		var ov overview
		conn.QueryRow(ctx, `SELECT toInt64(uniqExact(domain)), toInt64(sum(query_count)),
			avg(avg_dga_score), toInt64(countIf(max_dga_score > 0.5))
			FROM netsentry.domain_profiles`).Scan(&ov.TotalDomains, &ov.TotalQueries, &ov.AvgDGAScore, &ov.SuspDomains)

		// Top domains by query count
		type domainEntry struct {
			Domain    string  `json:"domain"`
			TLD       string  `json:"tld"`
			Queries   int64   `json:"queries"`
			Clients   int64   `json:"clients"`
			DGAScore  float64 `json:"dga_score"`
			HasTLS    bool    `json:"has_tls"`
			HasHTTP   bool    `json:"has_http"`
			UniqueIPs int64   `json:"unique_ips"`
		}
		var domains []domainEntry
		rows, err := conn.Query(ctx, `SELECT domain, tld,
			toInt64(sum(query_count)) as queries,
			toInt64(max(client_count)) as clients,
			max(max_dga_score) as dga,
			max(has_tls) as htls,
			max(has_http) as hhttp,
			toInt64(max(unique_resolved_ips)) as uips
			FROM netsentry.domain_profiles
			GROUP BY domain, tld
			ORDER BY queries DESC LIMIT 50`)
		if err == nil {
			for rows.Next() {
				var d domainEntry
				var htls, hhttp uint8
				if rows.Scan(&d.Domain, &d.TLD, &d.Queries, &d.Clients, &d.DGAScore, &htls, &hhttp, &d.UniqueIPs) == nil {
					d.HasTLS = htls == 1
					d.HasHTTP = hhttp == 1
					domains = append(domains, d)
				}
			}
			rows.Close()
		}

		// TLD distribution
		type tldStat struct {
			TLD   string `json:"tld"`
			Count int64  `json:"count"`
		}
		var tldDist []tldStat
		rows2, err := conn.Query(ctx, `SELECT tld, toInt64(count(DISTINCT domain)) as cnt
			FROM netsentry.domain_profiles
			GROUP BY tld ORDER BY cnt DESC LIMIT 15`)
		if err == nil {
			for rows2.Next() {
				var item tldStat
				if rows2.Scan(&item.TLD, &item.Count) == nil {
					tldDist = append(tldDist, item)
				}
			}
			rows2.Close()
		}

		// Suspicious domains (high DGA score)
		var suspDomains []domainEntry
		rows3, err := conn.Query(ctx, `SELECT domain, tld,
			toInt64(sum(query_count)) as queries,
			toInt64(max(client_count)) as clients,
			max(max_dga_score) as dga,
			max(has_tls) as htls,
			max(has_http) as hhttp,
			toInt64(max(unique_resolved_ips)) as uips
			FROM netsentry.domain_profiles
			WHERE max_dga_score > 0.3
			GROUP BY domain, tld
			ORDER BY dga DESC LIMIT 20`)
		if err == nil {
			for rows3.Next() {
				var d domainEntry
				var htls, hhttp uint8
				if rows3.Scan(&d.Domain, &d.TLD, &d.Queries, &d.Clients, &d.DGAScore, &htls, &hhttp, &d.UniqueIPs) == nil {
					d.HasTLS = htls == 1
					d.HasHTTP = hhttp == 1
					suspDomains = append(suspDomains, d)
				}
			}
			rows3.Close()
		}

		json.NewEncoder(w).Encode(map[string]any{
			"overview":     ov,
			"domains":      domains,
			"tld_dist":     tldDist,
			"susp_domains": suspDomains,
		})
	}
}

// ══════════════════════════════════════════════════════════════════════════════
// /sec2/asset-monitor — Asset monitoring from host_profiles
// ══════════════════════════════════════════════════════════════════════════════

func sec2AssetMonitorHandler(ch *store.ClickHouse) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if ch == nil {
			json.NewEncoder(w).Encode(map[string]any{"error": "clickhouse not available"})
			return
		}
		ctx, cancel := context.WithTimeout(r.Context(), 10*time.Second)
		defer cancel()
		conn := ch.Conn()

		// Overview
		type overview struct {
			TotalHosts   int64 `json:"total_hosts"`
			ActiveHosts  int64 `json:"active_hosts"`
			AlertedHosts int64 `json:"alerted_hosts"`
			TotalFlows   int64 `json:"total_flows"`
		}
		var ov overview
		conn.QueryRow(ctx, `SELECT
			toInt64(uniqExact(client_ip)),
			toInt64(uniqExact(client_ip)),
			toInt64(uniqExactIf(client_ip, alert_count > 0)),
			toInt64(sum(flow_count))
			FROM netsentry.host_profiles`).Scan(&ov.TotalHosts, &ov.ActiveHosts, &ov.AlertedHosts, &ov.TotalFlows)

		// Host list (latest window per host)
		type hostEntry struct {
			IP          string  `json:"ip"`
			FlowCount   int64   `json:"flow_count"`
			DNSQueries  int64   `json:"dns_queries"`
			TLSSessions int64   `json:"tls_sessions"`
			HTTPReqs    int64   `json:"http_requests"`
			AlertCount  int64   `json:"alert_count"`
			UniqueDsts  int64   `json:"unique_dsts"`
			UniqueSNIs  int64   `json:"unique_snis"`
			BytesUp     int64   `json:"bytes_up"`
			BytesDown   int64   `json:"bytes_down"`
			MaxDGA      float64 `json:"max_dga"`
			LastSeen    string  `json:"last_seen"`
		}
		var hosts []hostEntry
		rows, err := conn.Query(ctx, `SELECT
			client_ip,
			toInt64(sum(flow_count)),
			toInt64(sum(dns_queries)),
			toInt64(sum(tls_sessions)),
			toInt64(sum(http_requests)),
			toInt64(sum(alert_count)),
			toInt64(max(unique_dst_ips)),
			toInt64(max(unique_snis)),
			toInt64(sum(bytes_up)),
			toInt64(sum(bytes_down)),
			max(max_dga_score),
			toString(max(window_end))
			FROM netsentry.host_profiles
			GROUP BY client_ip
			ORDER BY sum(alert_count) DESC, sum(flow_count) DESC
			LIMIT 50`)
		if err == nil {
			for rows.Next() {
				var h hostEntry
				if rows.Scan(&h.IP, &h.FlowCount, &h.DNSQueries, &h.TLSSessions, &h.HTTPReqs,
					&h.AlertCount, &h.UniqueDsts, &h.UniqueSNIs, &h.BytesUp, &h.BytesDown, &h.MaxDGA, &h.LastSeen) == nil {
					hosts = append(hosts, h)
				}
			}
			rows.Close()
		}

		// Protocol distribution
		type protoDist struct {
			Name  string `json:"name"`
			Value int64  `json:"value"`
		}
		var protocols []protoDist
		conn.QueryRow(ctx, `SELECT
			toInt64(sum(dns_queries)), toInt64(sum(tls_sessions)),
			toInt64(sum(http_requests)), toInt64(sum(flow_count))
			FROM netsentry.host_profiles`).Scan(
			func() *int64 { v := new(int64); protocols = append(protocols, protoDist{"DNS", 0}); return v }(),
			func() *int64 { v := new(int64); protocols = append(protocols, protoDist{"TLS", 0}); return v }(),
			func() *int64 { v := new(int64); protocols = append(protocols, protoDist{"HTTP", 0}); return v }(),
			func() *int64 { v := new(int64); protocols = append(protocols, protoDist{"Other", 0}); return v }(),
		)
		// Fix: scan protocol distribution properly
		protocols = nil
		var dnsQ, tlsS, httpR, flowC int64
		conn.QueryRow(ctx, `SELECT
			toInt64(sum(dns_queries)), toInt64(sum(tls_sessions)),
			toInt64(sum(http_requests)), toInt64(sum(flow_count))
			FROM netsentry.host_profiles`).Scan(&dnsQ, &tlsS, &httpR, &flowC)
		protocols = []protoDist{
			{"DNS", dnsQ},
			{"TLS", tlsS},
			{"HTTP", httpR},
			{"其他流量", flowC - dnsQ - tlsS - httpR},
		}

		json.NewEncoder(w).Encode(map[string]any{
			"overview":  ov,
			"hosts":     hosts,
			"protocols": protocols,
		})
	}
}
