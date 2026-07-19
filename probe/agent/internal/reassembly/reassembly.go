// Package reassembly implements lightweight per-half-flow TCP stream
// reassembly for L7 parsing (TLS Client Hello, long HTTP headers, etc.).
//
// Scope (M1):
//   - "First N KB" only: buffer up to MaxBufBytes (default 16 KB) per half
//     stream. Once L7 parser extracts what it needs, the half-stream is
//     marked Parsed and subsequent packets are dropped cheaply.
//   - Handles in-order, out-of-order (up to MaxPending segments), and
//     duplicate/retransmitted segments.
//   - Per-flow state lives in a sync.Map keyed by 5-tuple+direction. A
//     background sweeper GCs streams that are idle > MaxIdle (default 30 s)
//     or have FIN/RST observed.
//
// Out of scope (intentionally; M2+):
//   - SACK handling, ECN, TFO
//   - Full bidirectional Bro/Zeek-style reassembly (we treat each direction
//     independently)
//   - Window scaling / per-flow buffer ceilings (we just have a flat cap)
//
// Concurrency: Process() is safe to call concurrently from multiple goroutines
// because workers in the agent are sharded by FlowHash, but the sync.Map
// guarantees safety even if that invariant ever breaks.

package reassembly

import (
	"context"
	"encoding/binary"
	"sync"
	"sync/atomic"
	"time"

	"netsentry/probe/agent/internal/ipc"
)

const (
	// DefaultMaxBufBytes is the per-half-stream buffer cap. 16 KB is enough
	// for TLS Client Hello + large HTTP request headers; beyond that we
	// almost certainly already extracted what we wanted.
	DefaultMaxBufBytes = 16 * 1024

	// DefaultMaxPending caps out-of-order segments per half-stream to bound
	// memory if a peer is reordering aggressively.
	DefaultMaxPending = 32

	// DefaultMaxIdle is the inactivity timeout after which a half-stream is
	// dropped by the sweeper.
	DefaultMaxIdle = 30 * time.Second

	// DefaultSweepInterval is the GC tick.
	DefaultSweepInterval = 5 * time.Second
)

// Stats are atomic counters exposed by Manager.Stats().
type Stats struct {
	StreamsCreated atomic.Uint64
	StreamsActive  atomic.Int64
	StreamsDropped atomic.Uint64 // GC'd (idle / FIN / RST / cap exceeded)
	StreamsParsed  atomic.Uint64 // MarkParsed() called
	BytesAssembled atomic.Uint64 // contiguous bytes successfully merged
	BytesDropped   atomic.Uint64 // payload dropped (already-parsed flow, etc.)
	SegmentsOOO    atomic.Uint64 // out-of-order segments queued
	SegmentsRetx   atomic.Uint64 // duplicate/old segments discarded
	BufferCapHit   atomic.Uint64 // half-streams that hit MaxBufBytes
	PendingCapHit  atomic.Uint64 // half-streams that hit MaxPending
}

// Manager is the entry point. Use New() to construct.
type Manager struct {
	maxBuf     int
	maxPending int
	maxIdle    time.Duration
	sweepEvery time.Duration
	flows      sync.Map // halfKey → *Stream
	stats      Stats
}

// Option configures a Manager.
type Option func(*Manager)

// WithMaxBufBytes overrides the per-half-stream byte cap.
func WithMaxBufBytes(n int) Option { return func(m *Manager) { m.maxBuf = n } }

// WithMaxPending overrides the out-of-order segment cap.
func WithMaxPending(n int) Option { return func(m *Manager) { m.maxPending = n } }

// WithMaxIdle overrides the idle-stream GC threshold.
func WithMaxIdle(d time.Duration) Option { return func(m *Manager) { m.maxIdle = d } }

// WithSweepInterval overrides the GC tick.
func WithSweepInterval(d time.Duration) Option { return func(m *Manager) { m.sweepEvery = d } }

// New creates a Manager with default options.
func New(opts ...Option) *Manager {
	m := &Manager{
		maxBuf:     DefaultMaxBufBytes,
		maxPending: DefaultMaxPending,
		maxIdle:    DefaultMaxIdle,
		sweepEvery: DefaultSweepInterval,
	}
	for _, o := range opts {
		o(m)
	}
	return m
}

// Stats returns a pointer to the manager's live counters.
func (m *Manager) Stats() *Stats { return &m.stats }

