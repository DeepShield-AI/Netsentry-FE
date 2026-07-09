package uplink

import (
	"context"
	"encoding/json"
	"log/slog"
	"math"
	"strconv"
	"strings"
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
	rowsRetried  atomic.Uint64
	rowsDropped  atomic.Uint64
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

	// WAL for durable retry on flush failure
	wal *WAL

	// Backpressure limits
	maxPendingRows int // total in-memory rows across all tables before dropping
	maxWALEntries  int // max WAL files before dropping new rows

	// Global stats
	rowsDropped atomic.Uint64

	// Registration gate: WAL replay waits until the heartbeat registers
	// and obtains an agent_id from the server.
	registered chan struct{}

	mu     sync.Mutex
	tables map[string]*tableBatcher
	done   chan struct{}
	closed bool
}

// NewBatcher creates a Batcher that flushes to the given Client.
func NewBatcher(client *Client, maxRows int, interval time.Duration, walDir string) *Batcher {
	if maxRows <= 0 {
		maxRows = 500
	}
	if interval <= 0 {
		interval = 5 * time.Second
	}
	b := &Batcher{
		client:         client,
		maxRows:        maxRows,
		interval:       interval,
		maxPendingRows: 50000,
		maxWALEntries:  1000,
		registered:     make(chan struct{}),
		tables:         make(map[string]*tableBatcher),
		done:           make(chan struct{}),
	}
	if walDir != "" {
		wal, err := NewWAL(walDir)
		if err != nil {
			slog.Warn("uplink: WAL init failed, retry will be in-memory only", "dir", walDir, "err", err)
		} else {
			b.wal = wal
			slog.Info("uplink: WAL enabled", "dir", walDir)
		}
	}
	return b
}

