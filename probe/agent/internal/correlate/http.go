package correlate

import (
	"sync"
	"time"

	"netsentry/probe/agent/pkg/model"
)

// HTTPCorrelator pairs HTTP/1.x requests with responses by FIFO order
// inside a TCP flow. Why FIFO?
//
//   - HTTP/1.0:    one request per connection — trivial.
//   - HTTP/1.1:    same connection re-used (keep-alive); responses come
//     back in the same order requests went out (the spec
//     forbids reordering even with pipelining).
//   - HTTP/2 / 3:  multiplexed; CANNOT be paired by FIFO. We don't see
//     HTTP/2 packets here anyway since they ride on TLS
//     and the agent's HTTP parser only handles cleartext.
//
// So FIFO is correct for everything that lands in this correlator.
//
// Flow key = the 5-tuple in **client orientation** (client_ip:client_port
// → server_ip:server_port). Normalisation rule: when we see a request,
// src is client; when we see a response, dst is client. The correlator
// expects callers to call Push() with a Session whose direction has
// already been determined (Method != "" → request, StatusCode > 0 →
// response).
type HTTPCorrelator struct {
	// mu guards `flows`. Push() runs on the IPC pump, Sweep() on a
	// separate ticker. Contention is negligible at HTTP rates.
	mu    sync.Mutex
	cap   int
	ttl   time.Duration
	flows map[flowKey]*httpFlowQueue
	emit  func(*model.HTTPTransaction)
}

type flowKey struct {
	clientIP   string
	serverIP   string
	clientPort uint16
	serverPort uint16
}

// One pending request per flow (or a small queue when HTTP/1.1
// pipelining is in use). In practice nearly all clients now use one
// request per connection (or HTTP/2), so the queue is bounded at
// capacity to defend against rare pipelining bursts.
type httpFlowQueue struct {
	pending  []*model.HTTPTransaction // oldest at index 0
	lastSeen time.Time
}

const httpQueueMax = 8 // generous; HTTP/1.1 RFC 7230 makes 1 typical, 4 the practical worst case

// NewHTTP builds an HTTP correlator. `cap` bounds the number of active
// flows tracked (default 4096); `ttl` is the per-request response wait
// (default 30 s — covers most real-world request timeouts).
func NewHTTP(cap int, ttl time.Duration, emit func(*model.HTTPTransaction)) *HTTPCorrelator {
	if cap <= 0 {
		cap = 4096
	}
	if ttl <= 0 {
		ttl = 30 * time.Second
	}
	return &HTTPCorrelator{
		cap:   cap,
		ttl:   ttl,
		flows: make(map[flowKey]*httpFlowQueue, cap),
		emit:  emit,
	}
}

// Push consumes one parsed HTTP Session. Direction is inferred from the
// fields populated by parser.ParseHTTP: Method != "" means request,
// StatusCode > 0 means response. Sessions with neither (rare; partial
// reads of headers without a request line) are ignored.
func (c *HTTPCorrelator) Push(s *model.Session) {
	if s == nil || s.Type != "HTTP" {
		return
	}

	c.mu.Lock()
	defer c.mu.Unlock()

	switch {
	case s.Method != "":
		c.handleRequest(s)
	case s.StatusCode > 0:
		c.handleResponse(s)
	}
}

// Sweep emits Timeout=true transactions for any pending request older
// than the TTL. Call from a periodic ticker.
func (c *HTTPCorrelator) Sweep(now time.Time) {
	c.mu.Lock()
	defer c.mu.Unlock()
	cutoff := now.Add(-c.ttl)
	for k, q := range c.flows {
		// Drop pending requests older than cutoff (oldest first).
		i := 0
		for ; i < len(q.pending); i++ {
			if q.pending[i].RequestTimestamp.After(cutoff) {
				break
			}
			tx := q.pending[i]
			tx.Timeout = true
			c.emit(tx)
		}
		if i > 0 {
			q.pending = q.pending[i:]
		}
		if len(q.pending) == 0 && q.lastSeen.Before(cutoff) {
			delete(c.flows, k)
		}
	}
}

