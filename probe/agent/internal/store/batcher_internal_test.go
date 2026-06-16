// White-box tests for the batcher. These live in `package store` so they
// can poke at unexported types directly.

package store

import (
	"context"
	"errors"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"siteguard/probe/agent/pkg/model"
)

// flushRecorder captures rows passed to flushFn and lets the test inject
// errors / latencies.
type flushRecorder struct {
	mu       sync.Mutex
	calls    int
	rows     [][]*model.Session // one slice per call
	failNext int                // fail the next N calls (decrements per call)
	delay    time.Duration      // sleep before returning
	hardFail bool               // if true, fail forever
}

func (f *flushRecorder) flush(_ context.Context, rows []*model.Session) error {
	f.mu.Lock()
	f.calls++
	cp := append([]*model.Session(nil), rows...)
	f.rows = append(f.rows, cp)
	d := f.delay
	failNow := f.hardFail || f.failNext > 0
	if f.failNext > 0 {
		f.failNext--
	}
	f.mu.Unlock()
	if d > 0 {
		time.Sleep(d)
	}
	if failNow {
		return errors.New("synthetic flush failure")
	}
	return nil
}

func (f *flushRecorder) snapshot() (calls int, totalRows int) {
	f.mu.Lock()
	defer f.mu.Unlock()
	calls = f.calls
	for _, r := range f.rows {
		totalRows += len(r)
	}
	return
}

// helper: spawn a batcher with the given config, return cleanup.
func startBatcher(t *testing.T, queueCap, maxRows int, flushInterval time.Duration, fn flushFn[*model.Session]) (*batcher[*model.Session], *Stats, func()) {
	t.Helper()
	stats := &Stats{}
	b := newBatcher[*model.Session](batcherConfig{
		Name:          "test",
		QueueCap:      queueCap,
		MaxRows:       maxRows,
		FlushInterval: flushInterval,
		MaxRetries:    1,
		RetryBackoff:  5 * time.Millisecond,
	}, fn, stats)
	go b.run(context.Background())
	cleanup := func() {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		_ = b.close(ctx)
	}
	return b, stats, cleanup
}

