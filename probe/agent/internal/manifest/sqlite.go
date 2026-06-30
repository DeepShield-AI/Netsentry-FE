// SQLite-backed manifest for persistent segment registration.
//
// This file adds SQLite storage to the manifest package. The Manifest struct
// gains an optional *sql.DB handle; when present, all operations (Register,
// Remove, SegmentsInRange, All, Count, Save) use SQLite instead of the JSON
// file. The JSON file remains as a fallback when SQLite is unavailable.

package manifest

import (
	"database/sql"
	"encoding/binary"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"

	_ "github.com/mattn/go-sqlite3"
)

const schemaSQL = `
CREATE TABLE IF NOT EXISTS segments (
    id            INTEGER PRIMARY KEY AUTOINCREMENT,
    worker_id     INTEGER NOT NULL,
    ts_start_ns   INTEGER NOT NULL,
    ts_end_ns     INTEGER NOT NULL,
    path          TEXT NOT NULL UNIQUE,
    name          TEXT NOT NULL,
    bytes         INTEGER NOT NULL,
    packets       INTEGER NOT NULL,
    sealed_at     INTEGER NOT NULL,
    compressed    INTEGER NOT NULL DEFAULT 0,
    idx_bytes     INTEGER NOT NULL DEFAULT 0,
    unique_flows  INTEGER NOT NULL DEFAULT 0,
    flowfeat_done INTEGER NOT NULL DEFAULT 0,
    zeek_done     INTEGER NOT NULL DEFAULT 0
);

CREATE INDEX IF NOT EXISTS idx_segments_time ON segments(ts_start_ns, ts_end_ns);
CREATE INDEX IF NOT EXISTS idx_segments_sealed ON segments(sealed_at);
CREATE INDEX IF NOT EXISTS idx_segments_pending_flowfeat ON segments(flowfeat_done) WHERE flowfeat_done = 0;
CREATE INDEX IF NOT EXISTS idx_segments_pending_zeek ON segments(zeek_done) WHERE zeek_done = 0;
`

// SQLiteManifest is a SQLite-backed manifest that implements the same operations
// as the JSON-backed Manifest but with persistent, queryable storage.
type SQLiteManifest struct {
	mu sync.Mutex
	db *sql.DB
	// In-memory cache for fast lookups (kept in sync with SQLite).
	segments map[string]*Segment
	nextID   uint32
	dir      string
}

// NewSQLite creates or opens a SQLite manifest database in the given directory.
func NewSQLite(pcapDir string) (*SQLiteManifest, error) {
	if err := os.MkdirAll(pcapDir, 0755); err != nil {
		return nil, fmt.Errorf("mkdir pcap dir: %w", err)
	}
	dbPath := filepath.Join(pcapDir, "manifest.db")
	db, err := sql.Open("sqlite3", dbPath+"?_journal_mode=WAL&_busy_timeout=5000")
	if err != nil {
		return nil, fmt.Errorf("open manifest.db: %w", err)
	}
	db.SetMaxOpenConns(1) // SQLite single-writer

	if _, err := db.Exec(schemaSQL); err != nil {
		db.Close()
		return nil, fmt.Errorf("create schema: %w", err)
	}

	m := &SQLiteManifest{
		db:       db,
		segments: make(map[string]*Segment),
		nextID:   1,
		dir:      pcapDir,
	}

	if err := m.loadFromDB(); err != nil {
		db.Close()
		return nil, fmt.Errorf("load from db: %w", err)
	}

	return m, nil
}

// Close closes the underlying database connection.
func (m *SQLiteManifest) Close() error {
	return m.db.Close()
}

