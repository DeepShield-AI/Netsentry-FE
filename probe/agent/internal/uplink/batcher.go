package uplink

import (
	"context"
	"encoding/json"
	"log/slog"
	"sync"
	"sync/atomic"
	"time"
)

// tableBatcher accumulates rows for a single table and flushes them to the
// uplink Client when either maxRows is reached or the flush timer fires.
type tableBatcher struct {
	tableName string
	maxRows   int
	client    *Client

	mu   sync.Mutex
	rows []map[string]any
	done chan struct{}

	// Per-table stats (atomic for lock-free reads)
	rowsPushed   atomic.Uint64
	rowsSent     atomic.Uint64
	rowsFailed   atomic.Uint64
	flushSuccess atomic.Uint64
	flushFailed  atomic.Uint64
	bytesSent    atomic.Uint64
	lastError    atomic.Pointer[string]
	lastFlushAt  atomic.Pointer[time.Time]
}

// Batcher manages one tableBatcher per table name. It is the central
// coordinator that the TeeStore pushes rows into.
type Batcher struct {
	client   *Client
	maxRows  int
	interval time.Duration

	mu     sync.Mutex
	tables map[string]*tableBatcher
	done   chan struct{}
	closed bool
}

// NewBatcher creates a Batcher that flushes to the given Client.
func NewBatcher(client *Client, maxRows int, interval time.Duration) *Batcher {
	if maxRows <= 0 {
		maxRows = 500
	}
	if interval <= 0 {
		interval = 5 * time.Second
	}
	return &Batcher{
		client:   client,
		maxRows:  maxRows,
		interval: interval,
		tables:   make(map[string]*tableBatcher),
		done:     make(chan struct{}),
	}
}

// Push adds a row to the named table's batch. The row is a map of column→value
// as it should appear in the JSON payload to the server.
func (b *Batcher) Push(tableName string, row map[string]any) {
	if b == nil || b.closed {
		return
	}
	b.mu.Lock()
	tb, ok := b.tables[tableName]
	if !ok {
		tb = &tableBatcher{
			tableName: tableName,
			maxRows:   b.maxRows,
			client:    b.client,
			done:      make(chan struct{}),
		}
		b.tables[tableName] = tb
	}
	b.mu.Unlock()

	tb.rowsPushed.Add(1)
	tb.mu.Lock()
	tb.rows = append(tb.rows, row)
	flushNeeded := len(tb.rows) >= tb.maxRows
	tb.mu.Unlock()

	if flushNeeded {
		go tb.flush(b)
	}
}

// Run starts a periodic flush loop. Call once; stops when ctx is cancelled.
func (b *Batcher) Run(ctx context.Context) {
	ticker := time.NewTicker(b.interval)
	defer ticker.Stop()

	for {
		select {
		case <-ctx.Done():
			b.FlushAll()
			close(b.done)
			return
		case <-ticker.C:
			b.FlushAll()
		}
	}
}

// FlushAll sends all pending batches to the server.
func (b *Batcher) FlushAll() {
	b.mu.Lock()
	tables := make([]*tableBatcher, 0, len(b.tables))
	for _, tb := range b.tables {
		tables = append(tables, tb)
	}
	b.mu.Unlock()

	for _, tb := range tables {
		tb.flush(b)
	}
}

// Close stops the batcher and flushes remaining data.
func (b *Batcher) Close(ctx context.Context) error {
	b.mu.Lock()
	b.closed = true
	b.mu.Unlock()
	b.FlushAll()
	return nil
}

func (tb *tableBatcher) flush(b *Batcher) {
	tb.mu.Lock()
	if len(tb.rows) == 0 {
		tb.mu.Unlock()
		return
	}
	rows := tb.rows
	tb.rows = nil
	tb.mu.Unlock()

	// Build the payload for this single table.
	tables := map[string][]map[string]any{
		tb.tableName: rows,
	}

	ctx, cancel := context.WithTimeout(context.Background(), b.client.cfg.Timeout)
	defer cancel()

	now := time.Now()
	if err := b.client.SendProbeData(ctx, tables); err != nil {
		tb.flushFailed.Add(1)
		tb.rowsFailed.Add(uint64(len(rows)))
		errMsg := err.Error()
		tb.lastError.Store(&errMsg)
		tb.lastFlushAt.Store(&now)
		slog.Warn("uplink: flush failed",
			"table", tb.tableName, "rows", len(rows), "err", err)
	} else {
		tb.flushSuccess.Add(1)
		tb.rowsSent.Add(uint64(len(rows)))
		tb.bytesSent.Add(b.client.LastSentBytes())
		tb.lastError.Store(nil)
		tb.lastFlushAt.Store(&now)
		slog.Debug("uplink: flush ok",
			"table", tb.tableName, "rows", len(rows))
	}
}

// TableStat is the per-table upload statistics.
type TableStat struct {
	Table        string `json:"table"`
	RowsPushed   uint64 `json:"rows_pushed"`
	RowsSent     uint64 `json:"rows_sent"`
	RowsFailed   uint64 `json:"rows_failed"`
	FlushSuccess uint64 `json:"flush_success"`
	FlushFailed  uint64 `json:"flush_failed"`
	BytesSent    uint64 `json:"bytes_sent"`
	Pending      int    `json:"pending"`
	LastError    string `json:"last_error,omitempty"`
	LastFlushAt  string `json:"last_flush_at,omitempty"`
}

// TableStats returns per-table statistics for all tables.
func (b *Batcher) TableStats() []TableStat {
	b.mu.Lock()
	tables := make([]*tableBatcher, 0, len(b.tables))
	for _, tb := range b.tables {
		tables = append(tables, tb)
	}
	b.mu.Unlock()

	result := make([]TableStat, 0, len(tables))
	for _, tb := range tables {
		tb.mu.Lock()
		pending := len(tb.rows)
		tb.mu.Unlock()

		stat := TableStat{
			Table:        tb.tableName,
			RowsPushed:   tb.rowsPushed.Load(),
			RowsSent:     tb.rowsSent.Load(),
			RowsFailed:   tb.rowsFailed.Load(),
			FlushSuccess: tb.flushSuccess.Load(),
			FlushFailed:  tb.flushFailed.Load(),
			BytesSent:    tb.bytesSent.Load(),
			Pending:      pending,
		}
		if p := tb.lastError.Load(); p != nil && *p != "" {
			stat.LastError = *p
		}
		if p := tb.lastFlushAt.Load(); p != nil {
			stat.LastFlushAt = p.Format(time.RFC3339)
		}
		result = append(result, stat)
	}
	return result
}

// MarshalRow converts a Go struct to a map[string]any using JSON tags.
// This allows the TeeStore to serialize any model type uniformly.
// Complex values (maps, slices) are flattened to JSON strings so the
// server can store them in String columns without type errors.
func MarshalRow(v any) map[string]any {
	data, err := json.Marshal(v)
	if err != nil {
		return nil
	}
	var m map[string]any
	if err := json.Unmarshal(data, &m); err != nil {
		return nil
	}
	// Flatten complex values to JSON strings.
	for k, val := range m {
		switch val.(type) {
		case map[string]any, []any:
			b, _ := json.Marshal(val)
			m[k] = string(b)
		}
	}
	return m
}
