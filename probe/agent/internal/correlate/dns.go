// Package correlate pairs request/response packets into transactions.
//
// DNS uses an explicit 16-bit Transaction ID in the header — perfect
// natural correlation key. We index pending queries by
// `(client_ip, server_ip, client_port, server_port, txid)` (the response
// arrives with src/dst flipped, so we normalise on lookup).
//
// HTTP has no transaction ID and we instead match by FIFO order within
// a TCP flow (HTTP/1.x preserves order on the wire).
//
// Both correlators are bounded:
//   - capacity (max in-flight pending entries; oldest evicted on overflow)
//   - TTL    (queries waiting longer than `ttl` are emitted with
//     Timeout=true and dropped)
//
// Each correlator is concurrency-safe: Push() runs on the IPC pump
// goroutine while Sweep() runs from a periodic ticker, so a small
// mutex guards the internal map. Contention is negligible (one Push
// per packet, one Sweep per second).
package correlate

import (
	"net"
	"strconv"
	"strings"
	"sync"
	"time"

	"siteguard/probe/agent/pkg/model"
)

// dnsKey identifies a DNS query awaiting its response.
type dnsKey struct {
	clientIP   string // string form so the key is comparable for map use
	serverIP   string
	clientPort uint16
	serverPort uint16
	txID       uint16
}

type pendingDNS struct {
	key  dnsKey
	tx   *model.DNSTransaction
	prev *pendingDNS // doubly linked LRU list, most-recent at head
	next *pendingDNS
}

// DNSCorrelator pairs DNS queries with responses on (5-tuple, TxID).
//
// Capacity bounds the in-flight map (default 4096); when full the oldest
// pending entry is evicted as Timeout=true. TTL is checked lazily on
// every Push and during periodic Sweep().
type DNSCorrelator struct {
	// mu guards pending/head/tail. Push() runs on the IPC pump goroutine,
	// Sweep() on a separate ticker goroutine — both mutate the same map.
	// Contention is low (Push at packet rate, Sweep once a second) so a
	// plain mutex beats sync.Map / channels here.
	mu      sync.Mutex
	cap     int
	ttl     time.Duration
	pending map[dnsKey]*pendingDNS
	// LRU list: head = most recent insert; tail = oldest. We evict the
	// tail on capacity overflow. Both eviction and TTL emit a Timeout
	// transaction so callers see the hostname even when the response
	// was lost (most useful failure mode in the wild).
	head, tail *pendingDNS

	// emit is called once per completed (or timed-out) transaction.
	// Invoked while holding the mutex — keep the callback cheap (it
	// currently only pushes onto a lock-free ring + bumps an atomic
	// counter, which is fine).
	emit func(*model.DNSTransaction)
}

// NewDNS builds a DNS correlator. `emit` receives every completed
// transaction (paired or timed-out). `cap` of 0 falls back to 4096,
// `ttl` of 0 falls back to 5 s.
func NewDNS(cap int, ttl time.Duration, emit func(*model.DNSTransaction)) *DNSCorrelator {
	if cap <= 0 {
		cap = 4096
	}
	if ttl <= 0 {
		ttl = 5 * time.Second
	}
	return &DNSCorrelator{
		cap:     cap,
		ttl:     ttl,
		pending: make(map[dnsKey]*pendingDNS, cap),
		emit:    emit,
	}
}

// Push consumes one parsed DNS Session. It either:
//   - stashes a query (DNSIsResp=false), or
//   - looks up the matching pending query for a response, emits the
//     paired transaction and deletes it, or
//   - emits a "stray response" (no matching query — happens with
//     out-of-order capture or if we missed the query packet).
//
// Pushes may also trigger TTL eviction of older pending queries.
func (c *DNSCorrelator) Push(s *model.Session) {
	if s == nil || s.Type != "DNS" {
		return
	}

	c.mu.Lock()
	defer c.mu.Unlock()

	// Lazy TTL sweep on every Push. Bounded work: scans only the
	// expired tail of the LRU list, never the whole map.
	c.sweepLocked(s.Timestamp)

	if s.DNSIsResp {
		c.handleResponse(s)
		return
	}
	c.insertQuery(s)
}

// Sweep emits any pending query whose age exceeds the TTL as a
// Timeout=true transaction. Call periodically (e.g. once a second) so
// queries on idle hosts also get reported.
func (c *DNSCorrelator) Sweep(now time.Time) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.sweepLocked(now)
}

// Len returns the number of in-flight queries (for metrics / debugging).
func (c *DNSCorrelator) Len() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return len(c.pending)
}

// ── internals ─────────────────────────────────────────────────────────

func (c *DNSCorrelator) insertQuery(s *model.Session) {
	clientIP := ipString(s.FiveTuple.SrcIP)
	serverIP := ipString(s.FiveTuple.DstIP)
	k := dnsKey{
		clientIP:   clientIP,
		serverIP:   serverIP,
		clientPort: s.FiveTuple.SrcPort,
		serverPort: s.FiveTuple.DstPort,
		txID:       s.DNSTxID,
	}

	// If a duplicate query is already pending (retransmit), keep the
	// oldest timestamp — that's the original send time. Just refresh
	// LRU position so the entry doesn't time out.
	if existing, ok := c.pending[k]; ok {
		c.lruMoveToHead(existing)
		return
	}

	if len(c.pending) >= c.cap {
		c.evictOldestAsTimeout()
	}

	tx := &model.DNSTransaction{
		QueryTimestamp: s.Timestamp,
		ClientIP:       clientIP,
		ClientPort:     s.FiveTuple.SrcPort,
		ServerIP:       serverIP,
		ServerPort:     s.FiveTuple.DstPort,
		TxID:           s.DNSTxID,
		Domain:         s.Domain,
		QueryType:      s.QueryType,
		ProcessPID:     s.ProcessPID,
		ProcessName:    s.ProcessName,
	}
	p := &pendingDNS{key: k, tx: tx}
	c.pending[k] = p
	c.lruInsertAtHead(p)
}

