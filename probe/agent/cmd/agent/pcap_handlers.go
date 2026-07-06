package main

// pcap_handlers.go — full-traffic PCAP storage read side.
//
// The Rust capture sidecar writes rotating PCAP segments into a shared
// directory (capture.toml [storage]). Sealed segments are named
// `cap-w{worker}-{epoch_ms}.pcap`; the segment currently being written has a
// trailing `.active` suffix. These handlers let the dashboard:
//
//   - GET /pcap/stats            → storage summary (size, file count, span)
//   - GET /pcap/files            → per-segment listing
//   - GET /pcap/extract?ip=...   → filter every segment by IP and stream a
//                                  downloadable .pcap of the matching packets
//
// Filtering uses gopacket (already a dependency) to decode the network layer
// and match src/dst against the requested IP. Reads are tolerant of the
// in-progress `.active` segment: a truncated trailing record just ends that
// file early.

import (
	"encoding/binary"
	"errors"
	"fmt"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/google/gopacket"
	"github.com/google/gopacket/layers"
	"github.com/google/gopacket/pcapgo"

	"netsentry/probe/agent/internal/manifest"
)

// pcapSegment describes one segment file on disk.
type pcapSegment struct {
	Name     string `json:"name"`
	Bytes    int64  `json:"bytes"`
	ModTime  string `json:"mod_time"` // RFC3339
	modUnix  int64
	Sealed   bool `json:"sealed"` // false = still being written (.active)
	fullPath string
}

// listSegments scans dir (including YYYY/MM/DD/HH/ subdirectories for PCAP-P3)
// and returns every PCAP segment (sealed + active), sorted oldest-first by
// modification time. A missing dir yields an empty list (not an error).
func listSegments(dir string) ([]pcapSegment, error) {
	if strings.TrimSpace(dir) == "" {
		return nil, nil
	}
	var segs []pcapSegment
	err := filepath.WalkDir(dir, func(path string, d os.DirEntry, err error) error {
		if err != nil {
			return nil // skip unreadable entries
		}
		if d.IsDir() {
			return nil
		}
		name := d.Name()
		sealed := strings.HasSuffix(name, ".pcap") || strings.HasSuffix(name, ".pcap.zst")
		active := strings.HasSuffix(name, ".pcap.active")
		if !sealed && !active {
			return nil
		}
		info, err := d.Info()
		if err != nil {
			return nil
		}
		segs = append(segs, pcapSegment{
			Name:     name,
			Bytes:    info.Size(),
			ModTime:  info.ModTime().UTC().Format(time.RFC3339),
			modUnix:  info.ModTime().Unix(),
			Sealed:   sealed,
			fullPath: path,
		})
		return nil
	})
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil, nil
		}
		return nil, err
	}
	sort.Slice(segs, func(i, j int) bool { return segs[i].modUnix < segs[j].modUnix })
	return segs, nil
}

// pcapStatsHandler reports the storage summary for the dashboard.
func pcapStatsHandler(dir string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		segs, err := listSegments(dir)
		if err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]any{"error": err.Error()})
			return
		}
		var total int64
		var active int
		var oldest, newest string
		for i, s := range segs {
			total += s.Bytes
			if !s.Sealed {
				active++
			}
			if i == 0 {
				oldest = s.ModTime
			}
			newest = s.ModTime
		}
		writeJSON(w, http.StatusOK, map[string]any{
			"dir":         dir,
			"enabled":     dir != "" && len(segs) > 0,
			"total_bytes": total,
			"file_count":  len(segs),
			"active":      active,
			"oldest":      oldest,
			"newest":      newest,
		})
	}
}

// pcapFilesHandler lists the segments (newest first for display).
func pcapFilesHandler(dir string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		segs, err := listSegments(dir)
		if err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]any{"error": err.Error()})
			return
		}
		// Present newest-first.
		for i, j := 0, len(segs)-1; i < j; i, j = i+1, j-1 {
			segs[i], segs[j] = segs[j], segs[i]
		}
		writeJSON(w, http.StatusOK, map[string]any{"items": segs, "count": len(segs)})
	}
}

