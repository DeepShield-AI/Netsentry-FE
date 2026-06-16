// Package pcapfederation implements multi-machine PCAP extraction.
//
// Architecture:
//
//	┌─────────────────────────────────────────────────────────────────────┐
//	│                  Multi-Level Indexing System                         │
//	├─────────────────────────────────────────────────────────────────────┤
//	│  Level 1: Global Session Index (ClickHouse session_flows)           │
//	│           ─ Which sessions exist? What time range? Which probe?     │
//	│                                                                     │
//	│  Level 2: Global Segment Registry (ClickHouse pcap_segments)        │
//	│           ─ Which segments cover a time range? On which node?       │
//	│                                                                     │
//	│  Level 3: Local Packet Index (.idx sidecar files)                   │
//	│           ─ Which packets in this segment match flow_hash?          │
//	│                                                                     │
//	│  Level 4: PCAP Payload (direct seek to packet offset)               │
//	│           ─ Read the actual frame bytes.                            │
//	└─────────────────────────────────────────────────────────────────────┘
//
// Multi-machine flow:
//
//  1. Query session_flows → discover sessions, get time range + flow_hash
//  2. Query pcap_segments WHERE ts overlaps → get probe_id + segment_id list
//  3. Group segments by probe_id:
//     - local segments → extract via .idx directly
//     - remote segments → call peer's /pcap/segment-extract
//  4. Merge all extracted packets chronologically
//
// The Federation struct is the coordinator that implements this fan-out.
package pcapfederation

import (
	"context"
	"encoding/binary"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"time"
)

// Peer represents a remote probe agent that stores PCAP segments.
type Peer struct {
	ProbeID  string
	Endpoint string // base URL, e.g. "http://10.0.1.2:7080"
	Token    string // optional bearer token
}

// SegmentLocation is a segment identified in the global registry.
type SegmentLocation struct {
	SegmentID uint32
	ProbeID   string
	Name      string
	Path      string
	StoreNode string
	TsStart   time.Time
	TsEnd     time.Time
}

// ExtractedPacket is a single packet extracted from a peer or locally.
type ExtractedPacket struct {
	TsNs    uint64 // nanosecond timestamp for ordering
	TsSec   uint32 // pcap record: seconds
	TsUsec  uint32 // pcap record: microseconds
	InclLen uint32 // pcap record: captured length
	OrigLen uint32 // pcap record: original length
	Data    []byte // frame payload (InclLen bytes)
}

// Federation coordinates multi-machine PCAP extraction.
type Federation struct {
	localProbeID string
	peers        map[string]*Peer // probe_id → Peer
	httpClient   *http.Client
}

// Config for creating a Federation instance.
type Config struct {
	LocalProbeID string
	Peers        []Peer
	Timeout      time.Duration // per-peer request timeout; default 30s
}

// New creates a Federation coordinator.
func New(cfg Config) *Federation {
	timeout := cfg.Timeout
	if timeout <= 0 {
		timeout = 30 * time.Second
	}
	f := &Federation{
		localProbeID: cfg.LocalProbeID,
		peers:        make(map[string]*Peer, len(cfg.Peers)),
		httpClient: &http.Client{
			Timeout: timeout,
		},
	}
	for i := range cfg.Peers {
		p := &cfg.Peers[i]
		f.peers[p.ProbeID] = p
	}
	return f
}

// HasPeers returns true if there are remote peers configured.
func (f *Federation) HasPeers() bool {
	return len(f.peers) > 0
}

// IsLocal returns true if the given probe_id is the local probe.
func (f *Federation) IsLocal(probeID string) bool {
	return probeID == f.localProbeID
}

// PeerForProbe returns the peer config for a given probe_id, or nil if unknown.
func (f *Federation) PeerForProbe(probeID string) *Peer {
	return f.peers[probeID]
}

// GroupByProbe groups segment locations by probe_id, separating local from remote.
func (f *Federation) GroupByProbe(segs []SegmentLocation) (local []SegmentLocation, remote map[string][]SegmentLocation) {
	remote = make(map[string][]SegmentLocation)
	for _, s := range segs {
		if f.IsLocal(s.ProbeID) {
			local = append(local, s)
		} else {
			remote[s.ProbeID] = append(remote[s.ProbeID], s)
		}
	}
	return
}