// Process feeds a packet into the reassembler.
//
// Returns (stream, nil) if the packet isn't TCP, has no payload, the half-
// stream is already marked Parsed, or the half-stream hit its caps.
//
// Otherwise returns (stream, buf) where buf is the entire accumulated
// contiguous byte stream of that half-flow so far. The caller may inspect buf
// (e.g. via parser.ParseTLSStream), then call stream.Consume(n) to release the
// first n bytes, and/or stream.MarkParsed() to stop tracking this half.
//
// The returned `buf` shares backing storage with the stream. The caller MUST
// NOT mutate it. The slice is only safe to read until the next Process() /
// Consume() call on the same Stream (single-writer assumption).
func (m *Manager) Process(p *ipc.PacketFrame) (*Stream, []byte) {
	if p.Protocol != 6 { // not TCP
		return nil, nil
	}
	tcpSeq, tcpFlags, payload, ok := extractTCPPayload(p)
	if !ok {
		return nil, nil
	}

	key := halfKeyFromPacket(p)
	now := int64(p.TsNs)
	if now == 0 {
		now = time.Now().UnixNano()
	}

	s := m.getOrCreate(key, now)

	s.mu.Lock()
	defer s.mu.Unlock()

	if s.done {
		m.stats.BytesDropped.Add(uint64(len(payload)))
		return s, nil
	}
	s.lastSeenNs = now

	// FIN/RST → after current payload is processed, mark done.
	finalize := (tcpFlags & (tcpFIN | tcpRST)) != 0

	if len(payload) > 0 {
		m.mergePayload(s, tcpSeq, payload)
	}

	if finalize {
		s.done = true
		m.stats.StreamsParsed.Add(1) // not strictly "parsed" but treated as terminal
	}

	if len(s.buf) == 0 {
		return s, nil
	}
	return s, s.buf
}

// mergePayload stages a segment into s.pending, then drains a contiguous run.
//
// Invariant after the call:
//   - s.buf holds the longest contiguous byte range starting from the lowest
//     seq we've ever seen for this half-flow.
//   - s.baseSeq is the seq corresponding to s.buf[0]; s.nextSeq = baseSeq+len(buf).
//   - s.pending holds future segments not yet contiguous.
//
// Handles OOO arrival of the very first packet correctly: we don't commit to
// any baseline until we drain, and the drain always starts from min(pending).
//
// Duplicates / overlaps: a segment fully inside [baseSeq, nextSeq) is dropped
// as retransmission. A segment overlapping the tail is trimmed to its new
// bytes. Pending dedup keeps the longer payload at the same seq.
func (m *Manager) mergePayload(s *Stream, seq uint32, payload []byte) {
	// 1. Discard / trim segments overlapping with what we already have in buf.
	if s.hasBase {
		end := seq + uint32(len(payload))
		// Fully inside [baseSeq, nextSeq) → pure retransmission.
		if !seqLT(seq, s.baseSeq) && !seqGT(end, s.nextSeq) {
			m.stats.SegmentsRetx.Add(1)
			return
		}
		// Tail overlap: trim head off so we only keep new bytes.
		if !seqLT(seq, s.baseSeq) && seqLT(seq, s.nextSeq) && seqGT(end, s.nextSeq) {
			off := int(s.nextSeq - seq)
			payload = payload[off:]
			seq = s.nextSeq
		}
		// Head overlap: segment starts before baseSeq, ends past it. Trim
		// tail to what fits before baseSeq (we'll prepend that prefix).
		if seqLT(seq, s.baseSeq) && seqGT(end, s.baseSeq) {
			cut := int(s.baseSeq - seq)
			payload = payload[:cut]
			end = s.baseSeq
		}
		// Strictly before baseSeq and doesn't reach it → can't extend backward
		// (we'd need a gap to track). Drop as historical.
		if seqLT(seq, s.baseSeq) && seqLT(end, s.baseSeq) {
			m.stats.SegmentsRetx.Add(1)
			return
		}
		// Segment ends exactly at baseSeq → prepend now (don't need pending).
		if seqLT(seq, s.baseSeq) && end == s.baseSeq {
			cp := make([]byte, len(payload))
			copy(cp, payload)
			// Prepend; cap-check before allocating new slice.
			if len(s.buf)+len(cp) > m.maxBuf {
				s.done = true
				s.buf = nil
				s.pending = nil
				m.stats.BufferCapHit.Add(1)
				m.stats.StreamsParsed.Add(1)
				return
			}
			newBuf := make([]byte, 0, len(cp)+len(s.buf))
			newBuf = append(newBuf, cp...)
			newBuf = append(newBuf, s.buf...)
			s.buf = newBuf
			s.baseSeq = seq
			m.stats.BytesAssembled.Add(uint64(len(cp)))
			// After prepending, an earlier-still segment might now fit in
			// pending → re-run drainContiguous to merge any forward bytes.
			m.drainContiguous(s)
			return
		}
	}

	// 2. Queue in pending. Prefer longer payload for the same seq.
	if existing, ok := s.pending[seq]; ok {
		if len(existing) >= len(payload) {
			m.stats.SegmentsRetx.Add(1)
			return
		}
	} else if len(s.pending) >= m.maxPending {
		m.stats.PendingCapHit.Add(1)
		s.done = true
		s.buf = nil
		s.pending = nil
		m.stats.StreamsParsed.Add(1)
		return
	}
	// Copy: input references SHM bytes that vanish after the Handler returns.
	cp := make([]byte, len(payload))
	copy(cp, payload)
	if _, isNew := s.pending[seq]; !isNew {
		m.stats.SegmentsOOO.Add(1)
	}
	s.pending[seq] = cp

	// 3. Drain a contiguous run.
	m.drainContiguous(s)
}