// parseTimeParam accepts an RFC3339 timestamp or a Unix-seconds integer.
// Returns the zero time when v is empty.
func parseTimeParam(v string) (time.Time, bool) {
	v = strings.TrimSpace(v)
	if v == "" {
		return time.Time{}, true
	}
	if t, err := time.Parse(time.RFC3339, v); err == nil {
		return t, true
	}
	if n, err := strconv.ParseInt(v, 10, 64); err == nil {
		return time.Unix(n, 0), true
	}
	return time.Time{}, false
}

// pcapExtractHandler filters every segment by the requested IP and streams a
// downloadable .pcap of the matching packets.
//
// Query params:
//
//	ip       (required) IPv4/IPv6 to match on either src or dst
//	since    (optional) RFC3339 or unix-seconds lower bound (inclusive)
//	until    (optional) RFC3339 or unix-seconds upper bound (exclusive)
//	limit_mb (optional) cap on the produced file; defaults to maxExtractMB
func pcapExtractHandler(dir string, maxExtractMB int) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		ipStr := strings.TrimSpace(r.URL.Query().Get("ip"))
		target := net.ParseIP(ipStr)
		if target == nil {
			http.Error(w, "missing or invalid ip parameter", http.StatusBadRequest)
			return
		}
		since, ok1 := parseTimeParam(r.URL.Query().Get("since"))
		until, ok2 := parseTimeParam(r.URL.Query().Get("until"))
		if !ok1 || !ok2 {
			http.Error(w, "invalid since/until (use RFC3339 or unix seconds)", http.StatusBadRequest)
			return
		}

		limitMB := maxExtractMB
		if v := r.URL.Query().Get("limit_mb"); v != "" {
			if n, err := strconv.Atoi(v); err == nil && n > 0 {
				limitMB = n
			}
		}
		if limitMB <= 0 {
			limitMB = 200
		}
		limitBytes := int64(limitMB) * 1024 * 1024

		segs, err := listSegments(dir)
		if err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
		if len(segs) == 0 {
			if strings.TrimSpace(dir) == "" {
				http.Error(w, "全流量存储未配置 (pcap.dir 为空)", http.StatusNotFound)
			} else {
				http.Error(w, "全流量存储目录为空，尚无 PCAP 段文件", http.StatusNotFound)
			}
			return
		}

		// Stream the result as an attachment. We set headers before writing
		// any body; on a mid-stream read error we can only stop (the client
		// still gets a valid-but-truncated pcap).
		fname := fmt.Sprintf("netsentry-%s-%d.pcap", sanitizeIP(ipStr), time.Now().Unix())
		w.Header().Set("Content-Type", "application/vnd.tcpdump.pcap")
		w.Header().Set("Content-Disposition", "attachment; filename=\""+fname+"\"")

		pw := pcapgo.NewWriter(w)
		// snaplen 262144 covers jumbo; linktype Ethernet matches capture.
		if err := pw.WriteFileHeader(262144, layers.LinkTypeEthernet); err != nil {
			return
		}

		var written int64 = 24 // global header already emitted
		var matched int
	segLoop:
		for _, s := range segs {
			f, err := os.Open(s.fullPath)
			if err != nil {
				continue
			}
			reader, err := pcapgo.NewReader(f)
			if err != nil {
				f.Close()
				continue
			}
			for {
				data, ci, err := reader.ReadPacketData()
				if err != nil {
					break // EOF or truncated trailing record (.active) → next segment
				}
				if !since.IsZero() && ci.Timestamp.Before(since) {
					continue
				}
				if !until.IsZero() && !ci.Timestamp.Before(until) {
					continue
				}
				if !packetMatchesIP(data, target) {
					continue
				}
				if err := pw.WritePacket(ci, data); err != nil {
					f.Close()
					break segLoop
				}
				written += int64(16 + len(data))
				matched++
				if written >= limitBytes {
					f.Close()
					break segLoop
				}
			}
			f.Close()
		}
		// Nothing else to do; trailer-less pcap is complete as written.
		_ = matched
	}
}

// packetMatchesIP decodes the Ethernet frame lazily and reports whether the
// network-layer src or dst equals target. Non-IP frames never match.
func packetMatchesIP(data []byte, target net.IP) bool {
	pkt := gopacket.NewPacket(data, layers.LinkTypeEthernet, gopacket.DecodeOptions{
		Lazy:   true,
		NoCopy: true,
	})
	nl := pkt.NetworkLayer()
	if nl == nil {
		return false
	}
	src, dst := nl.NetworkFlow().Endpoints()
	return net.IP(src.Raw()).Equal(target) || net.IP(dst.Raw()).Equal(target)
}

