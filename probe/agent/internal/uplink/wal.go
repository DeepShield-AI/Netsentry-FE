package uplink

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

// WALEntry represents a single batch persisted to disk for later retry.
type WALEntry struct {
	ID         string           `json:"id"`
	Table      string           `json:"table"`
	Rows       []map[string]any `json:"rows"`
	CreatedAt  time.Time        `json:"created_at"`
	RetryCount int              `json:"retry_count"`
	NextRetry  time.Time        `json:"next_retry"`
}

// WAL provides disk-backed persistence for failed upload batches.
// Each batch is stored as a JSON file in the WAL directory. On successful
// upload, the file is removed. On startup, surviving files are replayed.
type WAL struct {
	dir string
	mu  sync.Mutex
	seq atomic.Uint64
	// count is an O(1) live counter of on-disk WAL entries. It is seeded
	// once at construction and maintained incrementally on Write/Delete/
	// Purge. This avoids the pathological cost of Count() rescanning and
	// JSON-parsing the entire WAL directory on every Batcher.Push() — that
	// scan, under the global mutex, serialized all pump goroutines and was
	// the #1 cause of IPC ring backpressure.
	count atomic.Int64
}

// NewWAL creates a WAL rooted at dir. The directory is created if needed.
func NewWAL(dir string) (*WAL, error) {
	if dir == "" {
		dir = "/var/lib/netsentry/wal"
	}
	if err := os.MkdirAll(dir, 0755); err != nil {
		return nil, fmt.Errorf("wal: mkdir %s: %w", dir, err)
	}
	w := &WAL{dir: dir}
	// Seed sequence from existing files to avoid collisions on replay.
	entries, _ := w.listAll()
	maxSeq := uint64(0)
	for _, e := range entries {
		var seq uint64
		fmt.Sscanf(e.ID, "%d", &seq)
		if seq > maxSeq {
			maxSeq = seq
		}
	}
	w.seq.Store(maxSeq)
	w.count.Store(int64(len(entries)))
	return w, nil
}

// Write persists a batch to disk and returns the entry.
func (w *WAL) Write(table string, rows []map[string]any) (*WALEntry, error) {
	w.mu.Lock()
	defer w.mu.Unlock()

	id := fmt.Sprintf("%016d", w.seq.Add(1))
	now := time.Now()
	entry := &WALEntry{
		ID:        id,
		Table:     table,
		Rows:      rows,
		CreatedAt: now,
		NextRetry: now, // immediately ready
	}
	data, err := json.Marshal(entry)
	if err != nil {
		return nil, fmt.Errorf("wal: marshal: %w", err)
	}
	path := w.path(id)
	if err := os.WriteFile(path, data, 0644); err != nil {
		return nil, fmt.Errorf("wal: write %s: %w", path, err)
	}
	w.count.Add(1)
	return entry, nil
}

// Delete removes a WAL entry after successful upload.
func (w *WAL) Delete(id string) error {
	w.mu.Lock()
	defer w.mu.Unlock()
	path := w.path(id)
	if err := os.Remove(path); err != nil {
		if os.IsNotExist(err) {
			return nil // already gone; count unchanged
		}
		return fmt.Errorf("wal: delete %s: %w", path, err)
	}
	if w.count.Add(-1) < 0 {
		w.count.Store(0)
	}
	return nil
}

// UpdateRetry increments the retry count and sets the next retry time.
func (w *WAL) UpdateRetry(entry *WALEntry, backoff time.Duration) error {
	w.mu.Lock()
	defer w.mu.Unlock()

	entry.RetryCount++
	entry.NextRetry = time.Now().Add(backoff)

	data, err := json.Marshal(entry)
	if err != nil {
		return fmt.Errorf("wal: marshal: %w", err)
	}
	return os.WriteFile(w.path(entry.ID), data, 0644)
}

// ListReady returns entries whose NextRetry time has passed, sorted oldest-first.
func (w *WAL) ListReady() ([]*WALEntry, error) {
	w.mu.Lock()
	defer w.mu.Unlock()

	entries, err := w.listAll()
	if err != nil {
		return nil, err
	}
	now := time.Now()
	ready := make([]*WALEntry, 0, len(entries))
	for _, e := range entries {
		if !e.NextRetry.After(now) {
			ready = append(ready, e)
		}
	}
	sort.Slice(ready, func(i, j int) bool {
		return ready[i].CreatedAt.Before(ready[j].CreatedAt)
	})
	return ready, nil
}

// ListAll returns all WAL entries regardless of retry timing.
func (w *WAL) ListAll() ([]*WALEntry, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.listAll()
}

// Count returns the number of pending WAL entries. O(1) and lock-free —
// it reads an atomic counter maintained by Write/Delete/Purge rather than
// rescanning the directory. This is called on every Batcher.Push(), so it
// must be cheap.
func (w *WAL) Count() int {
	if n := w.count.Load(); n > 0 {
		return int(n)
	}
	return 0
}

// Size returns the total bytes used by the WAL directory.
func (w *WAL) Size() int64 {
	w.mu.Lock()
	defer w.mu.Unlock()
	var total int64
	_ = filepath.WalkDir(w.dir, func(_ string, d os.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return nil
		}
		info, _ := d.Info()
		if info != nil {
			total += info.Size()
		}
		return nil
	})
	return total
}

// Purge removes all WAL entries (used on disconnect or catastrophic failure).
func (w *WAL) Purge() error {
	w.mu.Lock()
	defer w.mu.Unlock()
	entries, err := w.listAll()
	if err != nil {
		return err
	}
	for _, e := range entries {
		_ = os.Remove(w.path(e.ID))
	}
	w.count.Store(0)
	return nil
}

// ── internal helpers ──────────────────────────────────────────────

func (w *WAL) path(id string) string {
	return filepath.Join(w.dir, id+".json")
}

func (w *WAL) listAll() ([]*WALEntry, error) {
	files, err := os.ReadDir(w.dir)
	if err != nil {
		return nil, err
	}
	entries := make([]*WALEntry, 0, len(files))
	for _, f := range files {
		if f.IsDir() || !strings.HasSuffix(f.Name(), ".json") {
			continue
		}
		data, err := os.ReadFile(filepath.Join(w.dir, f.Name()))
		if err != nil {
			continue
		}
		var entry WALEntry
		if err := json.Unmarshal(data, &entry); err != nil {
			continue
		}
		entries = append(entries, &entry)
	}
	return entries, nil
}
