package main

// handlers_intel_stats.go — /intel/hit-stats endpoint.
// Aggregates Suricata + IOC alert data from ClickHouse for the
// Threat Intel dashboard (命中趋势/分布/日志/TOP用户).

import (
	"context"
	"encoding/json"
	"net/http"
	"time"

	"netsentry/probe/agent/internal/store"
)

// intelHitStatsHandler returns aggregated hit statistics for the threat-intel dashboard.
// Query params:
//
//	range=day|week|month (default: day)
func intelHitStatsHandler(ch *store.ClickHouse, localIPs []string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if ch == nil {
			json.NewEncoder(w).Encode(map[string]any{"disabled": true})
			return
		}

		rangeParam := r.URL.Query().Get("range")
		if rangeParam == "" {
			rangeParam = "day"
		}

		var since time.Time
		var bucketExpr, chFmt string
		now := time.Now()

		switch rangeParam {
		case "week":
			since = now.Add(-7 * 24 * time.Hour)
			bucketExpr = "toStartOfDay(timestamp)"
			chFmt = "%Y-%m-%d"
		case "month":
			since = now.Add(-30 * 24 * time.Hour)
			bucketExpr = "toStartOfDay(timestamp)"
			chFmt = "%m-%d"
		default: // day
			since = now.Add(-24 * time.Hour)
			bucketExpr = "toStartOfHour(timestamp)"
			chFmt = "%H:%i"
		}

		ctx, cancel := context.WithTimeout(r.Context(), 10*time.Second)
		defer cancel()

		conn := ch.Conn()

		// ── 1. Trend (命中趋势): per-bucket counts by category ──
		type trendBucket struct {
			Time      string `json:"time"`
			MalwareIP int64  `json:"malware_ip"`
			Blacklist int64  `json:"blacklist"`
			Scan      int64  `json:"scan"`
			Malware   int64  `json:"malware"`
			Other     int64  `json:"other"`
		}
		var trend []trendBucket

		trendSQL := `SELECT formatDateTime(` + bucketExpr + `, '` + chFmt + `') AS bucket_str,
			toInt64(countIf(rule_name LIKE '%DeepShield%')) AS malware_ip,
			toInt64(countIf(rule_name LIKE '%DROP%' OR rule_name LIKE '%CINS%' OR rule_name LIKE '%Dshield%')) AS blacklist,
			toInt64(countIf(rule_name LIKE '%SCAN%')) AS scan,
			toInt64(countIf(rule_name LIKE '%MALWARE%' OR rule_name LIKE '%TROJAN%' OR rule_name LIKE '%Trojan%')) AS malware,
			toInt64(count() - countIf(rule_name LIKE '%DeepShield%')
				- countIf(rule_name LIKE '%DROP%' OR rule_name LIKE '%CINS%' OR rule_name LIKE '%Dshield%')
				- countIf(rule_name LIKE '%SCAN%')
				- countIf(rule_name LIKE '%MALWARE%' OR rule_name LIKE '%TROJAN%' OR rule_name LIKE '%Trojan%')) AS other
			FROM netsentry.alert_logs
			WHERE timestamp >= ? AND rule_type = 'suricata'
				AND rule_name NOT LIKE '%invalid checksum%'
				AND rule_name NOT LIKE '%truncated packet%'
			GROUP BY bucket_str ORDER BY bucket_str`

		rows, err := conn.Query(ctx, trendSQL, since)
		if err == nil {
			for rows.Next() {
				var b trendBucket
				if rows.Scan(&b.Time, &b.MalwareIP, &b.Blacklist, &b.Scan, &b.Malware, &b.Other) == nil {
					trend = append(trend, b)
				}
			}
			rows.Close()
		}

		// ── 2. Distribution (命中分布): pie chart by category ──
		type distItem struct {
			Name  string `json:"name"`
			Value uint64 `json:"value"`
		}
		var distribution []distItem

		distSQL := `SELECT
			multiIf(
				rule_name LIKE '%DeepShield%', '恶意IP/域名',
				rule_name LIKE '%DROP%' OR rule_name LIKE '%CINS%' OR rule_name LIKE '%Dshield%', '黑名单IP',
				rule_name LIKE '%SCAN%', '网络扫描',
				rule_name LIKE '%MALWARE%' OR rule_name LIKE '%TROJAN%' OR rule_name LIKE '%Trojan%', '木马/恶意软件',
				rule_name LIKE '%EXPLOIT%', '漏洞利用',
				rule_name LIKE '%DNS%', 'DNS异常',
				'其他'
			) AS category,
			count() AS cnt
			FROM netsentry.alert_logs
			WHERE timestamp >= ? AND rule_type = 'suricata'
				AND rule_name NOT LIKE '%invalid checksum%'
				AND rule_name NOT LIKE '%truncated packet%'
			GROUP BY category ORDER BY cnt DESC`

		rows2, err := conn.Query(ctx, distSQL, since)
		if err == nil {
			for rows2.Next() {
				var d distItem
				if err := rows2.Scan(&d.Name, &d.Value); err == nil {
					distribution = append(distribution, d)
				}
			}
			rows2.Close()
		}

		// ── 3. Recent Hits (最新命中日志): latest 20 alerts ──
		type hitLog struct {
			Time   string `json:"time"`
			SrcIP  string `json:"src_ip"`
			DstIP  string `json:"dst_ip"`
			Proto  string `json:"proto"`
			Level  string `json:"level"`
			IOC    string `json:"ioc"`
			RuleID uint64 `json:"rule_id"`
		}
		var recentHits []hitLog

		recentSQL := `SELECT timestamp, src_ip, dst_ip, protocol, alert_level, rule_name, rule_id
			FROM netsentry.alert_logs
			WHERE timestamp >= ? AND rule_type = 'suricata'
				AND rule_name NOT LIKE '%invalid checksum%'
				AND rule_name NOT LIKE '%truncated packet%'
			ORDER BY timestamp DESC LIMIT 20`

		rows3, err := conn.Query(ctx, recentSQL, since)
		if err == nil {
			for rows3.Next() {
				var h hitLog
				var ts time.Time
				if err := rows3.Scan(&ts, &h.SrcIP, &h.DstIP, &h.Proto, &h.Level, &h.IOC, &h.RuleID); err == nil {
					h.Time = ts.Format("2006-01-02 15:04:05")
					recentHits = append(recentHits, h)
				}
			}
			rows3.Close()
		}

		// ── 4. Top Users (TOP命中用户): by src_ip grouped ──
		type topUser struct {
			IP       string `json:"ip"`
			Count    uint64 `json:"count"`
			LastSeen string `json:"last_seen"`
		}
		var topUsers []topUser

		// Exclude local/probe IPs so TOP users shows real external actors.
		excludeClause := ""
		if len(localIPs) > 0 {
			excludeClause = " AND src_ip NOT IN ('"
			for i, ip := range localIPs {
				if i > 0 {
					excludeClause += "','"
				}
				excludeClause += ip
			}
			excludeClause += "') AND src_ip != '::' AND src_ip != '127.0.0.1'"
		}
		topSQL := `SELECT src_ip, count() AS cnt, max(timestamp) AS last
			FROM netsentry.alert_logs
			WHERE timestamp >= ? AND rule_type = 'suricata'
				AND rule_name NOT LIKE '%invalid checksum%'
				AND rule_name NOT LIKE '%truncated packet%'` + excludeClause + `
			GROUP BY src_ip ORDER BY cnt DESC LIMIT 50`

		rows4, err := conn.Query(ctx, topSQL, since)
		if err == nil {
			for rows4.Next() {
				var u topUser
				var last time.Time
				if err := rows4.Scan(&u.IP, &u.Count, &last); err == nil {
					u.LastSeen = last.Format("2006-01-02 15:04:05")
					topUsers = append(topUsers, u)
				}
			}
			rows4.Close()
		}

		// ── 5. Summary stats ──
		type summary struct {
			TotalAlerts uint64 `json:"total_alerts"`
			Last24h     uint64 `json:"last_24h"`
			RuleCount   int    `json:"rule_count"`
		}
		var s summary

		conn.QueryRow(ctx, `SELECT count() FROM netsentry.alert_logs WHERE rule_type = 'suricata'
			AND rule_name NOT LIKE '%invalid checksum%' AND rule_name NOT LIKE '%truncated packet%'`).Scan(&s.TotalAlerts)
		conn.QueryRow(ctx, `SELECT count() FROM netsentry.alert_logs WHERE rule_type = 'suricata'
			AND timestamp >= now() - INTERVAL 24 HOUR
			AND rule_name NOT LIKE '%invalid checksum%' AND rule_name NOT LIKE '%truncated packet%'`).Scan(&s.Last24h)

		json.NewEncoder(w).Encode(map[string]any{
			"summary":      s,
			"trend":        trend,
			"distribution": distribution,
			"recent_hits":  recentHits,
			"top_users":    topUsers,
		})
	}
}