// sanitizeIP makes an IP safe for use in a download filename.
func sanitizeIP(ip string) string {
	return strings.NewReplacer(":", "_", "/", "_", ".", "-").Replace(ip)
}

// ─── Five-tuple session extraction (Arkime-style offset index) ──────────────

// idxRecordLen is the fixed size of one .idx record written by the capture
// (probe/capture/src/pcap.rs): flow_hash u64 | offset u64 | ts_ns u64 |
// caplen u32 | pad u32. All little-endian.
const idxRecordLen = 32

// pcapRecordHeaderLen is the libpcap per-packet record header size.
const pcapRecordHeaderLen = 16

// idxPathFor maps a segment file path to its sidecar index path. The index is
// always named after the *sealed* segment name + ".idx" (the capture drops the
// ".active" suffix when deriving it), so both sealed and in-progress segments
// resolve to the same .idx.
func idxPathFor(segFullPath string) string {
	return strings.TrimSuffix(segFullPath, ".active") + ".idx"
}

// idxMatch is one packet selected from the index for the requested session.
type idxMatch struct {
	seg    string
	offset int64
	tsNs   uint64
}

// pcapSessionHandler extracts every packet of a session (matched by the
// capture-side flow_hash, both directions) and streams a downloadable .pcap.
// It uses the per-segment .idx files to seek directly to matching packets
// instead of scanning whole segments.
//
// Query params:
//
//	src_ip, dst_ip   (required) session endpoints
//	src_port,dst_port(optional) default 0 (e.g. ICMP)
//	proto            (optional) name (TCP/UDP/ICMP/ICMPv6) or number; default TCP
//	bidir            (optional) "0" to match only src→dst; default both directions
//	since, until     (optional) RFC3339 or unix-seconds time bounds
//	limit_mb         (optional) cap on produced file; defaults to maxExtractMB
func pcapSessionHandler(dir string, maxExtractMB int, mf manifest.ManifestStore) http.HandlerFunc {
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
			http.Error(w, "invalid proto (use TCP/UDP/ICMP/ICMPv6 or a number)", http.StatusBadRequest)
			return
		}
		srcPort := parsePortParam(q.Get("src_port"))
		dstPort := parsePortParam(q.Get("dst_port"))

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

		// Target flow_hash set: forward + (by default) reverse direction.
		hashes := map[uint64]bool{
			flowHash(srcIP16, dstIP16, srcPort, dstPort, proto): true,
		}
		if q.Get("bidir") != "0" {
			hashes[flowHash(dstIP16, srcIP16, dstPort, srcPort, proto)] = true
		}

		// IP pair for collision-guard verification. Parse the original query
		// strings (NOT the five-tuple 16-byte layout, which net.IP would
		// misinterpret as IPv6 for v4 addresses).
		srcIP := net.ParseIP(strings.TrimSpace(q.Get("src_ip")))
		dstIP := net.ParseIP(strings.TrimSpace(q.Get("dst_ip")))

		// Use manifest for time-based segment pruning when available.
		segs, err := manifestAwareSegments(dir, mf, int64(sinceNs), int64(untilNs))
		if err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
		if len(segs) == 0 {
			http.Error(w, "该时间范围内无 PCAP 数据（已被轮转清理或超出存储保留时间）", http.StatusNotFound)
			return
		}

		// Collect matching packet positions from every segment's .idx.
		var matches []idxMatch
		for _, s := range segs {
			idxData, err := os.ReadFile(idxPathFor(s.fullPath))
			if err != nil {
				continue // no index for this segment → skip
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
		// Chronological order across segments/workers.
		sort.Slice(matches, func(i, j int) bool { return matches[i].tsNs < matches[j].tsNs })

		fname := fmt.Sprintf("netsentry-session-%s-%s-%d.pcap",
			sanitizeIP(q.Get("src_ip")), sanitizeIP(q.Get("dst_ip")), time.Now().Unix())
		w.Header().Set("Content-Type", "application/vnd.tcpdump.pcap")
		w.Header().Set("Content-Disposition", "attachment; filename=\""+fname+"\"")

		pw := pcapgo.NewWriter(w)
		if err := pw.WriteFileHeader(262144, layers.LinkTypeEthernet); err != nil {
			return
		}

		// Cache open segment files across packets.
		open := make(map[string]*os.File)
		defer func() {
			for _, f := range open {
				f.Close()
			}
		}()

		var written int64 = 24 // global header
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
			// libpcap record header is written in native (little-endian on
			// x86) byte order by the capture; agent runs on the same host.
			tsSec := binary.LittleEndian.Uint32(hdr[0:4])
			tsUsec := binary.LittleEndian.Uint32(hdr[4:8])
			inclLen := binary.LittleEndian.Uint32(hdr[8:12])
			origLen := binary.LittleEndian.Uint32(hdr[12:16])
			if inclLen == 0 || inclLen > 262144 {
				continue // corrupt/garbage offset → skip defensively
			}
			payload := make([]byte, inclLen)
			if _, err := f.ReadAt(payload, m.offset+pcapRecordHeaderLen); err != nil {
				continue
			}
			// Collision guard: flow_hash is 64-bit so collisions are
			// astronomically rare, but verify the IP pair anyway.
			if !packetMatchesIPPair(payload, srcIP, dstIP) {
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

// pcapSessionsHandler is the batch sibling of pcapSessionHandler: it extracts
// the union of several sessions (each a five-tuple) into one merged .pcap.
// This backs the forensic "Hunt" page where the analyst filters metadata in
// ClickHouse and then pulls full traffic for the selected rows at once.
//
// Sessions are passed as repeated `s` query params (so the download stays a
// plain streamed <a href>, no in-browser buffering):
//
//	s=<src_ip>,<dst_ip>,<src_port>,<dst_port>,<proto>   (repeatable, ≤ maxSessions)
//	bidir         (optional) "0" to match only src→dst; default both directions
//	since, until  (optional) RFC3339 or unix-seconds time bounds
//	limit_mb      (optional) cap on produced file; defaults to maxExtractMB
//
// Every requested session contributes its forward (+reverse) flow_hash to a
// single set; the index is scanned once and matching packets are merged in
// chronological order. A per-packet collision guard verifies the frame's IP
// pair belongs to one of the requested sessions.
func pcapSessionsHandler(dir string, maxExtractMB int, mf manifest.ManifestStore) http.HandlerFunc {
	const maxSessions = 500
	return func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		specs := q["s"]
		if len(specs) == 0 {
			http.Error(w, "missing session params (use ?s=src,dst,sport,dport,proto)", http.StatusBadRequest)
			return
		}
		if len(specs) > maxSessions {
			http.Error(w, fmt.Sprintf("too many sessions (max %d)", maxSessions), http.StatusBadRequest)
			return
		}
		bidir := q.Get("bidir") != "0"

		hashes := make(map[uint64]bool, len(specs)*2)
		pairs := make(map[string]bool, len(specs))
		for _, spec := range specs {
			parts := strings.Split(spec, ",")
			if len(parts) != 5 {
				http.Error(w, "bad session spec (want src,dst,sport,dport,proto): "+spec, http.StatusBadRequest)
				return
			}
			srcIP16, ok1 := ipTo16(parts[0])
			dstIP16, ok2 := ipTo16(parts[1])
			if !ok1 || !ok2 {
				http.Error(w, "invalid ip in session spec: "+spec, http.StatusBadRequest)
				return
			}
			protoStr := strings.TrimSpace(parts[4])
			if protoStr == "" {
				protoStr = "TCP"
			}
			proto, okp := protoNumber(protoStr)
			if !okp {
				http.Error(w, "invalid proto in session spec: "+spec, http.StatusBadRequest)
				return
			}
			srcPort := parsePortParam(parts[2])
			dstPort := parsePortParam(parts[3])
			hashes[flowHash(srcIP16, dstIP16, srcPort, dstPort, proto)] = true
			if bidir {
				hashes[flowHash(dstIP16, srcIP16, dstPort, srcPort, proto)] = true
			}
			pairs[ipPairKey(net.ParseIP(strings.TrimSpace(parts[0])), net.ParseIP(strings.TrimSpace(parts[1])))] = true
		}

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

		// Use manifest for time-based segment pruning when available.
		segs, err := manifestAwareSegments(dir, mf, int64(sinceNs), int64(untilNs))
		if err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
		if len(segs) == 0 {
			http.Error(w, "该时间范围内无 PCAP 数据（已被轮转清理或超出存储保留时间）", http.StatusNotFound)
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
		sort.Slice(matches, func(i, j int) bool { return matches[i].tsNs < matches[j].tsNs })

		fname := fmt.Sprintf("netsentry-hunt-%dsess-%d.pcap", len(specs), time.Now().Unix())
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
			if !packetMatchesAnyPair(payload, pairs) {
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

// ipPairKey returns a direction-independent key for an {a,b} IP pair, used to
// verify a matched packet belongs to one of the requested sessions.
func ipPairKey(a, b net.IP) string {
	a16, b16 := a.To16(), b.To16()
	if a16 == nil || b16 == nil {
		return ""
	}
	if string(a16) <= string(b16) {
		return string(a16) + string(b16)
	}
	return string(b16) + string(a16)
}

// packetMatchesAnyPair reports whether the frame's network endpoints form one
// of the requested {src,dst} pairs (either direction). Non-IP frames never match.
func packetMatchesAnyPair(data []byte, pairs map[string]bool) bool {
	pkt := gopacket.NewPacket(data, layers.LinkTypeEthernet, gopacket.DecodeOptions{
		Lazy:   true,
		NoCopy: true,
	})
	nl := pkt.NetworkLayer()
	if nl == nil {
		return false
	}
	src, dst := nl.NetworkFlow().Endpoints()
	return pairs[ipPairKey(net.IP(src.Raw()), net.IP(dst.Raw()))]
}

// parsePortParam parses a port number, returning 0 on empty/invalid.
func parsePortParam(v string) uint16 {
	n, err := strconv.ParseUint(strings.TrimSpace(v), 10, 16)
	if err != nil {
		return 0
	}
	return uint16(n)
}

// packetMatchesIPPair reports whether the frame's network endpoints are exactly
// the {a,b} pair (in either direction). Non-IP frames never match.
func packetMatchesIPPair(data []byte, a, b net.IP) bool {
	pkt := gopacket.NewPacket(data, layers.LinkTypeEthernet, gopacket.DecodeOptions{
		Lazy:   true,
		NoCopy: true,
	})
	nl := pkt.NetworkLayer()
	if nl == nil {
		return false
	}
	src, dst := nl.NetworkFlow().Endpoints()
	s := net.IP(src.Raw()).To16()
	d := net.IP(dst.Raw()).To16()
	a16, b16 := a.To16(), b.To16()
	return (s.Equal(a16) && d.Equal(b16)) || (s.Equal(b16) && d.Equal(a16))
}

// manifestAwareSegments returns a list of pcapSegments to scan. When the
// manifest is available and time bounds are provided, it uses the manifest's
// time-range index to prune segments that cannot contain relevant packets.
// This avoids reading .idx files for segments entirely outside the window.
// Falls back to listSegments(dir) when the manifest is nil or no time
// bounds are specified.
func manifestAwareSegments(dir string, mf manifest.ManifestStore, sinceNs, untilNs int64) ([]pcapSegment, error) {
	// Fallback: manifest unavailable or no time constraints → scan all.
	if mf == nil || (sinceNs == 0 && untilNs == 0) {
		return listSegments(dir)
	}

	// Use manifest to get only overlapping segments.
	msSegs := mf.SegmentsInRange(sinceNs, untilNs)
	if len(msSegs) == 0 {
		// Manifest has no matching segments — but it might not have
		// registered all segments yet (race at startup). Fall back.
		if mf.Count() == 0 {
			return listSegments(dir)
		}
		return nil, nil
	}

	segs := make([]pcapSegment, 0, len(msSegs))
	for _, ms := range msSegs {
		segs = append(segs, pcapSegment{
			Name:     ms.Name,
			Bytes:    ms.Bytes,
			ModTime:  time.Unix(ms.SealedAt, 0).UTC().Format(time.RFC3339),
			modUnix:  ms.SealedAt,
			Sealed:   true,
			fullPath: ms.Path,
		})
	}
	return segs, nil
}
