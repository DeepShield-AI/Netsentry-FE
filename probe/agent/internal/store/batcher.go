// batcher.go: per-table batching goroutine.
//
// Responsibilities:
//   - Receive sessions on a buffered channel (queue) without blocking the
//     producer.
//   - Accumulate up to maxRows in a slice.
//   - Flush on whichever comes first: maxRows reached, or flushInterval
//     elapsed since the first row of the current batch.
//   - On flush, call the supplied flushFn synchronously. Failures are
//     retried with exponential backoff up to maxRetries; persistent
//     failures count toward Stats.BatchFail and the rows are dropped (we
//     never block the producer).
//   - On Close(), drain the queue and flush remaining rows.
//
// The batcher is intentionally generic over the row type: this lets us
// reuse it for DNS/HTTP/TLS/ICMP/alerts without copy-pasting the loop.
//
// Backpressure (v2): push first tries a non-blocking send. On overflow,
// if pushTimeout > 0 it waits up to that duration before dropping. This
// absorbs short ClickHouse stalls without blocking the hot path forever.

package store

import (
	"context"
	"errors"
	"log/slog"
	"sync"
	"sync/atomic"
	"time"
)

// Priority controls per-table queue sizing and drop policy.
type Priority int

const (
	// PriorityHigh — alerts, session_flows: large queue, never drop if possible.
	PriorityHigh Priority = iota
	// PriorityNormal — http/tls/icmp sessions, flows, transactions.
	PriorityNormal
	// PriorityLow — l2_frames, flow_features: bulk data, OK to drop.
	PriorityLow
)

// flushFn is called with a slice of rows when a flush is triggered.
// It must be safe to call concurrently with Push (the batcher serialises
// flushes itself, but the caller may invoke Close concurrently).
type flushFn[T any] func(ctx context.Context, rows []T) error

// batcherConfig holds all tunables for a single batcher instance.
type batcherConfig struct {
	Name          string
	QueueCap      int
	MaxRows       int
	FlushInterval time.Duration
	MaxRetries    int
	RetryBackoff  time.Duration
	PushTimeout   time.Duration // 0 = pure non-blocking (legacy)
	Priority      Priority
	Adaptive      bool // enable adaptive backpressure
}

// batcher accumulates rows of type T and periodically flushes them.
//
// T is typically *model.Session, *model.Flow, or *model.Alert.
type batcher[T any] struct {
	name          string // table identifier, for logging
	queue         chan T
	maxRows       int
	flushInterval time.Duration
	maxRetries    int
	retryBackoff  time.Duration
	pushTimeout   atomic.Int64 // current push timeout in nanoseconds (atomic for adaptive BP)
	priority      Priority
	flush         flushFn[T]
	stats         *Stats        // shared with the parent Store
	localDropped  atomic.Uint64 // per-table drop counter

	// adaptive backpressure
	adaptive     bool
	flushLatency atomic.Int64 // EMA of flush duration in nanoseconds

	closeOnce sync.Once
	done      chan struct{}
}

func newBatcher[T any](cfg batcherConfig, fn flushFn[T], stats *Stats) *batcher[T] {
	if cfg.MaxRetries <= 0 {
		cfg.MaxRetries = 3
	}
	if cfg.RetryBackoff <= 0 {
		cfg.RetryBackoff = 200 * time.Millisecond
	}
	b := &batcher[T]{
		name:          cfg.Name,
		queue:         make(chan T, cfg.QueueCap),
		maxRows:       cfg.MaxRows,
		flushInterval: cfg.FlushInterval,
		maxRetries:    cfg.MaxRetries,
		retryBackoff:  cfg.RetryBackoff,
		priority:      cfg.Priority,
		flush:         fn,
		stats:         stats,
		done:          make(chan struct{}),
	}
	b.pushTimeout.Store(int64(cfg.PushTimeout))
	return b
}

// push tries to enqueue a row. Strategy:
//  1. Non-blocking try (fast path — zero overhead when queue has room).
//  2. If full and pushTimeout > 0, wait up to pushTimeout (backpressure).
//  3. If still full, drop and bump counters.
func (b *batcher[T]) push(s T) bool {
	// Fast path: non-blocking.
	select {
	case b.queue <- s:
		b.stats.Pushed.Add(1)
		return true
	default:
	}

	// Backpressure: wait briefly before giving up.
	pt := time.Duration(b.pushTimeout.Load())
	if pt > 0 {
		timer := time.NewTimer(pt)
		select {
		case b.queue <- s:
			timer.Stop()
			b.stats.Pushed.Add(1)
			b.stats.BackpressureHits.Add(1)
			return true
		case <-timer.C:
		}
	}

	b.stats.Dropped.Add(1)
	b.localDropped.Add(1)
	// Log periodically so operator can see which table is dropping.
	if d := b.localDropped.Load(); d == 1 || d%10000 == 0 {
		slog.Warn("batcher: row dropped", "table", b.name, "total_dropped", d, "queue_cap", cap(b.queue), "priority", b.priority)
	}
	return false
}

