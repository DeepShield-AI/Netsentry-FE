package uplink

import (
	"context"
	"log/slog"

	"siteguard/probe/agent/internal/feature"
	"siteguard/probe/agent/internal/store"
	"siteguard/probe/agent/pkg/model"
)

// TeeStore implements store.Store by delegating every Push* call to both a
// "local" store (typically the ClickHouse store) and an uplink Batcher.
//
// The local store is the source of truth — if the uplink fails, no data is
// lost locally. The uplink uses a disk-backed WAL for durable retry: failed
// batches are persisted and retried with exponential backoff. Backpressure
// drops new rows when limits are exceeded to prevent OOM.
//
// Upload policy controls what gets forwarded:
//   - full: all rows sent
//   - none: local only
//   - sample_N: random N% of rows sent
//   - summary: raw rows feed the Aggregator; only summaries are uploaded
//
// Close() closes the local store and flushes the uplink batcher.
type TeeStore struct {
	local      store.Store
	batch      *Batcher
	probeID    string
	policy     PolicyConfig
	aggregator *Aggregator
	profiler   *feature.ProfileAggregator
}

// NewTeeStore wraps a local store with an uplink batcher. The batcher must
// be started separately via Batcher.Run(ctx).
func NewTeeStore(local store.Store, batch *Batcher, probeID string, policy PolicyConfig, aggregator *Aggregator, profiler *feature.ProfileAggregator) *TeeStore {
	if policy == nil {
		policy = DefaultPolicy()
	}
	return &TeeStore{
		local:      local,
		batch:      batch,
		probeID:    probeID,
		policy:     policy,
		aggregator: aggregator,
		profiler:   profiler,
	}
}

func (t *TeeStore) push(table string, row map[string]any) {
	if t.batch == nil || row == nil {
		return
	}
	p := t.policy.GetPolicy(table)
	switch p.Mode {
	case UploadFull:
		t.batch.Push(table, row)
	case UploadSample:
		if p.ShouldSend() {
			t.batch.Push(table, row)
		}
	case UploadSummary:
		// Feed aggregator instead of batcher
		if t.aggregator != nil && table == "session_flows" {
			t.aggregator.AddFlow(row)
		}
	case UploadNone:
		// discard
	}
}

func (t *TeeStore) PushDNS(s *model.Session) {
	t.local.PushDNS(s)
	t.push("dns_sessions", MarshalRow(s))
	if t.batch != nil {
		if f := feature.ExtractDNS(s); f != nil {
			t.batch.Push("dns_features", MarshalRow(f))
			if t.profiler != nil {
				t.profiler.AddDNS(f)
			}
		}
	}
}

func (t *TeeStore) PushHTTP(s *model.Session) {
	t.local.PushHTTP(s)
	t.push("http_sessions", MarshalRow(s))
	if t.batch != nil {
		if f := feature.ExtractHTTP(s); f != nil {
			t.batch.Push("http_features", MarshalRow(f))
			if t.profiler != nil {
				t.profiler.AddHTTP(f)
			}
		}
	}
}

func (t *TeeStore) PushTLS(s *model.Session) {
	t.local.PushTLS(s)
	t.push("tls_sessions", MarshalRow(s))
	if t.batch != nil {
		if f := feature.ExtractTLS(s); f != nil {
			t.batch.Push("tls_features", MarshalRow(f))
			if t.profiler != nil {
				t.profiler.AddTLS(f)
			}
		}
	}
}

func (t *TeeStore) PushICMP(s *model.Session) {
	t.local.PushICMP(s)
	t.push("icmp_sessions", MarshalRow(s))
}

func (t *TeeStore) PushFlow(f *model.Flow) {
	t.local.PushFlow(f)
	t.push("session_flows", MarshalRow(f))
}

func (t *TeeStore) PushL2Frame(f *model.Flow) {
	t.local.PushL2Frame(f)
	t.push("l2_frames", MarshalRow(f))
}

func (t *TeeStore) PushAlert(a *model.Alert) {
	t.local.PushAlert(a)
	t.push("alert_logs", MarshalRow(a))
	if t.profiler != nil && a != nil {
		t.profiler.AddAlert(a.FiveTuple.SrcIP)
	}
}

func (t *TeeStore) PushDNSTx(tx *model.DNSTransaction) {
	t.local.PushDNSTx(tx)
	t.push("dns_transactions", MarshalRow(tx))
}

func (t *TeeStore) PushHTTPTx(tx *model.HTTPTransaction) {
	t.local.PushHTTPTx(tx)
	t.push("http_transactions", MarshalRow(tx))
}

func (t *TeeStore) PushSegment(s *model.PcapSegment) {
	t.local.PushSegment(s)
	// PCAP segments are local-only; not forwarded to the server.
}

func (t *TeeStore) Stats() *store.Stats {
	return t.local.Stats()
}

func (t *TeeStore) Close(ctx context.Context) error {
	if t.aggregator != nil {
		t.aggregator.Flush()
	}
	if t.batch != nil {
		if err := t.batch.Close(ctx); err != nil {
			slog.Warn("uplink: batcher close error", "err", err)
		}
	}
	return t.local.Close(ctx)
}
