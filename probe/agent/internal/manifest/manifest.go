// Package manifest manages the PCAP segment registry.
//
// The capture sidecar writes rotating PCAP segments; the agent tracks their
// metadata (time range, size, packet count) so queries can prune irrelevant
// segments without scanning every .idx file.
//
// Storage: in-memory map backed by a JSON file (manifest.json) in the PCAP
// directory. The manifest is loaded at startup and periodically synced when
// new segments are discovered.
package manifest

import (
	"encoding/binary"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"
)

// idxRecordLen matches the 32-byte fixed record written by capture (pcap.rs).
const idxRecordLen = 32

// Segment holds metadata for one sealed PCAP segment file.
type Segment struct {
	ID           uint32 `json:"id"`            // monotonically increasing within this probe
	Name         string `json:"name"`          // filename (no directory)
	Path         string `json:"path"`          // full path
	WorkerID     int    `json:"worker_id"`     // capture worker that wrote it
	TsStart      int64  `json:"ts_start"`      // first packet timestamp (unix nanoseconds)
	TsEnd        int64  `json:"ts_end"`        // last packet timestamp (unix nanoseconds)
	Bytes        int64  `json:"bytes"`         // file size in bytes
	Packets      uint64 `json:"packets"`       // packet count (from .idx record count)
	SealedAt     int64  `json:"sealed_at"`     // mod time of the sealed file (unix seconds)
	Compressed   int    `json:"compressed"`    // 0=raw, 1=zstd
	IdxBytes     int    `json:"idx_bytes"`     // .idx file size
	UniqueFlows  int    `json:"unique_flows"`  // unique flow hashes in segment
	FlowfeatDone int    `json:"flowfeat_done"` // 1=flowfeat processing complete
	ZeekDone     int    `json:"zeek_done"`     // 1=zeek processing complete
}

// StartTime returns TsStart as time.Time.
func (s *Segment) StartTime() time.Time { return time.Unix(0, s.TsStart) }

// EndTime returns TsEnd as time.Time.
func (s *Segment) EndTime() time.Time { return time.Unix(0, s.TsEnd) }

// Manifest is the in-memory segment registry backed by a JSON file.
type Manifest struct {
	mu       sync.RWMutex
	segments map[string]*Segment // keyed by filename
	nextID   uint32
	dir      string // pcap directory
	filePath string // manifest.json path
}

// New creates or loads a manifest for the given PCAP directory.
func New(pcapDir string) (*Manifest, error) {
	m := &Manifest{
		segments: make(map[string]*Segment),
		nextID:   1,
		dir:      pcapDir,
		filePath: filepath.Join(pcapDir, "manifest.json"),
	}
	if err := m.load(); err != nil && !os.IsNotExist(err) {
		return m, fmt.Errorf("manifest load: %w", err)
	}
	return m, nil
}

// Register adds a sealed segment to the manifest. It reads the segment's .idx
// file to determine the time range. If the segment is already registered, this
// is a no-op. Returns true if newly registered.
func (m *Manifest) Register(fullPath string) (bool, error) {
	name := filepath.Base(fullPath)
	m.mu.RLock()
	_, exists := m.segments[name]
	m.mu.RUnlock()
	if exists {
		return false, nil
	}

	// Only register sealed segments (no .active suffix).
	if strings.HasSuffix(name, ".active") {
		return false, nil
	}
	if !strings.HasSuffix(name, ".pcap") {
		return false, nil
	}

	// Read .idx to get time range.
	idxPath := fullPath + ".idx"
	tsStart, tsEnd, packets, err := readIdxTimeRange(idxPath)
	if err != nil {
		// No .idx → derive from filename epoch_ms.
		tsStart, tsEnd = deriveTimeFromName(name)
		packets = 0
	}

	info, err := os.Stat(fullPath)
	if err != nil {
		return false, err
	}

	seg := &Segment{
		Name:     name,
		Path:     fullPath,
		WorkerID: parseWorkerID(name),
		TsStart:  tsStart,
		TsEnd:    tsEnd,
		Bytes:    info.Size(),
		Packets:  packets,
		SealedAt: info.ModTime().Unix(),
	}

	m.mu.Lock()
	seg.ID = m.nextID
	m.nextID++
	m.segments[name] = seg
	m.mu.Unlock()

	return true, nil
}

