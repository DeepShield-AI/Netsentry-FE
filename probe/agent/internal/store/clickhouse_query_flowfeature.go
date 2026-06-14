// clickhouse_query_flowfeature.go — read-side queries for the flow_features
// table (lzprobe flow-feature vectors). Same conventions as the other history
// queries: synchronous, scoped to the agent's (tenant_id, probe_id).

package store

import (
	"context"
	"fmt"
	"net"
	"strings"

	"siteguard/probe/agent/pkg/model"
)

// flowFeatSelectCols is the shared column list for flow_features reads.
// Order MUST match scanFlowFeatureRows.
const flowFeatSelectCols = "SELECT timestamp, flow_hash, uid, src_ip, dst_ip, src_port, dst_port, " +
	"protocol, service, conn_state, history, duration, up_bytes, down_bytes, up_pkts, down_pkts, " +
	"up_iat_skewness, down_iat_skewness, up_rtt_avg, down_rtt_avg, up_rexmt_data_pkts, " +
	"down_rexmt_data_pkts, bulk_trans_transitions, time_spent_in_bulk, features, seg_file "

// QueryFlowFeatures returns flow_features rows matching q plus the total count.
// When flowHash != 0 it pins the query to one flow (the dashboard drawer use
// case: show the feature vector for a session selected on the Hunt page).
func (c *ClickHouse) QueryFlowFeatures(ctx context.Context, q HistQuery, flowHash uint64) ([]*model.FlowFeature, uint64, error) {
	q.applyDefaults()
	clauses, args := baseWhere(c.cfg, q, "timestamp")

	if flowHash != 0 {
		clauses = append(clauses, "flow_hash = ?")
		args = append(args, flowHash)
	}
	if ip := strings.TrimSpace(q.IP); ip != "" {
		clauses = append(clauses, "(src_ip = toIPv6(?) OR dst_ip = toIPv6(?))")
		args = append(args, ip, ip)
	}
	if q.Port > 0 && q.Port <= 65535 {
		clauses = append(clauses, "(src_port = ? OR dst_port = ?)")
		args = append(args, uint16(q.Port), uint16(q.Port))
	}
	if p := strings.TrimSpace(q.Proto); p != "" {
		clauses = append(clauses, "upper(protocol) = upper(?)")
		args = append(args, p)
	}
	if s := strings.TrimSpace(q.Search); s != "" {
		clauses = append(clauses,
			"(positionCaseInsensitive(IPv6NumToString(src_ip), ?) > 0 "+
				"OR positionCaseInsensitive(IPv6NumToString(dst_ip), ?) > 0 "+
				"OR positionCaseInsensitive(service, ?) > 0 "+
				"OR positionCaseInsensitive(conn_state, ?) > 0 "+
				"OR positionCaseInsensitive(uid, ?) > 0)")
		args = append(args, s, s, s, s, s)
	}
	where := finishWhere(clauses)

	var total uint64
	if err := c.conn.QueryRow(ctx,
		"SELECT count() FROM siteguard.flow_features "+where, args...,
	).Scan(&total); err != nil {
		return nil, 0, fmt.Errorf("flow_features count: %w", err)
	}

	rowsQ := flowFeatSelectCols + "FROM siteguard.flow_features " + where +
		" ORDER BY timestamp DESC LIMIT ? OFFSET ?"
	args = append(args, q.Limit, q.Offset)
	rows, err := c.conn.Query(ctx, rowsQ, args...)
	if err != nil {
		return nil, 0, fmt.Errorf("flow_features query: %w", err)
	}
	defer rows.Close()

	out := make([]*model.FlowFeature, 0, q.Limit)
	for rows.Next() {
		var (
			f            model.FlowFeature
			srcIP, dstIP net.IP
		)
		if err := rows.Scan(
			&f.Timestamp, &f.FlowHash, &f.UID, &srcIP, &dstIP, &f.SrcPort, &f.DstPort,
			&f.Protocol, &f.Service, &f.ConnState, &f.History, &f.Duration, &f.UpBytes, &f.DownBytes, &f.UpPkts, &f.DownPkts,
			&f.UpIatSkewness, &f.DownIatSkewness, &f.UpRttAvg, &f.DownRttAvg, &f.UpRexmtDataPkts,
			&f.DownRexmtDataPkts, &f.BulkTransTransitions, &f.TimeSpentInBulk, &f.Features, &f.SegFile,
		); err != nil {
			return nil, 0, fmt.Errorf("flow_features scan: %w", err)
		}
		f.SrcIP = ipString(srcIP)
		f.DstIP = ipString(dstIP)
		out = append(out, &f)
	}
	return out, total, rows.Err()
}
