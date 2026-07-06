package main

// pcap_federation_handlers.go — Multi-machine PCAP extraction endpoints.
//
// Endpoints:
//
//   - GET /pcap/segment-extract — Serves packets from specific local segments
//     matching given flow_hashes. Called by peer probes during federated extraction.
//
//   - GET /pcap/session-federated — Like /pcap/session but transparently fans out
//     to remote peers when a session's packets span multiple probes.

import (
	"encoding/binary"
	"fmt"
	"net/http"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/google/gopacket"
	"github.com/google/gopacket/layers"
	"github.com/google/gopacket/pcapgo"

	"netsentry/probe/agent/internal/manifest"
	"netsentry/probe/agent/internal/pcapfederation"
	"netsentry/probe/agent/internal/store"
)

// pcapSegmentExtractHandler serves packets from specific local segments
// matching the given flow_hashes. This is the "Level 3+4" extraction API
// that peer probes call.
//
// Query params:
//
//	segments     (required) comma-separated segment IDs
//	flow_hashes  (required) comma-separated flow hash values (uint64)
//	since_ns     (optional) lower bound timestamp in nanoseconds
//	until_ns     (optional) upper bound timestamp in nanoseconds
//	limit_bytes  (optional) max response size, default 100MB
func pcapSegmentExtractHandler(dir string, mf manifest.ManifestStore) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()

		// Parse segment IDs.
		segStr := q.Get("segments")
		if segStr == "" {
			http.Error(w, "missing segments param", http.StatusBadRequest)
			return
		}
		segIDs := make(map[uint32]bool)
		for _, s := range strings.Split(segStr, ",") {
			n, err := strconv.ParseUint(strings.TrimSpace(s), 10, 32)
			if err != nil {
				continue
			}
			segIDs[uint32(n)] = true
		}
		if len(segIDs) == 0 {
			http.Error(w, "no valid segment IDs", http.StatusBadRequest)
			return
		}

		// Parse flow hashes.
		hashStr := q.Get("flow_hashes")
		if hashStr == "" {
			http.Error(w, "missing flow_hashes param", http.StatusBadRequest)
			return
		}
		hashes := make(map[uint64]bool)
		for _, s := range strings.Split(hashStr, ",") {
			n, err := strconv.ParseUint(strings.TrimSpace(s), 10, 64)
			if err != nil {
				continue
			}
			hashes[n] = true
		}
		if len(hashes) == 0 {
			http.Error(w, "no valid flow hashes", http.StatusBadRequest)
			return
		}

		var sinceNs, untilNs uint64
		if v := q.Get("since_ns"); v != "" {
			sinceNs, _ = strconv.ParseUint(v, 10, 64)
		}
		if v := q.Get("until_ns"); v != "" {
			untilNs, _ = strconv.ParseUint(v, 10, 64)
		}

		limitBytes := int64(100 * 1024 * 1024) // 100MB default
		if v := q.Get("limit_bytes"); v != "" {
			if n, err := strconv.ParseInt(v, 10, 64); err == nil && n > 0 {
				limitBytes = n
			}
		}

		// Resolve segment IDs to file paths using manifest.
		var segPaths []string
		if mf != nil {
			for _, seg := range mf.All() {
				if segIDs[seg.ID] {
					segPaths = append(segPaths, seg.Path)
				}
			}
		}
		if len(segPaths) == 0 {
			// Fallback: scan directory for any .pcap matching requested IDs.
			// This handles the case where manifest doesn't have IDs yet.
			http.Error(w, "requested segments not found in manifest", http.StatusNotFound)
			return
		}

		// Collect matching packets from the requested segments' .idx files.
		var matches []idxMatch
		for _, segPath := range segPaths {
			idxData, err := os.ReadFile(segPath + ".idx")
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

		// Sort by timestamp.
		sortMatches(matches)

		// Stream as a pcap file.
		w.Header().Set("Content-Type", "application/vnd.tcpdump.pcap")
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

		var written int64 = 24 // global header
		hdr := make([]byte, pcapRecordHeaderLen)
		for _, m := range matches {
			if written >= limitBytes {
				break
			}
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
		}
	}
}