// Len returns the number of active flows currently tracked.
func (c *HTTPCorrelator) Len() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return len(c.flows)
}

// ── internals ─────────────────────────────────────────────────────────

func (c *HTTPCorrelator) handleRequest(s *model.Session) {
	k := flowKey{
		clientIP:   ipString(s.FiveTuple.SrcIP),
		serverIP:   ipString(s.FiveTuple.DstIP),
		clientPort: s.FiveTuple.SrcPort,
		serverPort: s.FiveTuple.DstPort,
	}

	if len(c.flows) >= c.cap {
		c.evictOldestFlow()
	}

	q := c.flows[k]
	if q == nil {
		q = &httpFlowQueue{}
		c.flows[k] = q
	}
	q.lastSeen = s.Timestamp

	if len(q.pending) >= httpQueueMax {
		// Bound the per-flow queue: drop the oldest as Timeout to
		// keep memory usage predictable under malformed/abusive traffic.
		oldest := q.pending[0]
		oldest.Timeout = true
		c.emit(oldest)
		q.pending = q.pending[1:]
	}

	tx := &model.HTTPTransaction{
		RequestTimestamp: s.Timestamp,
		ClientIP:         k.clientIP,
		ClientPort:       k.clientPort,
		ServerIP:         k.serverIP,
		ServerPort:       k.serverPort,
		Method:           s.Method,
		Host:             s.Host,
		Path:             s.Path,
		UserAgent:        s.UserAgent,
		RequestSize:      s.PayloadSize,
		ProcessPID:       s.ProcessPID,
		ProcessName:      s.ProcessName,
	}
	q.pending = append(q.pending, tx)
}

func (c *HTTPCorrelator) handleResponse(s *model.Session) {
	// On the response, src=server and dst=client. Flip back to client
	// orientation for lookup.
	k := flowKey{
		clientIP:   ipString(s.FiveTuple.DstIP),
		serverIP:   ipString(s.FiveTuple.SrcIP),
		clientPort: s.FiveTuple.DstPort,
		serverPort: s.FiveTuple.SrcPort,
	}

	q := c.flows[k]
	if q == nil || len(q.pending) == 0 {
		// Stray response (we missed the request, or this is the first
		// response after agent restart). Emit as a request-less record
		// so the dashboard at least surfaces the status_code.
		c.emit(&model.HTTPTransaction{
			RequestTimestamp:    s.Timestamp,
			ResponseTimestamp:   s.Timestamp,
			ClientIP:            k.clientIP,
			ClientPort:          k.clientPort,
			ServerIP:            k.serverIP,
			ServerPort:          k.serverPort,
			StatusCode:          s.StatusCode,
			ResponseContentType: s.ContentType,
			ResponseSize:        s.PayloadSize,
		})
		return
	}

	// FIFO match: pop the oldest pending request.
	tx := q.pending[0]
	q.pending = q.pending[1:]
	q.lastSeen = s.Timestamp

	tx.ResponseTimestamp = s.Timestamp
	tx.LatencyMs = float64(s.Timestamp.Sub(tx.RequestTimestamp).Microseconds()) / 1000.0
	tx.StatusCode = s.StatusCode
	tx.ResponseContentType = s.ContentType
	tx.ResponseSize = s.PayloadSize
	c.emit(tx)
}

// evictOldestFlow drops the flow whose lastSeen is oldest. We accept O(N)
// here because flow capacity is small (default 4096) and eviction is
// rare. If hot-path becomes an issue, swap in an LRU like dns.go does.
func (c *HTTPCorrelator) evictOldestFlow() {
	var victim flowKey
	var victimSeen time.Time
	first := true
	for k, q := range c.flows {
		if first || q.lastSeen.Before(victimSeen) {
			victim = k
			victimSeen = q.lastSeen
			first = false
		}
	}
	if !first {
		// Time out any pending requests on the evicted flow so the
		// hostname is at least reported.
		if q := c.flows[victim]; q != nil {
			for _, tx := range q.pending {
				tx.Timeout = true
				c.emit(tx)
			}
		}
		delete(c.flows, victim)
	}
}