// Push adds a row to the named table's batch. The row is a map of column→value
// as it should appear in the JSON payload to the server.
func (b *Batcher) Push(tableName string, row map[string]any) {
	if b == nil || b.closed {
		return
	}

	// Backpressure: total pending rows across all tables
	if b.totalPending() >= b.maxPendingRows {
		b.rowsDropped.Add(1)
		b.mu.Lock()
		tb, ok := b.tables[tableName]
		b.mu.Unlock()
		if ok {
			tb.rowsDropped.Add(1)
		}
		return
	}

	// Backpressure: WAL entries limit
	if b.wal != nil && b.wal.Count() >= b.maxWALEntries {
		b.rowsDropped.Add(1)
		b.mu.Lock()
		tb, ok := b.tables[tableName]
		b.mu.Unlock()
		if ok {
			tb.rowsDropped.Add(1)
		}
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

// NotifyRegistered signals the batcher that the agent has successfully
// registered and obtained an agent_id. WAL replay will begin after this.
func (b *Batcher) NotifyRegistered() {
	select {
	case <-b.registered:
		// already closed
	default:
		close(b.registered)
	}
}

// Run starts a periodic flush loop. Call once; stops when ctx is cancelled.
func (b *Batcher) Run(ctx context.Context) {
	// Wait for registration before replaying WAL so that agent_id is set.
	// Cap the wait at 60s so the flush loop starts regardless.
	regTimer := time.NewTimer(60 * time.Second)
	defer regTimer.Stop()
	select {
	case <-b.registered:
		b.replayWAL()
	case <-regTimer.C:
		slog.Warn("uplink: batcher starting without registration (WAL replay skipped)")
	case <-ctx.Done():
		close(b.done)
		return
	}

	ticker := time.NewTicker(b.interval)
	defer ticker.Stop()

	for {
		select {
		case <-ctx.Done():
			b.FlushAll()
			b.flushWAL()
			close(b.done)
			return
		case <-ticker.C:
			b.FlushAll()
			b.flushWAL()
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
	b.flushWAL()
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

	b.sendRows(tb.tableName, rows, tb, 0)
}

// sendRows uploads a batch of rows. On failure, it writes to WAL (if enabled)
// for later retry. retryCount is the number of previous failures for this batch.
func (b *Batcher) sendRows(table string, rows []map[string]any, tb *tableBatcher, retryCount int) {
	// Don't attempt send or create WAL entries without a valid agent_id.
	if b.client.cfg.AgentID == 0 {
		if tb != nil {
			tb.rowsDropped.Add(uint64(len(rows)))
		}
		return
	}

	tables := map[string][]map[string]any{
		table: rows,
	}

	ctx, cancel := context.WithTimeout(context.Background(), b.client.cfg.Timeout)
	defer cancel()

	now := time.Now()
	if err := b.client.SendProbeData(ctx, tables); err != nil {
		if tb != nil {
			tb.flushFailed.Add(1)
			tb.rowsFailed.Add(uint64(len(rows)))
			errMsg := err.Error()
			tb.lastError.Store(&errMsg)
			tb.lastFlushAt.Store(&now)
		}

		if b.wal != nil {
			entry, walErr := b.wal.Write(table, rows)
			if walErr != nil {
				slog.Error("uplink: WAL write failed, data lost",
					"table", table, "rows", len(rows), "err", walErr)
			} else {
				backoff := retryBackoff(retryCount)
				entry.RetryCount = retryCount
				_ = b.wal.UpdateRetry(entry, backoff)
				slog.Warn("uplink: flush failed, batch persisted to WAL",
					"table", table, "rows", len(rows),
					"retry_count", retryCount, "next_retry_in", backoff, "err", err)
			}
		} else {
			slog.Warn("uplink: flush failed, no WAL, data lost",
				"table", table, "rows", len(rows), "err", err)
		}
	} else {
		if tb != nil {
			tb.flushSuccess.Add(1)
			tb.rowsSent.Add(uint64(len(rows)))
			tb.bytesSent.Add(b.client.LastSentBytes())
			tb.lastError.Store(nil)
			tb.lastFlushAt.Store(&now)
		}
		slog.Debug("uplink: flush ok",
			"table", table, "rows", len(rows))
	}
}

// retryBackoff computes exponential backoff: 2s, 4s, 8s, 16s, 30s, 30s, ...
func retryBackoff(retryCount int) time.Duration {
	if retryCount <= 0 {
		return 2 * time.Second
	}
	backoff := time.Duration(math.Pow(2, float64(retryCount+1))) * time.Second
	if backoff > 30*time.Second {
		return 30 * time.Second
	}
	return backoff
}

// flushWAL retries all WAL entries that are ready (NextRetry <= now).
func (b *Batcher) flushWAL() {
	if b.wal == nil {
		return
	}
	// Don't waste CPU/network on retries if we have no valid agent_id.
	if b.client.cfg.AgentID == 0 {
		return
	}
	entries, err := b.wal.ListReady()
	if err != nil {
		slog.Warn("uplink: WAL list failed", "err", err)
		return
	}
	for _, entry := range entries {
		b.retryWALEntry(entry)
	}
}

// replayWAL loads all WAL entries from disk and retries them immediately.
func (b *Batcher) replayWAL() {
	if b.wal == nil {
		return
	}
	entries, err := b.wal.ListAll()
	if err != nil {
		slog.Warn("uplink: WAL replay list failed", "err", err)
		return
	}
	if len(entries) > 0 {
		slog.Info("uplink: replaying WAL entries", "count", len(entries))
	}
	for _, entry := range entries {
		b.retryWALEntry(entry)
	}
}

// retryWALEntry attempts to resend a single WAL entry. On success, the WAL
// file is deleted. On failure, the retry count is incremented and the
// next retry time is updated with exponential backoff.
func (b *Batcher) retryWALEntry(entry *WALEntry) {
	b.mu.Lock()
	tb := b.tables[entry.Table]
	b.mu.Unlock()

	if tb != nil {
		tb.rowsRetried.Add(uint64(len(entry.Rows)))
	}

	tables := map[string][]map[string]any{
		entry.Table: entry.Rows,
	}
	ctx, cancel := context.WithTimeout(context.Background(), b.client.cfg.Timeout)
	defer cancel()

	if err := b.client.SendProbeData(ctx, tables); err != nil {
		backoff := retryBackoff(entry.RetryCount)
		_ = b.wal.UpdateRetry(entry, backoff)
		if tb != nil {
			errMsg := err.Error()
			tb.lastError.Store(&errMsg)
		}
		slog.Warn("uplink: WAL retry failed",
			"table", entry.Table, "rows", len(entry.Rows),
			"retry_count", entry.RetryCount, "next_retry_in", backoff, "err", err)
	} else {
		_ = b.wal.Delete(entry.ID)
		if tb != nil {
			tb.flushSuccess.Add(1)
			tb.rowsSent.Add(uint64(len(entry.Rows)))
			tb.bytesSent.Add(b.client.LastSentBytes())
			tb.lastError.Store(nil)
		}
		slog.Info("uplink: WAL retry succeeded",
			"table", entry.Table, "rows", len(entry.Rows),
			"retry_count", entry.RetryCount)
	}
}

// totalPending returns the total number of in-memory rows across all tables.
func (b *Batcher) totalPending() int {
	b.mu.Lock()
	defer b.mu.Unlock()
	total := 0
	for _, tb := range b.tables {
		tb.mu.Lock()
		total += len(tb.rows)
		tb.mu.Unlock()
	}
	return total
}

// TableStat is the per-table upload statistics.
type TableStat struct {
	Table        string `json:"table"`
	RowsPushed   uint64 `json:"rows_pushed"`
	RowsSent     uint64 `json:"rows_sent"`
	RowsFailed   uint64 `json:"rows_failed"`
	RowsRetried  uint64 `json:"rows_retried"`
	RowsDropped  uint64 `json:"rows_dropped"`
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
			RowsRetried:  tb.rowsRetried.Load(),
			RowsDropped:  tb.rowsDropped.Load(),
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

// uplinkStripFields lists NetSentry-specific numeric fields whose column
// types (UInt8, UInt16, UInt64, Float32) are incompatible with the
// deepshield-server's JSON decoder output (float64). The server only handles
// type conversion for well-known fields (src_port, dst_port, process_pid,
// etc.); unknown numeric fields are inserted as raw float64, which the
// ClickHouse-go driver rejects for narrow types.
//
// Stripping these from the uplink row means they use DEFAULT values on the
// server side. The local ClickHouse retains full data.
var uplinkStripFields = map[string]bool{
	"id":            true, // local auto-increment, not needed on server
	"flow_hash":     true,
	"icmp_type":     true,
	"icmp_code":     true,
	"icmp_seq":      true,
	"status_code":   true,
	"latency_ms":    true,
	"payload_size":  true,
	"request_size":  true,
	"response_size": true,
	// "response_ips" removed — server needs Array(String), handled in MarshalRow
	"server_port":  true,
	"client_port":  true,
	"rcode":        true,
	"txid":         true,
	"ndpi_risk":    true,
	"ndpi_final":   true,
	"rule_id":      true,
	"packet_count": true,
	"bytes_count":  true,
	"duration_ms":  true,
}

// MarshalRow converts a Go struct to a map[string]any using JSON tags.
// This allows the TeeStore to serialize any model type uniformly.
//
// Key conversions for deepshield-server ClickHouse compatibility:
//   - json.Number → int64 (preferred) or float64 (preserves uint64 precision)
//   - RFC3339 timestamps → "2006-01-02 15:04:05.999" (ClickHouse DateTime format)
//   - Complex values (maps, slices) → JSON strings
//   - Array of strings (response_ips) → []string for Array(String) columns
//   - NetSentry-specific numeric fields → stripped (server uses DEFAULT)
func MarshalRow(v any) map[string]any {
	data, err := json.Marshal(v)
	if err != nil {
		return nil
	}
	dec := json.NewDecoder(strings.NewReader(string(data)))
	dec.UseNumber() // preserve integer precision (no float64 lossy conversion)
	var m map[string]any
	if err := dec.Decode(&m); err != nil {
		return nil
	}
	// Ensure Array(String) fields are never nil (server ClickHouse rejects nil → Array).
	for _, arrField := range []string{"response_ips"} {
		v, ok := m[arrField]
		if !ok || v == nil {
			m[arrField] = []string{}
		}
	}
	for k, val := range m {
		// Strip fields the server can't handle
		if uplinkStripFields[k] {
			delete(m, k)
			continue
		}
		switch v := val.(type) {
		case map[string]any:
			b, _ := json.Marshal(val)
			m[k] = string(b)
		case []any:
			// Array(String) columns: convert []any → []string for ClickHouse driver.
			if k == "response_ips" {
				ss := make([]string, 0, len(v))
				for _, elem := range v {
					if s, ok := elem.(string); ok {
						ss = append(ss, s)
					}
				}
				m[k] = ss
			} else {
				b, _ := json.Marshal(val)
				m[k] = string(b)
			}
		case json.Number:
			// Prefer int64; for large unsigned values (flow_hash etc.) use
			// uint64; fall back to float64 only for true decimals.
			if i, err := v.Int64(); err == nil {
				m[k] = i
			} else if u, err := strconv.ParseUint(v.String(), 10, 64); err == nil {
				m[k] = u
			} else if f, err := v.Float64(); err == nil {
				m[k] = f
			}
		case string:
			// Convert RFC3339 timestamps to ClickHouse DateTime format.
			if t, err := time.Parse(time.RFC3339Nano, v); err == nil {
				m[k] = t.UTC().Format("2006-01-02 15:04:05.999")
			}
		}
	}
	return m
}
