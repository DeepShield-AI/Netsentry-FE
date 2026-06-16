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
	// PriorityHigh — alerts, dns_sessions: large queue, never drop if possible.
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
	pushTimeout   time.Duration
	priority      Priority
	flush         flushFn[T]
	stats         *Stats // shared with the parent Store
	localDropped  atomic.Uint64 // per-table drop counter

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
	return &batcher[T]{
		name:          cfg.Name,
		queue:         make(chan T, cfg.QueueCap),
		maxRows:       cfg.MaxRows,
		flushInterval: cfg.FlushInterval,
		maxRetries:    cfg.MaxRetries,
		retryBackoff:  cfg.RetryBackoff,
		pushTimeout:   cfg.PushTimeout,
		priority:      cfg.Priority,
		flush:         fn,
		stats:         stats,
		done:          make(chan struct{}),
	}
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
	if b.pushTimeout > 0 {
		timer := time.NewTimer(b.pushTimeout)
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
func (b *batcher[T]) flushWithRetry(parentCtx context.Context, rows []T) {
	delay := b.retryBackoff
	for attempt := 0; attempt <= b.maxRetries; attempt++ {
		ctx, cancel := context.WithTimeout(parentCtx, 5*time.Second)
		err := b.flush(ctx, rows)
		cancel()
		if err == nil {
			b.stats.BatchOK.Add(1)
			b.stats.Inserted.Add(uint64(len(rows)))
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
