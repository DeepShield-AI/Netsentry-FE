package uplink

import (
	"context"
	"log/slog"

	"siteguard/probe/agent/internal/store"
	"siteguard/probe/agent/pkg/model"
)

// TeeStore implements store.Store by delegating every Push* call to both a
// "local" store (typically the ClickHouse store) and an uplink Batcher.
//
// The local store is the source of truth — if the uplink fails, no data is
// lost locally. The uplink is best-effort: drops on failure, never blocks.
//
// Close() closes the local store and flushes the uplink batcher.
type TeeStore struct {
	local  store.Store
	batch  *Batcher
	probeID string
}

// NewTeeStore wraps a local store with an uplink batcher. The batcher must
// be started separately via Batcher.Run(ctx).
func NewTeeStore(local store.Store, batch *Batcher, probeID string) *TeeStore {
	return &TeeStore{
		local:   local,
		batch:   batch,
		probeID: probeID,
	}
}

func (t *TeeStore) PushDNS(s *model.Session) {
	t.local.PushDNS(s)
	if t.batch != nil {
		t.batch.Push("dns_sessions", MarshalRow(s))
	}
}

func (t *TeeStore) PushHTTP(s *model.Session) {
	t.local.PushHTTP(s)
	if t.batch != nil {
		t.batch.Push("http_sessions", MarshalRow(s))
	}
}

func (t *TeeStore) PushTLS(s *model.Session) {
	t.local.PushTLS(s)
	if t.batch != nil {
		t.batch.Push("tls_sessions", MarshalRow(s))
	}
}

func (t *TeeStore) PushICMP(s *model.Session) {
	t.local.PushICMP(s)
	if t.batch != nil {
		t.batch.Push("icmp_sessions", MarshalRow(s))
	}
}

func (t *TeeStore) PushFlow(f *model.Flow) {
	t.local.PushFlow(f)
	if t.batch != nil {
		t.batch.Push("session_flows", MarshalRow(f))
	}
}

func (t *TeeStore) PushL2Frame(f *model.Flow) {
	t.local.PushL2Frame(f)
	if t.batch != nil {
		t.batch.Push("l2_frames", MarshalRow(f))
	}
}

func (t *TeeStore) PushAlert(a *model.Alert) {
	t.local.PushAlert(a)
	if t.batch != nil {
		t.batch.Push("alert_logs", MarshalRow(a))
	}
}

func (t *TeeStore) PushDNSTx(tx *model.DNSTransaction) {
	t.local.PushDNSTx(tx)
	if t.batch != nil {
		t.batch.Push("dns_transactions", MarshalRow(tx))
	}
}

func (t *TeeStore) PushHTTPTx(tx *model.HTTPTransaction) {
	t.local.PushHTTPTx(tx)
	if t.batch != nil {
		t.batch.Push("http_transactions", MarshalRow(tx))
	}
}

func (t *TeeStore) PushSegment(s *model.PcapSegment) {
	t.local.PushSegment(s)
	// PCAP segments are local-only; not forwarded to the server.
}

func (t *TeeStore) Stats() *store.Stats {
	return t.local.Stats()
}

func (t *TeeStore) Close(ctx context.Context) error {
	if t.batch != nil {
		if err := t.batch.Close(ctx); err != nil {
			slog.Warn("uplink: batcher close error", "err", err)
		}
	}
	return t.local.Close(ctx)
}
