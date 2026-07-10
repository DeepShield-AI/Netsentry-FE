// Package store is the agent's persistence layer. It accepts parsed
// model.Session entries from the dispatcher hot path and writes them to
// long-term storage (ClickHouse).
//
// Design constraints (NetVisor lessons learned):
//
//  1. The hot path MUST NOT block on I/O. All Push* methods are non-blocking
//     channel sends; on overflow the row is dropped and a counter is bumped.
//
//  2. Inserts are batched per table. Each table runs its own batcher
//     goroutine, flushing on whichever comes first:
//       - batch fills (DefaultBatchRows = 5000)
//       - flush timer fires (DefaultFlushInterval = 1s)
//
//  3. ClickHouse client uses native protocol (clickhouse-go/v2) with
//     prepared `INSERT INTO ... VALUES` and column-wise Append for max
//     throughput (~10x faster than RowBinary).
//
//  4. Connection failures are not fatal: batches are retried with backoff
//     up to MaxRetries; if still failing, the batch is dropped and counted
//     so the agent never blocks on a misconfigured DB.
//
//  5. Close(ctx) flushes pending batches synchronously (best-effort within
//     ctx deadline) so we don't lose the last second of data on shutdown.
//
// Public surface:
//
//	type Store interface {
//	    PushDNS / PushHTTP / PushTLS / PushICMP (*model.Session)  // hot path
//	    Stats() Stats
//	    Close(context.Context) error
//	}
//
// Disabled mode: when no DSN is configured, NewNoop() returns a Store whose
// Push* methods are zero-cost no-ops. This lets the agent run without CH
// (M1 dev, smoke tests on machines without DB).

package store

import (
	"context"
	"sync/atomic"

	"netsentry/probe/agent/pkg/model"
)

// Store is the abstract persistence interface used by the dispatcher.
//
// All Push* methods MUST be non-blocking and safe for concurrent use from
// many worker goroutines. They are best-effort: on overflow, the row is
// dropped and Stats().Dropped is incremented.
type Store interface {
	PushDNS(s *model.Session)
	PushHTTP(s *model.Session)
	PushTLS(s *model.Session)
	PushICMP(s *model.Session)
	// PushFlow records a per-5-tuple aggregated flow (session_flows table).
	// Source: capture's FlowSnapshot frames, decorated with nDPI fields.
	PushFlow(f *model.Flow)
	// PushL2Frame records a link-layer frame's analysis into l2_frames.
	// Source: both L2-only packets (ARP/LLDP/...) and the L2 view of every
	// IP flow snapshot. Gated by the agent's store-l2-frames toggle.
	PushL2Frame(f *model.Flow)
	// PushAlert records a single detection event (alert_logs table).
	PushAlert(a *model.Alert)
	// PushDNSTx records a paired/timed-out DNS query+response transaction
	// (dns_transactions table). Source: correlate.DNSCorrelator.
	PushDNSTx(t *model.DNSTransaction)
	// PushHTTPTx records a paired/timed-out HTTP request+response
	// transaction (http_transactions table). Source: correlate.HTTPCorrelator.
	PushHTTPTx(t *model.HTTPTransaction)
	// PushSegment records a sealed PCAP segment (pcap_segments table).
	// Source: manifest scanner when a new segment is discovered.
	PushSegment(s *model.PcapSegment)
	// PushSSH records an SSH audit session (ssh_sessions table).
	PushSSH(s *model.Session)
	// PushSyslog records a Syslog audit session (syslog_sessions table).
	PushSyslog(s *model.Session)
	// PushNetBIOS records a NetBIOS audit session (netbios_sessions table).
	PushNetBIOS(s *model.Session)

	// Stats returns a pointer to the live atomic counters.
	Stats() *Stats
	// Close flushes all pending batches (best effort within ctx's deadline)
	// and shuts down the underlying connection.
	Close(ctx context.Context) error
}

// Stats are atomic counters exposed by Store.Stats().
type Stats struct {
	Pushed           atomic.Uint64 // sessions accepted into the queue
	Dropped          atomic.Uint64 // sessions dropped due to queue overflow
	Inserted         atomic.Uint64 // rows successfully INSERTed
	BatchOK          atomic.Uint64 // batches that succeeded
	BatchFail        atomic.Uint64 // batches that failed after all retries
	BackpressureHits atomic.Uint64 // pushes that succeeded only after backpressure wait
	LastErrMsg       atomic.Pointer[string]
}

// ───── No-op implementation (used when ClickHouse is disabled) ────────────

// Noop is a Store that drops every push silently. Used in tests and when no
// DSN is configured. Zero allocation per push.
type Noop struct {
	stats Stats
}

// NewNoop returns a Store that ignores all writes. Useful for unit tests
// and for running the agent without any database configured.
func NewNoop() *Noop { return &Noop{} }

func (n *Noop) PushDNS(*model.Session)            { n.stats.Pushed.Add(1) }
func (n *Noop) PushHTTP(*model.Session)           { n.stats.Pushed.Add(1) }
func (n *Noop) PushTLS(*model.Session)            { n.stats.Pushed.Add(1) }
func (n *Noop) PushICMP(*model.Session)           { n.stats.Pushed.Add(1) }
func (n *Noop) PushFlow(*model.Flow)              { n.stats.Pushed.Add(1) }
func (n *Noop) PushL2Frame(*model.Flow)           { n.stats.Pushed.Add(1) }
func (n *Noop) PushAlert(*model.Alert)            { n.stats.Pushed.Add(1) }
func (n *Noop) PushDNSTx(*model.DNSTransaction)   { n.stats.Pushed.Add(1) }
func (n *Noop) PushHTTPTx(*model.HTTPTransaction) { n.stats.Pushed.Add(1) }
func (n *Noop) PushSegment(*model.PcapSegment)    { n.stats.Pushed.Add(1) }
func (n *Noop) PushSSH(*model.Session)            { n.stats.Pushed.Add(1) }
func (n *Noop) PushSyslog(*model.Session)         { n.stats.Pushed.Add(1) }
func (n *Noop) PushNetBIOS(*model.Session)        { n.stats.Pushed.Add(1) }
func (n *Noop) Stats() *Stats                     { return &n.stats }
func (n *Noop) Close(_ context.Context) error     { return nil }
