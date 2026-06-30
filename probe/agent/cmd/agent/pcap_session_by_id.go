package main

// pcap_session_by_id.go — PCAP extraction using session_flows.segment_ids
// for O(K) segment lookup instead of scanning all segments in a time range.
//
// GET /pcap/session-by-id?flow_hash=N&since=...&until=...
// 1. Query session_flows for the given flow_hash to get segment_ids
// 2. Resolve segment_ids to file paths via manifest
// 3. Scan only those segments' .idx files for matching flow_hash
// 4. Stream the extracted packets as a .pcap download

import (
	"context"
	"encoding/binary"
	"fmt"
	"net/http"
	"os"
	"sort"
	"strconv"
	"time"

	"github.com/google/gopacket"
	"github.com/google/gopacket/layers"
	"github.com/google/gopacket/pcapgo"

	"siteguard/probe/agent/internal/manifest"
	"siteguard/probe/agent/internal/store"
)

// pcapSessionByIDHandler extracts a session's packets using segment_ids
// from session_flows for targeted extraction (O(K) instead of O(N)).
func pcapSessionByIDHandler(dir string, maxExtractMB int, mf manifest.ManifestStore, ch *store.ClickHouse) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if ch == nil {
			writeJSON(w, http.StatusServiceUnavailable, map[string]any{
				"error": "ClickHouse not available",
			})
			return
		}

		q := r.URL.Query()
		hashStr := q.Get("flow_hash")
		if hashStr == "" {
			http.Error(w, "missing flow_hash param", http.StatusBadRequest)
			return
		}
		flowHash, err := strconv.ParseUint(hashStr, 10, 64)
		if err != nil {
			http.Error(w, "invalid flow_hash", http.StatusBadRequest)
			return
		}

		// Time bounds (optional).
		since, oks := parseTimeParam(q.Get("since"))
		until, oku := parseTimeParam(q.Get("until"))
		if !oks || !oku {
			http.Error(w, "invalid since/until (use RFC3339 or unix seconds)", http.StatusBadRequest)
			return
		}
		var sinceNs, untilNs uint64
		if !since.IsZero() {
			sinceNs = uint64(since.UnixNano())
		}
		if !until.IsZero() {
			untilNs = uint64(until.UnixNano())
		}

		limitMB := maxExtractMB
		if v := q.Get("limit_mb"); v != "" {
			if n, err := strconv.Atoi(v); err == nil && n > 0 {
				limitMB = n
			}
		}
		if limitMB <= 0 {
			limitMB = 200
		}
		limitBytes := int64(limitMB) * 1024 * 1024

		// 1. Query session_flows for segment_ids matching this flow_hash.
		ctx, cancel := context.WithTimeout(r.Context(), 10*time.Second)
		defer cancel()

		segmentIDs, err := querySegmentIDsForFlow(ctx, ch, flowHash)
		if err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]any{
				"error": "failed to query segment_ids: " + err.Error(),
			})
			return
		}
		if len(segmentIDs) == 0 {
			http.Error(w, "no sessions found for flow_hash (segment_ids not populated or no matching flow)", http.StatusNotFound)
			return
		}

		// 2. Resolve segment IDs to file paths via manifest.
		segPaths := resolveSegmentPaths(mf, segmentIDs)
		if len(segPaths) == 0 {
			http.Error(w, "segment_ids not found in manifest", http.StatusNotFound)
			return
		}

		// 3. Build flow_hash set for .idx scanning (forward + reverse).
		hashes := map[uint64]bool{flowHash: true}

		// 4. Collect matching packets from the targeted segments' .idx files.
		var matches []idxMatch
		for _, segPath := range segPaths {
			idxData, err := os.ReadFile(idxPathFor(segPath))
			if err != nil {
				continue
			}
			for off := 0; off+idxRecordLen <= len(idxData); off += idxRecordLen {
				rec := idxData[off : off+idxRecordLen]
				fh := binary.LittleEndian.Uint64(rec[0:8])
				if !hashes[fh] {
					continue
				}
				tsNs := binary.LittleEndian.Uint64(rec[16:24])
				if sinceNs != 0 && tsNs < sinceNs {
					continue
				}
				if untilNs != 0 && tsNs >= untilNs {
					continue
				}
				matches = append(matches, idxMatch{
					seg:    segPath,
					offset: int64(binary.LittleEndian.Uint64(rec[8:16])),
					tsNs:   tsNs,
				})
			}
		}
		sort.Slice(matches, func(i, j int) bool { return matches[i].tsNs < matches[j].tsNs })

		// 5. Stream as .pcap.
		fname := fmt.Sprintf("siteguard-session-by-id-%s-%d.pcap", hashStr, time.Now().Unix())
		w.Header().Set("Content-Type", "application/vnd.tcpdump.pcap")
		w.Header().Set("Content-Disposition", "attachment; filename=\""+fname+"\"")

		pw := pcapgo.NewWriter(w)
		if err := pw.WriteFileHeader(262144, layers.LinkTypeEthernet); err != nil {
			return
		}

		open := make(map[string]*os.File)
		defer func() {
			for _, f := range open {
				f.Close()
			}
		}()

		var written int64 = 24
		hdr := make([]byte, pcapRecordHeaderLen)
		for _, m := range matches {
			f := open[m.seg]
			if f == nil {
				of, err := os.Open(m.seg)
				if err != nil {
					continue
				}
				open[m.seg] = of
				f = of
			}
			if _, err := f.ReadAt(hdr, m.offset); err != nil {
				continue
			}
			tsSec := binary.LittleEndian.Uint32(hdr[0:4])
			tsUsec := binary.LittleEndian.Uint32(hdr[4:8])
			inclLen := binary.LittleEndian.Uint32(hdr[8:12])
			origLen := binary.LittleEndian.Uint32(hdr[12:16])
			if inclLen == 0 || inclLen > 262144 {
				continue
			}
			payload := make([]byte, inclLen)
			if _, err := f.ReadAt(payload, m.offset+pcapRecordHeaderLen); err != nil {
				continue
			}
			ci := gopacket.CaptureInfo{
				Timestamp:     time.Unix(int64(tsSec), int64(tsUsec)*1000),
				CaptureLength: int(inclLen),
				Length:        int(origLen),
			}
			if err := pw.WritePacket(ci, payload); err != nil {
				return
			}
			written += int64(pcapRecordHeaderLen) + int64(inclLen)
			if written >= limitBytes {
				return
			}
		}
	}
}

// querySegmentIDsForFlow queries session_flows for segment_ids matching
// the given flow_hash. Returns the segment_ids for the most recent matching flow.
func querySegmentIDsForFlow(ctx context.Context, ch *store.ClickHouse, flowHash uint64) ([]uint32, error) {
	row := ch.Conn().QueryRow(ctx, `
		SELECT segment_ids
		FROM siteguard.session_flows
		WHERE flow_hash = ?
		ORDER BY timestamp DESC
		LIMIT 1
	`, flowHash)

	var segIDs []uint32
	if err := row.Scan(&segIDs); err != nil {
		return nil, fmt.Errorf("query segment_ids: %w", err)
	}
	return segIDs, nil
}

// resolveSegmentPaths maps segment IDs to file paths using the manifest.
func resolveSegmentPaths(mf manifest.ManifestStore, ids []uint32) []string {
	if mf == nil || len(ids) == 0 {
		return nil
	}
	idSet := make(map[uint32]bool, len(ids))
	for _, id := range ids {
		idSet[id] = true
	}
	var paths []string
	for _, seg := range mf.All() {
		if idSet[seg.ID] {
			paths = append(paths, seg.Path)
		}
	}
	return paths
}