// drainContiguous moves the longest contiguous run from pending into buf.
// Caller must hold s.mu.
func (m *Manager) drainContiguous(s *Stream) {
	// Find the lowest seq currently in pending (modular: use the smallest
	// distance from baseSeq if base is set; otherwise just min over the map).
	var startSeq uint32
	if s.hasBase {
		// We extend from buf forward; the only way to grow buf is pending[nextSeq].
		startSeq = s.nextSeq
		seg, ok := s.pending[startSeq]
		if !ok {
			return
		}
		_ = seg
	} else {
		// No baseline yet → pick min seq in pending.
		first := true
		for k := range s.pending {
			if first || seqLT(k, startSeq) {
				startSeq = k
				first = false
			}
		}
		if first {
			return
		}
		// Commit baseline.
		s.baseSeq = startSeq
		s.nextSeq = startSeq
		s.hasBase = true
	}

	// Walk forward, appending each contiguous segment.
	for {
		seg, ok := s.pending[s.nextSeq]
		if !ok {
			return
		}
		delete(s.pending, s.nextSeq)
		m.appendBytes(s, seg)
		s.nextSeq += uint32(len(seg))
		if s.done {
			return
		}
	}
}

// appendBytes appends b to s.buf, enforcing the buffer cap. Caller must hold s.mu.
func (m *Manager) appendBytes(s *Stream, b []byte) {
	room := m.maxBuf - len(s.buf)
	if room <= 0 {
		// Cap hit — mark done so future packets are cheap-dropped.
		if !s.done {
			s.done = true
			m.stats.BufferCapHit.Add(1)
			m.stats.StreamsParsed.Add(1)
		}
		return
	}
	if len(b) > room {
		b = b[:room]
		if !s.done {
			s.done = true
			m.stats.BufferCapHit.Add(1)
			m.stats.StreamsParsed.Add(1)
		}
	}
	s.buf = append(s.buf, b...)
	m.stats.BytesAssembled.Add(uint64(len(b)))
}

// getOrCreate returns the Stream for the given half-flow, creating it on demand.
// Baseline seq is committed only on first successful drain (see drainContiguous);
// this lets the very first packet arrive out of order and still be reassembled
// correctly.
func (m *Manager) getOrCreate(k halfKey, nowNs int64) *Stream {
	if existing, ok := m.flows.Load(k); ok {
		return existing.(*Stream)
	}
	s := &Stream{
		key:        k,
		pending:    make(map[uint32][]byte),
		lastSeenNs: nowNs,
		manager:    m,
	}
	actual, loaded := m.flows.LoadOrStore(k, s)
	if loaded {
		return actual.(*Stream)
	}
	m.stats.StreamsCreated.Add(1)
	m.stats.StreamsActive.Add(1)
	return s
}

// Run starts the background GC sweeper. Blocks until ctx is cancelled.
func (m *Manager) Run(ctx context.Context) error {
	t := time.NewTicker(m.sweepEvery)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-t.C:
			m.sweep(time.Now().UnixNano())
		}
	}
}

// sweep removes streams that are done or idle.
func (m *Manager) sweep(nowNs int64) {
	cutoff := nowNs - int64(m.maxIdle)
	m.flows.Range(func(k, v any) bool {
		s := v.(*Stream)
		s.mu.Lock()
		idle := s.lastSeenNs < cutoff
		drop := s.done || idle
		if drop {
			s.done = true
			s.buf = nil
			s.pending = nil
		}
		s.mu.Unlock()
		if drop {
			m.flows.Delete(k)
			m.stats.StreamsActive.Add(-1)
			m.stats.StreamsDropped.Add(1)
		}
		return true
	})
}

// ActiveStreams returns the current count of live half-streams (cheap).
func (m *Manager) ActiveStreams() int64 { return m.stats.StreamsActive.Load() }

// ───── Stream ────────────────────────────────────────────────────────────