// ExtractFromPeer calls a remote peer's /pcap/segment-extract endpoint to
// extract packets matching the given flow_hashes from the listed segments.
// Returns packets sorted by timestamp.
func (f *Federation) ExtractFromPeer(
	ctx context.Context,
	peer *Peer,
	flowHashes []uint64,
	segments []SegmentLocation,
	sinceNs, untilNs uint64,
	limitBytes int64,
) ([]ExtractedPacket, error) {
	if peer == nil {
		return nil, fmt.Errorf("peer is nil")
	}

	// Build segment IDs list.
	segIDs := make([]string, 0, len(segments))
	for _, s := range segments {
		segIDs = append(segIDs, strconv.FormatUint(uint64(s.SegmentID), 10))
	}

	// Build flow hash list.
	hashStrs := make([]string, 0, len(flowHashes))
	for _, h := range flowHashes {
		hashStrs = append(hashStrs, strconv.FormatUint(h, 10))
	}

	params := url.Values{}
	params.Set("segments", strings.Join(segIDs, ","))
	params.Set("flow_hashes", strings.Join(hashStrs, ","))
	if sinceNs > 0 {
		params.Set("since_ns", strconv.FormatUint(sinceNs, 10))
	}
	if untilNs > 0 {
		params.Set("until_ns", strconv.FormatUint(untilNs, 10))
	}
	if limitBytes > 0 {
		params.Set("limit_bytes", strconv.FormatInt(limitBytes, 10))
	}

	reqURL := strings.TrimRight(peer.Endpoint, "/") + "/pcap/segment-extract?" + params.Encode()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, reqURL, nil)
	if err != nil {
		return nil, fmt.Errorf("build request: %w", err)
	}
	if peer.Token != "" {
		req.Header.Set("Authorization", "Bearer "+peer.Token)
	}
	req.Header.Set("Accept", "application/octet-stream")

	resp, err := f.httpClient.Do(req)
	if err != nil {
		return nil, fmt.Errorf("peer %s request: %w", peer.ProbeID, err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		body, _ := io.ReadAll(io.LimitReader(resp.Body, 512))
		return nil, fmt.Errorf("peer %s returned %d: %s", peer.ProbeID, resp.StatusCode, string(body))
	}

	// Parse the response: raw pcap stream (file header + packets).
	return parsePcapStream(resp.Body, limitBytes)
}

// MergePackets merges multiple packet slices into one sorted by TsNs.
func MergePackets(sources ...[]ExtractedPacket) []ExtractedPacket {
	var total int
	for _, s := range sources {
		total += len(s)
	}
	merged := make([]ExtractedPacket, 0, total)
	for _, s := range sources {
		merged = append(merged, s...)
	}
	sort.Slice(merged, func(i, j int) bool {
		return merged[i].TsNs < merged[j].TsNs
	})
	return merged
}

// parsePcapStream reads a standard pcap stream (global header + records) and
// returns the extracted packets. Stops at limitBytes of total payload.
func parsePcapStream(r io.Reader, limitBytes int64) ([]ExtractedPacket, error) {
	// Skip 24-byte global header.
	var ghdr [24]byte
	if _, err := io.ReadFull(r, ghdr[:]); err != nil {
		if err == io.EOF || err == io.ErrUnexpectedEOF {
			return nil, nil // empty stream
		}
		return nil, fmt.Errorf("read pcap header: %w", err)
	}

	var packets []ExtractedPacket
	var totalRead int64
	var recHdr [16]byte

	for {
		if limitBytes > 0 && totalRead >= limitBytes {
			break
		}
		_, err := io.ReadFull(r, recHdr[:])
		if err != nil {
			if err == io.EOF || err == io.ErrUnexpectedEOF {
				break
			}
			return packets, fmt.Errorf("read record header: %w", err)
		}

		tsSec := binary.LittleEndian.Uint32(recHdr[0:4])
		tsUsec := binary.LittleEndian.Uint32(recHdr[4:8])
		inclLen := binary.LittleEndian.Uint32(recHdr[8:12])
		origLen := binary.LittleEndian.Uint32(recHdr[12:16])

		if inclLen > 262144 {
			break // corrupt
		}

		data := make([]byte, inclLen)
		if _, err := io.ReadFull(r, data); err != nil {
			break
		}

		tsNs := uint64(tsSec)*1_000_000_000 + uint64(tsUsec)*1000
		packets = append(packets, ExtractedPacket{
			TsNs:    tsNs,
			TsSec:   tsSec,
			TsUsec:  tsUsec,
			InclLen: inclLen,
			OrigLen: origLen,
			Data:    data,
		})
		totalRead += int64(16 + inclLen)
	}
	return packets, nil
}