// run is the consumer loop. Exits when the queue is closed (via Close).
// ctx controls flush deadlines for retries.
func (b *batcher[T]) run(ctx context.Context) {
	defer close(b.done)

	buf := make([]T, 0, b.maxRows)
	timer := time.NewTimer(b.flushInterval)
	timer.Stop() // start disarmed; arm only when buf is non-empty

	armTimer := func() {
		if !timer.Stop() {
			select {
			case <-timer.C:
			default:
			}
		}
		timer.Reset(b.flushInterval)
	}

	doFlush := func() {
		if len(buf) == 0 {
			return
		}
		b.flushWithRetry(ctx, buf)
		// Reset slice but keep capacity. Zero the elements so we don't pin
		// references (T may be a pointer/interface).
		var zero T
		for i := range buf {
			buf[i] = zero
		}
		buf = buf[:0]
	}

	for {
		select {
		case s, ok := <-b.queue:
			if !ok {
				// Queue closed — final flush and exit.
				doFlush()
				return
			}
			if len(buf) == 0 {
				armTimer()
			}
			buf = append(buf, s)
			if len(buf) >= b.maxRows {
				timer.Stop()
				select {
				case <-timer.C:
				default:
				}
				doFlush()
			}

		case <-timer.C:
			doFlush()

		case <-ctx.Done():
			// Drain any remaining queued items synchronously, then exit.
			for {
				select {
				case s, ok := <-b.queue:
					if !ok {
						doFlush()
						return
					}
					buf = append(buf, s)
				default:
					doFlush()
					return
				}
			}
		}
	}
}

// flushWithRetry retries the flush function with exponential backoff.
// When adaptive backpressure is enabled, it tracks flush latency and adjusts
// pushTimeout dynamically: high latency → longer timeout (absorb CH stalls);
// low latency → shorter timeout (faster drops, less memory pressure).
func (b *batcher[T]) flushWithRetry(parentCtx context.Context, rows []T) {
	start := time.Now()
	delay := b.retryBackoff
	for attempt := 0; attempt <= b.maxRetries; attempt++ {
		ctx, cancel := context.WithTimeout(parentCtx, 5*time.Second)
		err := b.flush(ctx, rows)
		cancel()
		if err == nil {
			b.stats.BatchOK.Add(1)
			b.stats.Inserted.Add(uint64(len(rows)))
			b.updateAdaptiveBackpressure(time.Since(start), true)
			return
		}
		// Record last error message for visibility.
		s := err.Error()
		b.stats.LastErrMsg.Store(&s)
		if attempt == b.maxRetries || errors.Is(err, context.Canceled) {
			break
		}
		select {
		case <-time.After(delay):
		case <-parentCtx.Done():
			break
		}
		delay *= 2
	}
	b.stats.BatchFail.Add(1)
	b.updateAdaptiveBackpressure(time.Since(start), false)
}

// updateAdaptiveBackpressure adjusts pushTimeout based on flush latency.
// Uses EMA (exponential moving average) with α=0.3 to smooth jitter.
// On success: if latency is low, decrease timeout; if high, increase.
// On failure: increase timeout to absorb CH stalls.
func (b *batcher[T]) updateAdaptiveBackpressure(elapsed time.Duration, success bool) {
	if !b.adaptive {
		return
	}
	elapsedNs := elapsed.Nanoseconds()
	// Update EMA of flush latency.
	prev := b.flushLatency.Load()
	if prev == 0 {
		b.flushLatency.Store(elapsedNs)
	} else {
		// EMA: new = α*current + (1-α)*old, α=0.3
		newEma := int64(float64(elapsedNs)*0.3 + float64(prev)*0.7)
		b.flushLatency.Store(newEma)
	}

	current := b.pushTimeout.Load()
	if current <= 0 {
		return // adaptive BP disabled for this priority (Low)
	}

	latency := time.Duration(b.flushLatency.Load())
	var newTimeout time.Duration

	if !success {
		// On failure, increase timeout by 50% (cap at 2s).
		newTimeout = time.Duration(float64(current) * 1.5)
		if newTimeout > 2*time.Second {
			newTimeout = 2 * time.Second
		}
	} else if latency > 500*time.Millisecond {
		// High latency: increase timeout to absorb stalls (cap at 2s).
		newTimeout = time.Duration(float64(current) * 1.3)
		if newTimeout > 2*time.Second {
			newTimeout = 2 * time.Second
		}
	} else if latency < 100*time.Millisecond {
		// Low latency: decrease timeout back toward baseline (floor at 50ms).
		newTimeout = time.Duration(float64(current) * 0.8)
		if newTimeout < 50*time.Millisecond {
			newTimeout = 50 * time.Millisecond
		}
	} else {
		// Normal latency: no change.
		return
	}

	if newTimeout != time.Duration(current) {
		b.pushTimeout.Store(int64(newTimeout))
		slog.Debug("batcher: adaptive backpressure adjusted",
			"table", b.name,
			"flush_latency_ema", latency,
			"old_timeout", time.Duration(current),
			"new_timeout", newTimeout,
		)
	}
}

// close signals the consumer loop to drain and exit. Returns once the
// loop has flushed remaining rows and exited, or when ctx expires.
func (b *batcher[T]) close(ctx context.Context) error {
	b.closeOnce.Do(func() {
		close(b.queue)
	})
	select {
	case <-b.done:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}
