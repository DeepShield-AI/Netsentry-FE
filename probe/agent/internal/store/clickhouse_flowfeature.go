package store

import (
	"context"
	"fmt"

	"github.com/ClickHouse/clickhouse-go/v2/lib/driver"

	"netsentry/probe/agent/pkg/model"
)

// mkFlushFlowFeature creates a flush function for flow_features.
// Column order MUST match the CREATE TABLE in schema/clickhouse.sql.
func (c *ClickHouse) mkFlushFlowFeature(conn driver.Conn, pb prepareBatchFn) flushFn[*model.FlowFeature] {
	return func(ctx context.Context, rows []*model.FlowFeature) error {
		batch, err := pb(conn, ctx, "INSERT INTO netsentry.flow_features (tenant_id, probe_id, timestamp, flow_hash, uid, src_ip, dst_ip, src_port, dst_port, protocol, service, conn_state, history, duration, up_bytes, down_bytes, up_pkts, down_pkts, up_iat_skewness, down_iat_skewness, up_rtt_avg, down_rtt_avg, up_rexmt_data_pkts, down_rexmt_data_pkts, bulk_trans_transitions, time_spent_in_bulk, features, seg_file)")
		if err != nil {
			return fmt.Errorf("flow_features prepare: %w", err)
		}
		for _, f := range rows {
			if err := batch.Append(
				c.cfg.TenantID,
				c.cfg.ProbeID,
				f.Timestamp,
				f.FlowHash,
				f.UID,
				toIP(f.SrcIP),
				toIP(f.DstIP),
				f.SrcPort,
				f.DstPort,
				f.Protocol,
				f.Service,
				f.ConnState,
				f.History,
				f.Duration,
				f.UpBytes,
				f.DownBytes,
				f.UpPkts,
				f.DownPkts,
				f.UpIatSkewness,
				f.DownIatSkewness,
				f.UpRttAvg,
				f.DownRttAvg,
				f.UpRexmtDataPkts,
				f.DownRexmtDataPkts,
				f.BulkTransTransitions,
				f.TimeSpentInBulk,
				f.Features,
				f.SegFile,
			); err != nil {
				return fmt.Errorf("flow_features append: %w", err)
			}
		}
		return batch.Send()
	}
}

// PushFlowFeature enqueues one flow feature row for batched insertion.
func (c *ClickHouse) PushFlowFeature(f *model.FlowFeature) { c.flowFeatBatcher.push(f) }