func (m *SQLiteManifest) loadFromDB() error {
	rows, err := m.db.Query(`
		SELECT id, worker_id, ts_start_ns, ts_end_ns, path, name, bytes, packets,
		       sealed_at, compressed, idx_bytes, unique_flows, flowfeat_done, zeek_done
		FROM segments ORDER BY id
	`)
	if err != nil {
		return err
	}
	defer rows.Close()

	for rows.Next() {
		var s Segment
		var compressed, idxBytes, uniqueFlows, flowfeatDone, zeekDone int
		err := rows.Scan(
			&s.ID, &s.WorkerID, &s.TsStart, &s.TsEnd, &s.Path, &s.Name,
			&s.Bytes, &s.Packets, &s.SealedAt,
			&compressed, &idxBytes, &uniqueFlows, &flowfeatDone, &zeekDone,
		)
		if err != nil {
			return err
		}
		s.Compressed = compressed
		s.IdxBytes = idxBytes
		s.UniqueFlows = uniqueFlows
		s.FlowfeatDone = flowfeatDone
		s.ZeekDone = zeekDone
		m.segments[s.Name] = &s
		if s.ID >= m.nextID {
			m.nextID = s.ID + 1
		}
	}
	return rows.Err()
}

// Register adds a sealed segment to the manifest. Returns true if newly registered.
func (m *SQLiteManifest) Register(fullPath string) (bool, error) {
	name := filepath.Base(fullPath)

	m.mu.Lock()
	defer m.mu.Unlock()

	if _, exists := m.segments[name]; exists {
		return false, nil
	}

	if strings.HasSuffix(name, ".active") || !strings.HasSuffix(name, ".pcap") {
		return false, nil
	}

	// Read .idx for time range and packet count.
	idxPath := fullPath + ".idx"
	tsStart, tsEnd, packets, idxBytes, uniqueFlows := readIdxStats(idxPath)

	info, err := os.Stat(fullPath)
	if err != nil {
		return false, err
	}

	seg := &Segment{
		Name:        name,
		Path:        fullPath,
		WorkerID:    parseWorkerID(name),
		TsStart:     tsStart,
		TsEnd:       tsEnd,
		Bytes:       info.Size(),
		Packets:     packets,
		SealedAt:    info.ModTime().Unix(),
		IdxBytes:    idxBytes,
		UniqueFlows: uniqueFlows,
	}

	// Insert into SQLite.
	_, err = m.db.Exec(`
		INSERT INTO segments (worker_id, ts_start_ns, ts_end_ns, path, name, bytes, packets,
		                      sealed_at, compressed, idx_bytes, unique_flows, flowfeat_done, zeek_done)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, 0, ?, ?, 0, 0)
	`,
		seg.WorkerID, seg.TsStart, seg.TsEnd, seg.Path, seg.Name,
		seg.Bytes, seg.Packets, seg.SealedAt, seg.IdxBytes, seg.UniqueFlows,
	)
	if err != nil {
		return false, fmt.Errorf("insert segment: %w", err)
	}

	// Get the autoincrement ID.
	var id uint32
	if err := m.db.QueryRow("SELECT last_insert_rowid()").Scan(&id); err != nil {
		return false, err
	}
	seg.ID = id
	m.segments[name] = seg
	if id >= m.nextID {
		m.nextID = id + 1
	}

	return true, nil
}

// SegmentsInRange returns segments overlapping [sinceNs, untilNs].
func (m *SQLiteManifest) SegmentsInRange(sinceNs, untilNs int64) []*Segment {
	m.mu.Lock()
	defer m.mu.Unlock()

	var result []*Segment
	for _, seg := range m.segments {
		if untilNs > 0 && seg.TsStart >= untilNs {
			continue
		}
		if sinceNs > 0 && seg.TsEnd <= sinceNs {
			continue
		}
		result = append(result, seg)
	}
	sort.Slice(result, func(i, j int) bool {
		return result[i].TsStart < result[j].TsStart
	})
	return result
}

// All returns all registered segments sorted by TsStart.
func (m *SQLiteManifest) All() []*Segment {
	m.mu.Lock()
	defer m.mu.Unlock()
	result := make([]*Segment, 0, len(m.segments))
	for _, seg := range m.segments {
		result = append(result, seg)
	}
	sort.Slice(result, func(i, j int) bool {
		return result[i].TsStart < result[j].TsStart
	})
	return result
}