// SegmentsInRange returns all segments whose time range overlaps [sinceNs, untilNs].
// Zero values mean unbounded on that side. Results are sorted by TsStart.
func (m *Manifest) SegmentsInRange(sinceNs, untilNs int64) []*Segment {
	m.mu.RLock()
	defer m.mu.RUnlock()

	var result []*Segment
	for _, seg := range m.segments {
		// Skip segments entirely before the query window.
		if untilNs > 0 && seg.TsStart >= untilNs {
			continue
		}
		// Skip segments entirely after the query window.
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
func (m *Manifest) All() []*Segment {
	m.mu.RLock()
	defer m.mu.RUnlock()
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
func (m *Manifest) Count() int {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return len(m.segments)
}

// Remove deletes a segment from the manifest (called when janitor deletes a segment).
func (m *Manifest) Remove(name string) {
	m.mu.Lock()
	delete(m.segments, name)
	m.mu.Unlock()
}

// Save persists the manifest to disk as JSON.
func (m *Manifest) Save() error {
	m.mu.RLock()
	data := manifestFile{
		Version:  1,
		NextID:   m.nextID,
		Segments: make([]*Segment, 0, len(m.segments)),
	}
	for _, s := range m.segments {
		data.Segments = append(data.Segments, s)
	}
	m.mu.RUnlock()

	raw, err := json.MarshalIndent(data, "", "  ")
	if err != nil {
		return err
	}
	tmp := m.filePath + ".tmp"
	if err := os.WriteFile(tmp, raw, 0644); err != nil {
		return err
	}
	return os.Rename(tmp, m.filePath)
}

// load reads the manifest from disk.
func (m *Manifest) load() error {
	raw, err := os.ReadFile(m.filePath)
	if err != nil {
		return err
	}
	var data manifestFile
	if err := json.Unmarshal(raw, &data); err != nil {
		return err
	}
	for _, s := range data.Segments {
		m.segments[s.Name] = s
	}
	if data.NextID > m.nextID {
		m.nextID = data.NextID
	}
	return nil
}

type manifestFile struct {
	Version  int        `json:"version"`
	NextID   uint32     `json:"next_id"`
	Segments []*Segment `json:"segments"`
}

// ─── Helpers ──────────────────────────────────────────────────────────────────

// readIdxTimeRange reads the .idx sidecar and returns the first and last
// packet timestamps (nanoseconds) and the number of packets.
func readIdxTimeRange(idxPath string) (tsStart, tsEnd int64, packets uint64, err error) {
	data, err := os.ReadFile(idxPath)
	if err != nil {
		return 0, 0, 0, err
	}
	n := len(data) / idxRecordLen
	if n == 0 {
		return 0, 0, 0, fmt.Errorf("empty idx")
	}
	packets = uint64(n)

	// First record → ts_start
	tsStart = int64(binary.LittleEndian.Uint64(data[16:24]))

	// Last record → ts_end
	lastOff := (n - 1) * idxRecordLen
	tsEnd = int64(binary.LittleEndian.Uint64(data[lastOff+16 : lastOff+24]))

	return tsStart, tsEnd, packets, nil
}

// deriveTimeFromName extracts epoch_ms from the segment filename pattern
// "cap-w{worker}-{epoch_ms}.pcap" and returns it as nanoseconds for both
// start and end (end = start + 300s as fallback).
func deriveTimeFromName(name string) (tsStart, tsEnd int64) {
	// Pattern: cap-w0-1718500000000.pcap
	base := strings.TrimSuffix(name, ".pcap")
	parts := strings.Split(base, "-")
	if len(parts) >= 3 {
		// Last part is epoch_ms
		msStr := parts[len(parts)-1]
		var ms int64
		for _, c := range msStr {
			if c >= '0' && c <= '9' {
				ms = ms*10 + int64(c-'0')
			}
		}
		if ms > 0 {
			tsStart = ms * 1_000_000          // ms → ns
			tsEnd = tsStart + 300_000_000_000 // +300s default
			return
		}
	}
	// Fallback: use current time
	now := time.Now().UnixNano()
	return now - 300_000_000_000, now
}

// parseWorkerID extracts the worker number from "cap-w{N}-..." filename.
func parseWorkerID(name string) int {
	// "cap-w0-..." or "cap-w12-..."
	idx := strings.Index(name, "-w")
	if idx < 0 {
		return 0
	}
	s := name[idx+2:]
	dash := strings.Index(s, "-")
	if dash < 0 {
		return 0
	}
	var n int
	for _, c := range s[:dash] {
		if c >= '0' && c <= '9' {
			n = n*10 + int(c-'0')
		}
	}
	return n
}
