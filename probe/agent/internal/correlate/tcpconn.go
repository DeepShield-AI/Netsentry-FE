// tcpconn.go: tracks TCP three-way-handshake timing (SYN → SYN-ACK) to
// compute connection setup latency, one leg of the "page load" network
// waterfall (the other legs are TLS handshake time and HTTP TTFB, which
// already exists via HTTPCorrelator).
//
// Design mirrors HTTPCorrelator: a bounded map keyed on the client-
// oriented 5-tuple (the SYN sender's perspective), FIFO/oldest eviction
// to bound memory, no goroutines (called synchronously from the
// dispatcher's hot path).
//
// Resolved connect times are held in a second short-lived map so the
// first L7 evidence on that connection (HTTP request, TLS Client Hello)
// can claim it via ConsumeConnectMs. Unclaimed entries expire after
// resolvedTTL so a connection that's never used for HTTP/TLS doesn't
// leak memory.
package correlate

import (
	"sync"
	"time"

	"netsentry/probe/agent/pkg/model"
)

const (
	// DefaultTCPConnCap bounds the pending-SYN and resolved maps.
	DefaultTCPConnCap = 8192
	// defaultResolvedTTL: how long a resolved connect-time waits to be
	// claimed by ConsumeConnectMs before it's swept away.
	defaultResolvedTTL = 10 * time.Second
	// defaultSynTTL: how long a pending SYN waits for its SYN-ACK.
	defaultSynTTL = 5 * time.Second
)

type tcpConnKey struct {
	clientIP   string
	serverIP   string
	clientPort uint16
	serverPort uint16
}

type pendingSYN struct {
	ts time.Time
}

type resolvedConn struct {
	connectMs float64
	ts        time.Time
}

// TCPConnTracker computes TCP connect latency from observed SYN/SYN-ACK
// packets. Safe for single-goroutine synchronous use (matches the
// dispatcher's non-concurrent hot path); the mutex is defense-in-depth.
type TCPConnTracker struct {
	mu    sync.Mutex
	cap   int
	syn   map[tcpConnKey]pendingSYN
	order []tcpConnKey // insertion order for pending SYNs, for eviction

	resolved      map[tcpConnKey]resolvedConn
	resolvedOrder []tcpConnKey
}

// NewTCPConnTracker creates a tracker. cap<=0 uses DefaultTCPConnCap.
func NewTCPConnTracker(cap int) *TCPConnTracker {
	if cap <= 0 {
		cap = DefaultTCPConnCap
	}
	return &TCPConnTracker{
		cap:      cap,
		syn:      make(map[tcpConnKey]pendingSYN, 256),
		resolved: make(map[tcpConnKey]resolvedConn, 256),
	}
}

// OnSYN records a pure-SYN (client → server) packet's timestamp.
func (t *TCPConnTracker) OnSYN(ft model.FiveTuple, ts time.Time) {
	k := tcpConnKey{clientIP: ft.SrcIP, serverIP: ft.DstIP, clientPort: ft.SrcPort, serverPort: ft.DstPort}
	t.mu.Lock()
	defer t.mu.Unlock()
	if _, exists := t.syn[k]; !exists {
		if len(t.order) >= t.cap {
			victim := t.order[0]
			t.order = t.order[1:]
			delete(t.syn, victim)
		}
		t.order = append(t.order, k)
	}
	t.syn[k] = pendingSYN{ts: ts}
}

// OnSYNACK records a SYN-ACK (server → client) packet's timestamp,
// matches it against a pending SYN, stashes the resolved connect time
// for the first L7 packet to claim, and returns the latency in ms.
func (t *TCPConnTracker) OnSYNACK(ft model.FiveTuple, ts time.Time) (ms float64, matched bool) {
	// The SYN-ACK is server→client, so the client-oriented key swaps src/dst.
	k := tcpConnKey{clientIP: ft.DstIP, serverIP: ft.SrcIP, clientPort: ft.DstPort, serverPort: ft.SrcPort}
	t.mu.Lock()
	defer t.mu.Unlock()
	syn, ok := t.syn[k]
	if !ok || ts.Before(syn.ts) {
		return 0, false
	}
	delete(t.syn, k) // matched; stop tracking (order slice entry is a harmless stale ref, GC'd on next eviction pass)
	ms = float64(ts.Sub(syn.ts).Microseconds()) / 1000.0
	if _, exists := t.resolved[k]; !exists {
		if len(t.resolvedOrder) >= t.cap {
			victim := t.resolvedOrder[0]
			t.resolvedOrder = t.resolvedOrder[1:]
			delete(t.resolved, victim)
		}
		t.resolvedOrder = append(t.resolvedOrder, k)
	}
	t.resolved[k] = resolvedConn{connectMs: ms, ts: ts}
	return ms, true
}

// ConsumeConnectMs looks up (and removes) the resolved connect time for
// the connection identified by ft (client-oriented: SrcIP/SrcPort is the
// client, as seen from an HTTP request or TLS Client Hello packet).
// Returns ok=false if no matching SYN/SYN-ACK pair was observed, or the
// entry expired unclaimed.
func (t *TCPConnTracker) ConsumeConnectMs(ft model.FiveTuple, now time.Time) (ms float64, ok bool) {
	k := tcpConnKey{clientIP: ft.SrcIP, serverIP: ft.DstIP, clientPort: ft.SrcPort, serverPort: ft.DstPort}
	t.mu.Lock()
	defer t.mu.Unlock()
	r, exists := t.resolved[k]
	if !exists {
		return 0, false
	}
	delete(t.resolved, k)
	if now.Sub(r.ts) > defaultResolvedTTL {
		return 0, false
	}
	return r.connectMs, true
}

// Sweep removes stale pending-SYN and resolved entries. Intended to be
// called periodically (e.g. once a second) from the dispatcher's
// existing correlator sweep loop.
func (t *TCPConnTracker) Sweep(now time.Time) {
	t.mu.Lock()
	defer t.mu.Unlock()
	for k, v := range t.syn {
		if now.Sub(v.ts) > defaultSynTTL {
			delete(t.syn, k)
		}
	}
	for k, v := range t.resolved {
		if now.Sub(v.ts) > defaultResolvedTTL {
			delete(t.resolved, k)
		}
	}
}