// Count returns the number of registered segments.
func (m *SQLiteManifest) Count() int {
	m.mu.Lock()
	defer m.mu.Unlock()
	return len(m.segments)
}

// Remove deletes a segment from the manifest.
func (m *SQLiteManifest) Remove(name string) {
	m.mu.Lock()
	defer m.mu.Unlock()

	seg, ok := m.segments[name]
	if !ok {
		return
	}

	_, err := m.db.Exec("DELETE FROM segments WHERE id = ?", seg.ID)
	if err != nil {
		// Log but don't block removal from cache.
		_ = err
	}
	delete(m.segments, name)
}

// Save is a no-op for SQLite (writes are immediate). Provided for interface
// compatibility with the JSON-backed Manifest.
func (m *SQLiteManifest) Save() error {
	return nil
}

// MarkFlowfeatDone marks a segment as having been processed by flowfeat.
func (m *SQLiteManifest) MarkFlowfeatDone(segmentID uint32) error {
	_, err := m.db.Exec("UPDATE segments SET flowfeat_done = 1 WHERE id = ?", segmentID)
	return err
}

// MarkZeekDone marks a segment as having been processed by Zeek.
func (m *SQLiteManifest) MarkZeekDone(segmentID uint32) error {
	_, err := m.db.Exec("UPDATE segments SET zeek_done = 1 WHERE id = ?", segmentID)
	return err
}

// PendingFlowfeat returns segments that haven't been processed by flowfeat yet.
func (m *SQLiteManifest) PendingFlowfeat(limit int) []*Segment {
	m.mu.Lock()
	defer m.mu.Unlock()

	var result []*Segment
	for _, seg := range m.segments {
		if seg.FlowfeatDone == 0 {
			result = append(result, seg)
			if len(result) >= limit {
				break
			}
		}
	}
	sort.Slice(result, func(i, j int) bool {
		return result[i].TsStart < result[j].TsStart
	})
	return result
}

// PendingZeek returns segments that haven't been processed by Zeek yet.
func (m *SQLiteManifest) PendingZeek(limit int) []*Segment {
	m.mu.Lock()
	defer m.mu.Unlock()

	var result []*Segment
	for _, seg := range m.segments {
		if seg.ZeekDone == 0 {
			result = append(result, seg)
			if len(result) >= limit {
				break
			}
		}
	}
	sort.Slice(result, func(i, j int) bool {
		return result[i].TsStart < result[j].TsStart
	})
	return result
}

// readIdxStats reads the .idx sidecar and returns time range, packet count,
// idx file size, and unique flow count.
func readIdxStats(idxPath string) (tsStart, tsEnd int64, packets uint64, idxBytes int, uniqueFlows int) {
	data, err := os.ReadFile(idxPath)
	if err != nil {
		tsStart, tsEnd = deriveTimeFromName(filepath.Base(strings.TrimSuffix(idxPath, ".idx")))
		return
	}

	idxBytes = len(data)
	n := len(data) / idxRecordLen
	if n == 0 {
		tsStart, tsEnd = deriveTimeFromName(filepath.Base(strings.TrimSuffix(idxPath, ".idx")))
		return
	}

	packets = uint64(n)
	tsStart = int64(binary.LittleEndian.Uint64(data[16:24]))
	lastOff := (n - 1) * idxRecordLen
	tsEnd = int64(binary.LittleEndian.Uint64(data[lastOff+16 : lastOff+24]))

	// Count unique flow hashes (approximate — uses a map).
	seen := make(map[uint64]struct{}, n)
	for i := 0; i < n; i++ {
		off := i * idxRecordLen
		h := binary.LittleEndian.Uint64(data[off : off+8])
		seen[h] = struct{}{}
	}
	uniqueFlows = len(seen)

	return
}