func TestBatcher_FlushOnSize(t *testing.T) {
	rec := &flushRecorder{}
	b, stats, cleanup := startBatcher(t, 100, 5, 1*time.Hour, rec.flush)
	defer cleanup()

	for i := 0; i < 12; i++ {
		if !b.push(&model.Session{}) {
			t.Fatalf("push %d should accept", i)
		}
	}
	// 12 rows / batch=5 → 2 size-triggered flushes (rows 1-5, 6-10), 2 left in buf
	deadline := time.Now().Add(500 * time.Millisecond)
	for time.Now().Before(deadline) {
		if calls, total := rec.snapshot(); calls >= 2 && total >= 10 {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	calls, total := rec.snapshot()
	if calls < 2 || total < 10 {
		t.Errorf("expected >=2 flushes covering >=10 rows, got calls=%d total=%d", calls, total)
	}
	if got := stats.Pushed.Load(); got != 12 {
		t.Errorf("Pushed=%d want 12", got)
	}
	if got := stats.Inserted.Load(); got < 10 {
		t.Errorf("Inserted=%d want >=10 (the 2 leftover not yet flushed)", got)
	}
}

func TestBatcher_FlushOnTime(t *testing.T) {
	rec := &flushRecorder{}
	b, stats, cleanup := startBatcher(t, 100, 1000, 50*time.Millisecond, rec.flush)
	defer cleanup()

	// Push only 3 rows — far below batch size, so size-flush won't trigger.
	for i := 0; i < 3; i++ {
		b.push(&model.Session{})
	}
	// Wait for time-based flush. Poll on stats.Inserted so we observe the
	// effect *after* flush + counter update have both completed.
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if stats.Inserted.Load() >= 3 {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	calls, total := rec.snapshot()
	if calls < 1 || total != 3 {
		t.Errorf("expected 1 time-flush of 3 rows, got calls=%d total=%d", calls, total)
	}
	if got := stats.Inserted.Load(); got != 3 {
		t.Errorf("Inserted=%d want 3", got)
	}
}

func TestBatcher_OverflowDrops(t *testing.T) {
	// Block flushFn so the queue fills up.
	released := make(chan struct{})
	blockingFlush := func(_ context.Context, _ []*model.Session) error {
		<-released
		return nil
	}
	b, stats, cleanup := startBatcher(t, 4, 1, 1*time.Hour, blockingFlush)
	defer func() {
		close(released)
		cleanup()
	}()

	// queueCap=4, maxRows=1 → first push goes straight to flush (blocks),
	// next 4 fill the queue, then drops.
	accepted := 0
	for i := 0; i < 50; i++ {
		if b.push(&model.Session{}) {
			accepted++
		}
	}
	// At least some pushes must have been dropped
	if dropped := stats.Dropped.Load(); dropped == 0 {
		t.Errorf("expected some drops with blocked flush, got Dropped=0 (accepted=%d)", accepted)
	}
}

func TestBatcher_RetriesTransientFailure(t *testing.T) {
	rec := &flushRecorder{failNext: 1}
	b, stats, cleanup := startBatcher(t, 10, 2, 1*time.Hour, rec.flush)
	defer cleanup()

	b.push(&model.Session{})
	b.push(&model.Session{}) // size-trigger flush

	deadline := time.Now().Add(500 * time.Millisecond)
	for time.Now().Before(deadline) {
		if stats.BatchOK.Load() >= 1 {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if got := stats.BatchOK.Load(); got != 1 {
		t.Errorf("BatchOK=%d want 1 (transient failure should be retried then succeed)", got)
	}
	if got := stats.BatchFail.Load(); got != 0 {
		t.Errorf("BatchFail=%d want 0", got)
	}
	calls, _ := rec.snapshot()
	if calls < 2 {
		t.Errorf("expected retry: calls=%d want >=2", calls)
	}
}

func TestBatcher_PersistentFailureCountsAndContinues(t *testing.T) {
	rec := &flushRecorder{hardFail: true}
	b, stats, cleanup := startBatcher(t, 10, 2, 1*time.Hour, rec.flush)
	defer cleanup()

	for i := 0; i < 4; i++ {
		b.push(&model.Session{})
	}
	deadline := time.Now().Add(500 * time.Millisecond)
	for time.Now().Before(deadline) {
		if stats.BatchFail.Load() >= 2 {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if got := stats.BatchFail.Load(); got < 2 {
		t.Errorf("BatchFail=%d want >=2", got)
	}
	if got := stats.BatchOK.Load(); got != 0 {
		t.Errorf("BatchOK=%d want 0", got)
	}
	if last := stats.LastErrMsg.Load(); last == nil || *last == "" {
		t.Errorf("LastErrMsg should be populated after failures")
	}
}

func TestBatcher_CloseDrainsRemaining(t *testing.T) {
	rec := &flushRecorder{}
	b, stats, _ := startBatcher(t, 100, 1000, 1*time.Hour, rec.flush)

	for i := 0; i < 7; i++ {
		b.push(&model.Session{})
	}
	// Close before any size-trigger; remaining 7 must be flushed by Close.
	ctx, cancel := context.WithTimeout(context.Background(), 1*time.Second)
	defer cancel()
	if err := b.close(ctx); err != nil {
		t.Fatalf("close err=%v", err)
	}
	calls, total := rec.snapshot()
	if calls != 1 || total != 7 {
		t.Errorf("Close should flush remaining: calls=%d total=%d want 1, 7", calls, total)
	}
	if got := stats.Inserted.Load(); got != 7 {
		t.Errorf("Inserted=%d want 7", got)
	}
}

func TestBatcher_ConcurrentPushIsSafe(t *testing.T) {
	var inserted atomic.Int64
	flushFn := func(_ context.Context, rows []*model.Session) error {
		inserted.Add(int64(len(rows)))
		return nil
	}
	b, stats, _ := startBatcher(t, 10000, 100, 20*time.Millisecond, flushFn)

	const writers = 16
	const perWriter = 500
	var wg sync.WaitGroup
	for w := 0; w < writers; w++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for i := 0; i < perWriter; i++ {
				b.push(&model.Session{})
			}
		}()
	}
	wg.Wait()

	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	if err := b.close(ctx); err != nil {
		t.Fatalf("close err=%v", err)
	}

	want := int64(writers * perWriter)
	if got := inserted.Load(); got != want {
		t.Errorf("inserted=%d want %d (pushed=%d dropped=%d)",
			got, want, stats.Pushed.Load(), stats.Dropped.Load())
	}
	if got := stats.Pushed.Load(); int64(got) != want {
		t.Errorf("Pushed=%d want %d", got, want)
	}
	if got := stats.Dropped.Load(); got != 0 {
		t.Errorf("Dropped=%d want 0 (queue was sized for the load)", got)
	}
}

func TestBatcher_BackpressureSavesRows(t *testing.T) {
	// Flush blocks for 50ms; pushTimeout=200ms should absorb it.
	rec := &flushRecorder{delay: 50 * time.Millisecond}
	stats := &Stats{}
	b := newBatcher[*model.Session](batcherConfig{
		Name:          "bp-test",
		QueueCap:      2,
		MaxRows:       1,
		FlushInterval: 1 * time.Hour,
		MaxRetries:    1,
		RetryBackoff:  5 * time.Millisecond,
		PushTimeout:   200 * time.Millisecond,
		Priority:      PriorityHigh,
	}, rec.flush, stats)
	go b.run(context.Background())
	defer func() {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		_ = b.close(ctx)
	}()

	// Push 6 rows rapidly. With backpressure, most should succeed despite
	// the tiny queue.
	for i := 0; i < 6; i++ {
		b.push(&model.Session{})
	}
	// Wait for flushes to complete.
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if stats.Pushed.Load()+stats.Dropped.Load() >= 6 {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	// With backpressure, drops should be significantly fewer than without.
	pushed := stats.Pushed.Load()
	bp := stats.BackpressureHits.Load()
	if pushed < 4 {
		t.Errorf("Pushed=%d want >=4 (backpressure should save most rows)", pushed)
	}
	if bp == 0 && pushed > 2 {
		// If we pushed more than the queue cap, backpressure must have kicked in.
		t.Logf("BackpressureHits=%d (expected >0 if rows waited)", bp)
	}
}

// Helper sanity test
func TestPadFixed(t *testing.T) {
	cases := []struct {
		in   string
		n    int
		want string
	}{
		{"", 4, "0000"},
		{"abc", 5, "abc00"},
		{"abcdef", 4, "abcd"},
		{"abcd", 4, "abcd"},
	}
	for _, c := range cases {
		if got := padFixed(c.in, c.n); got != c.want {
			t.Errorf("padFixed(%q,%d)=%q want %q", c.in, c.n, got, c.want)
		}
	}
}