// Stream is one half of a TCP flow's reassembly state.
type Stream struct {
	key halfKey
	mu  sync.Mutex

	hasBase    bool   // true once we've committed buf[0]'s seq baseline
	baseSeq    uint32 // TCP seq corresponding to buf[0]
	nextSeq    uint32 // baseSeq + len(buf)
	buf        []byte
	pending    map[uint32][]byte
	done       bool
	lastSeenNs int64

	manager *Manager
}

// Consume releases the first n bytes from the head of the stream buffer.
// Used by the L7 parser after it has fully consumed a record / message.
// Advances baseSeq so future retransmission checks remain correct.
func (s *Stream) Consume(n int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if n <= 0 || len(s.buf) == 0 {
		return
	}
	if n >= len(s.buf) {
		s.baseSeq += uint32(len(s.buf))
		s.buf = s.buf[:0]
		return
	}
	// Slide remaining bytes to the front. Reuse the backing array.
	copy(s.buf, s.buf[n:])
	s.buf = s.buf[:len(s.buf)-n]
	s.baseSeq += uint32(n)
}

// MarkParsed flags the stream as terminal. Future Process() calls on this
// half-flow will short-circuit and drop payload (cheap).
func (s *Stream) MarkParsed() {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.done {
		return
	}
	s.done = true
	s.buf = nil
	s.pending = nil
	s.manager.stats.StreamsParsed.Add(1)
}

// Done reports whether the stream is marked terminal.
func (s *Stream) Done() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.done
}

// Len returns the current assembled byte count (cheap, lock-protected).
func (s *Stream) Len() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.buf)
}

// ───── helpers: TCP header + flow key ────────────────────────────────────

const (
	tcpFIN = 0x01
	tcpRST = 0x04
)

// halfKey identifies one direction of a TCP flow. Using arrays (not slices)
// keeps it map-comparable.
type halfKey struct {
	srcIP   [16]byte
	dstIP   [16]byte
	srcPort uint16
	dstPort uint16
}

func halfKeyFromPacket(p *ipc.PacketFrame) halfKey {
	return halfKey{
		srcIP:   p.SrcIP,
		dstIP:   p.DstIP,
		srcPort: p.SrcPort,
		dstPort: p.DstPort,
	}
}

// extractTCPPayload parses the L2-L4 headers from a raw ethernet frame and
// returns (seq, flags, payload, ok). It supports Ethernet → IPv4/IPv6 → TCP
// with no VLAN tags and no IPv6 extension headers (M1 scope).
func extractTCPPayload(p *ipc.PacketFrame) (seq uint32, flags uint8, payload []byte, ok bool) {
	b := p.Bytes
	if len(b) < 14 {
		return 0, 0, nil, false
	}
	etherType := binary.BigEndian.Uint16(b[12:14])
	off := 14

	switch etherType {
	case 0x0800: // IPv4
		if len(b) < off+20 {
			return 0, 0, nil, false
		}
		ihl := int(b[off]&0x0f) * 4
		if ihl < 20 || len(b) < off+ihl {
			return 0, 0, nil, false
		}
		if b[off+9] != 6 { // protocol != TCP
			return 0, 0, nil, false
		}
		totalLen := int(binary.BigEndian.Uint16(b[off+2 : off+4]))
		ipEnd := off + totalLen
		if ipEnd > len(b) {
			ipEnd = len(b)
		}
		off += ihl
		return parseTCP(b[off:ipEnd])

	case 0x86dd: // IPv6
		if len(b) < off+40 {
			return 0, 0, nil, false
		}
		if b[off+6] != 6 { // next header != TCP (no extension header support)
			return 0, 0, nil, false
		}
		payloadLen := int(binary.BigEndian.Uint16(b[off+4 : off+6]))
		ipEnd := off + 40 + payloadLen
		if ipEnd > len(b) {
			ipEnd = len(b)
		}
		off += 40
		return parseTCP(b[off:ipEnd])
	}
	return 0, 0, nil, false
}

// seqLT reports whether a < b in TCP sequence-number modular arithmetic.
func seqLT(a, b uint32) bool { return int32(a-b) < 0 }

// seqGT reports whether a > b in TCP sequence-number modular arithmetic.
func seqGT(a, b uint32) bool { return int32(a-b) > 0 }

func parseTCP(tcp []byte) (seq uint32, flags uint8, payload []byte, ok bool) {
	if len(tcp) < 20 {
		return 0, 0, nil, false
	}
	dataOff := int(tcp[12]>>4) * 4
	if dataOff < 20 || dataOff > len(tcp) {
		return 0, 0, nil, false
	}
	seq = binary.BigEndian.Uint32(tcp[4:8])
	flags = tcp[13]
	payload = tcp[dataOff:]
	return seq, flags, payload, true
}