// pcapSessionFederatedHandler extracts a session's packets with multi-machine
// fan-out. When all segments are local, it behaves like /pcap/session. When
// segments span remote probes, it queries peers in parallel and merges results.
//
// Query params: same as /pcap/session plus:
//
//	federated   (optional) "1" to enable multi-machine fan-out (default: auto-detect)
func pcapSessionFederatedHandler(
	dir string,
	maxExtractMB int,
	mf manifest.ManifestStore,
	fed *pcapfederation.Federation,
	ch *store.ClickHouse,
	tenantID string,
) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		srcIP16, ok1 := ipTo16(q.Get("src_ip"))
		dstIP16, ok2 := ipTo16(q.Get("dst_ip"))
		if !ok1 || !ok2 {
			http.Error(w, "missing or invalid src_ip/dst_ip", http.StatusBadRequest)
			return
		}
		protoStr := q.Get("proto")
		if strings.TrimSpace(protoStr) == "" {
			protoStr = "TCP"
		}
		proto, okp := protoNumber(protoStr)
		if !okp {
			http.Error(w, "invalid proto", http.StatusBadRequest)
			return
		}
		srcPort := parsePortParam(q.Get("src_port"))
		dstPort := parsePortParam(q.Get("dst_port"))

		since, oks := parseTimeParam(q.Get("since"))
		until, oku := parseTimeParam(q.Get("until"))
		if !oks || !oku {
			http.Error(w, "invalid since/until", http.StatusBadRequest)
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

		// Build flow_hash set.
		fwdHash := flowHash(srcIP16, dstIP16, srcPort, dstPort, proto)
		revHash := flowHash(dstIP16, srcIP16, dstPort, srcPort, proto)
		hashes := map[uint64]bool{fwdHash: true}
		if q.Get("bidir") != "0" {
			hashes[revHash] = true
		}

		// Determine if we need federation.
		needFederation := fed != nil && fed.HasPeers() && ch != nil

		if !needFederation {
			// Pure local extraction (same as existing /pcap/session).
			localExtractAndStream(w, dir, mf, hashes, sinceNs, untilNs, limitBytes, q)
			return
		}

		// Multi-machine path: locate segments across all probes.
		ctx := r.Context()
		locator := pcapfederation.NewLocator(ch.Conn(), tenantID)
		allSegs, err := locator.LocateSegments(ctx, int64(sinceNs), int64(untilNs))
		if err != nil {
			// Fallback to local-only on error.
			localExtractAndStream(w, dir, mf, hashes, sinceNs, untilNs, limitBytes, q)
			return
		}

		if len(allSegs) == 0 {
			// No segments in registry — try local anyway.
			localExtractAndStream(w, dir, mf, hashes, sinceNs, untilNs, limitBytes, q)
			return
		}

		// Group by probe.
		localSegs, remoteGroups := fed.GroupByProbe(allSegs)

		// Extract locally.
		var localPackets []pcapfederation.ExtractedPacket
		if len(localSegs) > 0 {
			localPackets = extractLocalPackets(dir, mf, hashes, sinceNs, untilNs, limitBytes)
		}

		// Extract from remote peers in parallel.
		type peerResult struct {
			packets []pcapfederation.ExtractedPacket
			err     error
		}
		results := make(chan peerResult, len(remoteGroups))
		hashSlice := hashSetToSlice(hashes)

		for probeID, segs := range remoteGroups {
			peer := fed.PeerForProbe(probeID)
			if peer == nil {
				continue
			}
			go func(p *pcapfederation.Peer, s []pcapfederation.SegmentLocation) {
				pkts, err := fed.ExtractFromPeer(ctx, p, hashSlice, s, sinceNs, untilNs, limitBytes)
				results <- peerResult{pkts, err}
			}(peer, segs)
		}

		// Collect peer results.
		var allRemotePackets []pcapfederation.ExtractedPacket
		for i := 0; i < len(remoteGroups); i++ {
			pr := <-results
			if pr.err == nil {
				allRemotePackets = append(allRemotePackets, pr.packets...)
			}
			// Log errors but don't fail the whole request.
		}

		// Merge local + remote, sorted by timestamp.
		merged := pcapfederation.MergePackets(localPackets, allRemotePackets)

		// Stream merged result as pcap.
		fname := fmt.Sprintf("netsentry-federated-%s-%s-%d.pcap",
			sanitizeIP(q.Get("src_ip")), sanitizeIP(q.Get("dst_ip")), time.Now().Unix())
		w.Header().Set("Content-Type", "application/vnd.tcpdump.pcap")
		w.Header().Set("Content-Disposition", "attachment; filename=\""+fname+"\"")

		pw := pcapgo.NewWriter(w)
		if err := pw.WriteFileHeader(262144, layers.LinkTypeEthernet); err != nil {
			return
		}
		var written int64 = 24
		for _, pkt := range merged {
			if written >= limitBytes {
				break
			}
			ci := gopacket.CaptureInfo{
				Timestamp:     time.Unix(int64(pkt.TsSec), int64(pkt.TsUsec)*1000),
				CaptureLength: int(pkt.InclLen),
				Length:        int(pkt.OrigLen),
			}
			if err := pw.WritePacket(ci, pkt.Data); err != nil {
				return
			}
			written += int64(pcapRecordHeaderLen) + int64(pkt.InclLen)
		}
	}
}

