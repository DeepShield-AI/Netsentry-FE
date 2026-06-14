// Black-box tests for the cache.Ring type. Verifies:
//   - capacity rounding to power of 2
//   - push when not full preserves order
//   - push when full overwrites oldest (LRU semantics)
//   - SnapshotLast returns most recent N
//   - concurrent push safety

package cache_test

import (
	"sync"
	"testing"

	"siteguard/probe/agent/internal/cache"
)

func TestRing_CapacityRounding(t *testing.T) {
	cases := []struct {
		want, given int
	}{
		{16, 1}, {16, 16}, {32, 17}, {32, 32}, {64, 33}, {1024, 1000},
	}
	for _, c := range cases {
		r := cache.New[int](c.given)
		if r.Cap() != c.want {
			t.Errorf("New(%d).Cap()=%d, want %d", c.given, r.Cap(), c.want)
		}
	}
}

func TestRing_PushBelowCapacity(t *testing.T) {
	r := cache.New[int](16)
	for i := 1; i <= 10; i++ {
		v := i
		r.Push(&v)
	}
	if r.Len() != 10 {
		t.Errorf("Len=%d, want 10", r.Len())
	}
	snap := r.Snapshot()
	if len(snap) != 10 {
		t.Fatalf("Snapshot len=%d, want 10", len(snap))
	}
	for i, p := range snap {
		if *p != i+1 {
			t.Errorf("snap[%d]=%d, want %d", i, *p, i+1)
		}
	}
}

func TestRing_OverwriteOldestWhenFull(t *testing.T) {
	r := cache.New[int](16) // cap=16
	for i := 1; i <= 20; i++ {
		v := i
		r.Push(&v)
	}
	if r.Len() != 16 {
		t.Errorf("Len=%d, want 16", r.Len())
	}
	snap := r.Snapshot()
	if len(snap) != 16 {
		t.Fatalf("Snapshot len=%d, want 16", len(snap))
	}
	// Should contain values 5..20 (oldest 1..4 overwritten)
	for i, p := range snap {
		want := i + 5
		if *p != want {
			t.Errorf("snap[%d]=%d, want %d", i, *p, want)
		}
	}
}

func TestRing_SnapshotLast(t *testing.T) {
	r := cache.New[int](32)
	for i := 1; i <= 20; i++ {
		v := i
		r.Push(&v)
	}
	last5 := r.SnapshotLast(5)
	if len(last5) != 5 {
		t.Fatalf("SnapshotLast(5) len=%d", len(last5))
	}
	for i, p := range last5 {
		if *p != 16+i {
			t.Errorf("last5[%d]=%d, want %d", i, *p, 16+i)
		}
	}

	// n > Len → return all
	all := r.SnapshotLast(1000)
	if len(all) != 20 {
		t.Errorf("SnapshotLast(1000) len=%d, want 20", len(all))
	}
}

func TestRing_Clear(t *testing.T) {
	r := cache.New[int](16)
	for i := 1; i <= 10; i++ {
		v := i
		r.Push(&v)
	}
	r.Clear()
	if r.Len() != 0 {
		t.Errorf("after Clear: Len=%d", r.Len())
	}
	if snap := r.Snapshot(); snap != nil {
		t.Errorf("after Clear: Snapshot=%v, want nil", snap)
	}
}

func TestRing_ConcurrentPush(t *testing.T) {
	r := cache.New[int](1024)
	var wg sync.WaitGroup
	const writers = 8
	const each = 1000

	for w := 0; w < writers; w++ {
		wg.Add(1)
		go func(base int) {
			defer wg.Done()
			for i := 0; i < each; i++ {
				v := base*each + i
				r.Push(&v)
			}
		}(w)
	}
	wg.Wait()

	// 8000 pushed into cap=1024 → Len should be exactly cap
	if r.Len() != r.Cap() {
		t.Errorf("Len=%d, want %d (full)", r.Len(), r.Cap())
	}
	// All entries should be valid (non-nil) — race detector is the real test
	snap := r.Snapshot()
	if len(snap) == 0 {
		t.Error("Snapshot empty after concurrent pushes")
	}
}

func TestRing_EmptySnapshot(t *testing.T) {
	r := cache.New[int](16)
	if r.Len() != 0 {
		t.Errorf("Len=%d on fresh ring, want 0", r.Len())
	}
	if r.Snapshot() != nil {
		t.Errorf("Snapshot of empty ring should be nil")
	}
}