func (c *DNSCorrelator) handleResponse(s *model.Session) {
	// Response: src=server, dst=client. Flip back to query orientation
	// for lookup.
	k := dnsKey{
		clientIP:   ipString(s.FiveTuple.DstIP),
		serverIP:   ipString(s.FiveTuple.SrcIP),
		clientPort: s.FiveTuple.DstPort,
		serverPort: s.FiveTuple.SrcPort,
		txID:       s.DNSTxID,
	}

	p, ok := c.pending[k]
	if !ok {
		// Stray response — emit standalone so the dashboard at least
		// shows the answer. Domain/QueryType were re-parsed from the
		// response packet itself; latency is unknown.
		c.emit(&model.DNSTransaction{
			QueryTimestamp:    s.Timestamp,
			ResponseTimestamp: s.Timestamp,
			ClientIP:          k.clientIP,
			ClientPort:        k.clientPort,
			ServerIP:          k.serverIP,
			ServerPort:        k.serverPort,
			TxID:              s.DNSTxID,
			Domain:            s.Domain,
			QueryType:         s.QueryType,
			Rcode:             s.DNSRcode,
			RcodeText:         rcodeName(s.DNSRcode),
			ResponseIPs:       s.ResponseIPs,
			ProcessPID:        s.ProcessPID,
			ProcessName:       s.ProcessName,
		})
		return
	}

	c.lruRemove(p)
	delete(c.pending, k)

	tx := p.tx
	tx.ResponseTimestamp = s.Timestamp
	tx.LatencyMs = float64(s.Timestamp.Sub(tx.QueryTimestamp).Microseconds()) / 1000.0
	tx.Rcode = s.DNSRcode
	tx.RcodeText = rcodeName(s.DNSRcode)
	tx.ResponseIPs = s.ResponseIPs
	c.emit(tx)
}

// sweepLocked drops every pending query whose age > ttl, emitting a
// Timeout transaction for each. Walks the LRU tail until it finds a
// non-expired entry, so cost is proportional to the eviction count,
// not the map size.
func (c *DNSCorrelator) sweepLocked(now time.Time) {
	cutoff := now.Add(-c.ttl)
	for c.tail != nil && !c.tail.tx.QueryTimestamp.After(cutoff) {
		victim := c.tail
		c.lruRemove(victim)
		delete(c.pending, victim.key)
		victim.tx.Timeout = true
		c.emit(victim.tx)
	}
}

func (c *DNSCorrelator) evictOldestAsTimeout() {
	if c.tail == nil {
		return
	}
	victim := c.tail
	c.lruRemove(victim)
	delete(c.pending, victim.key)
	victim.tx.Timeout = true
	c.emit(victim.tx)
}

// LRU helpers. We keep a tiny hand-rolled list to avoid pulling in
// container/list (which boxes everything via interface{}).
func (c *DNSCorrelator) lruInsertAtHead(p *pendingDNS) {
	p.prev = nil
	p.next = c.head
	if c.head != nil {
		c.head.prev = p
	}
	c.head = p
	if c.tail == nil {
		c.tail = p
	}
}

func (c *DNSCorrelator) lruMoveToHead(p *pendingDNS) {
	if p == c.head {
		return
	}
	c.lruRemove(p)
	c.lruInsertAtHead(p)
}

func (c *DNSCorrelator) lruRemove(p *pendingDNS) {
	if p.prev != nil {
		p.prev.next = p.next
	} else if c.head == p {
		c.head = p.next
	}
	if p.next != nil {
		p.next.prev = p.prev
	} else if c.tail == p {
		c.tail = p.prev
	}
	p.prev, p.next = nil, nil
}

// ipString converts a model FiveTuple IP (string already, in our model)
// to its display form. We strip surrounding brackets that v6 IPs sometimes
// carry. Kept as a small helper so future schema changes don't have to
// touch every caller.
func ipString(s string) string {
	s = strings.Trim(s, "[]")
	if ip := net.ParseIP(s); ip != nil {
		return ip.String()
	}
	return s
}

// rcodeName maps a DNS Rcode value to its IANA mnemonic. Returns the
// numeric form when unknown so the dashboard can still render something.
func rcodeName(code int) string {
	switch code {
	case 0:
		return "NOERROR"
	case 1:
		return "FORMERR"
	case 2:
		return "SERVFAIL"
	case 3:
		return "NXDOMAIN"
	case 4:
		return "NOTIMP"
	case 5:
		return "REFUSED"
	case 6:
		return "YXDOMAIN"
	case 7:
		return "YXRRSET"
	case 8:
		return "NXRRSET"
	case 9:
		return "NOTAUTH"
	case 10:
		return "NOTZONE"
	default:
		return "RCODE_" + strconv.Itoa(code)
	}
}
