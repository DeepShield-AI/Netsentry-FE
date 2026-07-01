// tlshandshake.go: times Client Hello → first server-side TLS handshake
// evidence (Server Hello or Certificate) to approximate TLS negotiation
// latency. This is NOT full handshake completion — TLS 1.3's Finished
// message is encrypted and unobservable from passive capture — but it's
// a useful network-layer proxy alongside TCPConnTracker's connect time.
//
// Same bounded-map + client-oriented-key design as TCPConnTracker.
package correlate

import (
	"sync"
	"time"

	"siteguard/probe/agent/pkg/model"
)

const (
	DefaultTLSHandshakeCap = 8192
	defaultClientHelloTTL  = 10 * time.Second
)

type tlsKey struct {
	clientIP   string
	serverIP   string
	clientPort uint16
	serverPort uint16
}

type pendingClientHello struct {
	ts time.Time
}

// TLSHandshakeTracker matches a Client Hello with the first server-side
// handshake record on the same connection.
type TLSHandshakeTracker struct {
	mu    sync.Mutex
	cap   int
	hello map[tlsKey]pendingClientHello
	order []tlsKey
}

// NewTLSHandshakeTracker creates a tracker. cap<=0 uses DefaultTLSHandshakeCap.
func NewTLSHandshakeTracker(cap int) *TLSHandshakeTracker {
	if cap <= 0 {
		cap = DefaultTLSHandshakeCap
	}
	return &TLSHandshakeTracker{
		cap:   cap,
		hello: make(map[tlsKey]pendingClientHello, 256),
	}
}

// OnClientHello records a Client Hello's timestamp for the connection
// identified by ft (client-oriented: SrcIP is the client).
func (t *TLSHandshakeTracker) OnClientHello(ft model.FiveTuple, ts time.Time) {
	k := tlsKey{clientIP: ft.SrcIP, serverIP: ft.DstIP, clientPort: ft.SrcPort, serverPort: ft.DstPort}
	t.mu.Lock()
	defer t.mu.Unlock()
	if _, exists := t.hello[k]; !exists {
		if len(t.order) >= t.cap {
			victim := t.order[0]
			t.order = t.order[1:]
			delete(t.hello, victim)
		}
		t.order = append(t.order, k)
	}
	t.hello[k] = pendingClientHello{ts: ts}
}

// OnServerEvidence reports the handshake latency (ms) once the first
// server-side handshake record (Server Hello / Certificate) for the
// matching connection is seen. ft is server-oriented (SrcIP=server, as
// observed on that packet); the entry is consumed on first match so
// subsequent server records (e.g. Certificate after Server Hello) don't
// re-fire. Returns ok=false if no matching Client Hello was tracked.
func (t *TLSHandshakeTracker) OnServerEvidence(ft model.FiveTuple, ts time.Time) (ms float64, ok bool) {
	k := tlsKey{clientIP: ft.DstIP, serverIP: ft.SrcIP, clientPort: ft.DstPort, serverPort: ft.SrcPort}
	t.mu.Lock()
	defer t.mu.Unlock()
	h, exists := t.hello[k]
	if !exists || ts.Before(h.ts) {
		return 0, false
	}
	delete(t.hello, k)
	return float64(ts.Sub(h.ts).Microseconds()) / 1000.0, true
}

// Sweep removes stale unmatched Client Hello entries.
func (t *TLSHandshakeTracker) Sweep(now time.Time) {
	t.mu.Lock()
	defer t.mu.Unlock()
	for k, v := range t.hello {
		if now.Sub(v.ts) > defaultClientHelloTTL {
			delete(t.hello, k)
		}
	}
}