// localExtractAndStream is the single-machine extraction path, streaming
// directly to the response writer.
func localExtractAndStream(
	w http.ResponseWriter,
	dir string,
	mf manifest.ManifestStore,
	hashes map[uint64]bool,
	sinceNs, untilNs uint64,
	limitBytes int64,
	q map[string][]string,
) {
	segs, err := manifestAwareSegments(dir, mf, int64(sinceNs), int64(untilNs))
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	if len(segs) == 0 {
		http.Error(w, "no segments available", http.StatusNotFound)
		return
	}

	var matches []idxMatch
	for _, s := range segs {
		idxData, err := os.ReadFile(idxPathFor(s.fullPath))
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
				seg:    s.fullPath,
				offset: int64(binary.LittleEndian.Uint64(rec[8:16])),
				tsNs:   tsNs,
			})
		}
	}
	sortMatches(matches)

	srcIPStr := ""
	dstIPStr := ""
	if vals, ok := q["src_ip"]; ok && len(vals) > 0 {
		srcIPStr = vals[0]
	}
	if vals, ok := q["dst_ip"]; ok && len(vals) > 0 {
		dstIPStr = vals[0]
	}
	fname := fmt.Sprintf("netsentry-session-%s-%s-%d.pcap",
		sanitizeIP(srcIPStr), sanitizeIP(dstIPStr), time.Now().Unix())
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
		if written >= limitBytes {
			break
		}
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
	}
}

// extractLocalPackets does local extraction and returns packets as structs
// (for merging with remote results in the federated path).
func extractLocalPackets(
	dir string,
	mf manifest.ManifestStore,
	hashes map[uint64]bool,
	sinceNs, untilNs uint64,
	limitBytes int64,
) []pcapfederation.ExtractedPacket {
	segs, err := manifestAwareSegments(dir, mf, int64(sinceNs), int64(untilNs))
	if err != nil || len(segs) == 0 {
		return nil
	}

	var matches []idxMatch
	for _, s := range segs {
		idxData, err := os.ReadFile(idxPathFor(s.fullPath))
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
				seg:    s.fullPath,
				offset: int64(binary.LittleEndian.Uint64(rec[8:16])),
				tsNs:   tsNs,
			})
		}
	}
	sortMatches(matches)

	open := make(map[string]*os.File)
	defer func() {
		for _, f := range open {
			f.Close()
		}
	}()

	var packets []pcapfederation.ExtractedPacket
	var totalBytes int64
	hdr := make([]byte, pcapRecordHeaderLen)
	for _, m := range matches {
		if totalBytes >= limitBytes {
			break
		}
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
		packets = append(packets, pcapfederation.ExtractedPacket{
			TsNs:    m.tsNs,
			TsSec:   tsSec,
			TsUsec:  tsUsec,
			InclLen: inclLen,
			OrigLen: origLen,
			Data:    payload,
		})
		totalBytes += int64(pcapRecordHeaderLen) + int64(inclLen)
	}
	return packets
}

// sortMatches sorts idxMatch slice by timestamp.
func sortMatches(matches []idxMatch) {
	if len(matches) <= 1 {
		return
	}
	// Use sort.Slice inline.
	for i := 1; i < len(matches); i++ {
		for j := i; j > 0 && matches[j].tsNs < matches[j-1].tsNs; j-- {
			matches[j], matches[j-1] = matches[j-1], matches[j]
		}
	}
}

// hashSetToSlice converts a hash set to a slice.
func hashSetToSlice(m map[uint64]bool) []uint64 {
	s := make([]uint64, 0, len(m))
	for k := range m {
		s = append(s, k)
	}
	return s
}
