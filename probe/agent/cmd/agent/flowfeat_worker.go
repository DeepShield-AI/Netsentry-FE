package main

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"siteguard/probe/agent/internal/manifest"
	"siteguard/probe/agent/internal/store"
	"siteguard/probe/agent/pkg/model"
)

// flowfeatWorker periodically runs the vendored lzprobe flow-feature extractor
// (probe/flowfeat/, binary configured via flowfeat.bin_path) over every *new*
// sealed full-traffic PCAP segment, parses its conn.log NDJSON output, computes
// the capture-compatible flow_hash from each connection's 5-tuple, and ingests
// one model.FlowFeature per connection into the flow_features ClickHouse table.
//
// "Full batch": each tick processes ALL sealed segments not seen before (the
// processed-state file under WorkDir prevents reprocessing). Segments still
// being written by capture carry a ".active" suffix and are skipped until sealed.
type flowfeatWorker struct {
	cfg      flowfeatConfig
	pcapDir  string
	store    *store.ClickHouse
	tenantID string
	probeID  string
	log      *slog.Logger

	manifest  manifest.ManifestStore // optional: enables manifest-based scheduling (PCAP-P4)
	processed map[string]bool        // segment basename -> done
}

// flowfeatConfig is the subset of AgentConfig.Flowfeat the worker needs.
type flowfeatConfig struct {
	BinPath        string
	Interval       time.Duration
	WorkDir        string
	MaxSegsPerTick int
	UDPTimeoutS    int
	ConnTimeoutS   int
	FFTTopN        int
}

// runFlowfeatWorker blocks until ctx is cancelled, running one full batch
// immediately and then every cfg.Interval.
func runFlowfeatWorker(ctx context.Context, w *flowfeatWorker) {
	if w.cfg.Interval <= 0 {
		w.cfg.Interval = 5 * time.Minute
	}
	if err := os.MkdirAll(w.cfg.WorkDir, 0o755); err != nil {
		w.log.Error("flowfeat: cannot create work dir; worker disabled", "dir", w.cfg.WorkDir, "err", err)
		return
	}
	w.processed = w.loadState()
	w.log.Info("flowfeat: worker started",
		"interval", w.cfg.Interval, "bin", w.cfg.BinPath, "pcap_dir", w.pcapDir,
		"udp_timeout_s", w.cfg.UDPTimeoutS, "conn_timeout_s", w.cfg.ConnTimeoutS, "fft_top_n", w.cfg.FFTTopN)

	w.runBatch(ctx)
	t := time.NewTicker(w.cfg.Interval)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			w.runBatch(ctx)
		}
	}
}

// runBatch processes every new sealed segment once.
func (w *flowfeatWorker) runBatch(ctx context.Context) {
	segs, err := w.newSealedSegments()
	if err != nil {
		w.log.Error("flowfeat: scan failed", "err", err)
		return
	}
	if len(segs) == 0 {
		return
	}
	if w.cfg.MaxSegsPerTick > 0 && len(segs) > w.cfg.MaxSegsPerTick {
		segs = segs[:w.cfg.MaxSegsPerTick]
	}
	var totalConns int
	for _, seg := range segs {
		if ctx.Err() != nil {
			return
		}
		n, err := w.processSegment(ctx, seg)
		if err != nil {
			w.log.Error("flowfeat: segment failed", "seg", filepath.Base(seg), "err", err)
			continue // do not mark processed; retry next tick
		}
		w.processed[filepath.Base(seg)] = true
		totalConns += n
	}
	w.saveState()
	w.log.Info("flowfeat: batch done", "segments", len(segs), "connections", totalConns)
}

// newSealedSegments returns sealed (*.pcap, not *.pcap.active) segments
// that have not been processed yet, oldest-first. When a manifest store is
// available (PCAP-P4), it uses the manifest's segment registry instead of
// walking the filesystem.
func (w *flowfeatWorker) newSealedSegments() ([]string, error) {
	if strings.TrimSpace(w.pcapDir) == "" {
		return nil, nil
	}

	type seg struct {
		path  string
		mtime time.Time
	}
	var out []seg

	if w.manifest != nil {
		// Manifest-based scheduling (PCAP-P4): query the manifest for all
		// sealed segments, filter out already-processed ones.
		for _, s := range w.manifest.All() {
			if w.processed[s.Name] {
				continue
			}
			out = append(out, seg{path: s.Path, mtime: time.Unix(0, s.TsStart)})
		}
	} else {
		// Fallback: walk filesystem for sealed .pcap files.
		err := filepath.WalkDir(w.pcapDir, func(path string, d os.DirEntry, err error) error {
			if err != nil || d.IsDir() {
				return nil
			}
			name := d.Name()
			if !strings.HasSuffix(name, ".pcap") && !strings.HasSuffix(name, ".pcap.zst") {
				return nil
			}
			if w.processed[name] {
				return nil
			}
			info, err := d.Info()
			if err != nil {
				return nil
			}
			out = append(out, seg{path: path, mtime: info.ModTime()})
			return nil
		})
		if err != nil {
			if os.IsNotExist(err) {
				return nil, nil
			}
			return nil, err
		}
	}

	sort.Slice(out, func(i, j int) bool { return out[i].mtime.Before(out[j].mtime) })
	paths := make([]string, len(out))
	for i, s := range out {
		paths[i] = s.path
	}
	return paths, nil
}

// processSegment runs the extractor on one segment and ingests its conn.log.
func (w *flowfeatWorker) processSegment(ctx context.Context, segPath string) (int, error) {
	stem := strings.TrimSuffix(filepath.Base(segPath), ".pcap")
	outDir := filepath.Join(w.cfg.WorkDir, "out", stem)
	_ = os.RemoveAll(outDir)
	if err := os.MkdirAll(filepath.Dir(outDir), 0o755); err != nil {
		return 0, fmt.Errorf("mkdir out: %w", err)
	}
	defer os.RemoveAll(outDir)

	// siteguard-flowfeat -i <seg> -j -o <workdir>/out  →  <out>/<stem>/conn.log
	cmd := exec.CommandContext(ctx, w.cfg.BinPath, "-i", segPath, "-j", "-q", "-o", filepath.Join(w.cfg.WorkDir, "out"))
	// Hyperparameters are passed via environment so we don't depend on the
	// upstream CLI parser; the vendored main.cpp reads these (see README).
	cmd.Env = append(os.Environ(),
		fmt.Sprintf("SITEGUARD_FF_UDP_TIMEOUT=%d", w.cfg.UDPTimeoutS),
		fmt.Sprintf("SITEGUARD_FF_CONN_TIMEOUT=%d", w.cfg.ConnTimeoutS),
		fmt.Sprintf("SITEGUARD_FF_FFT_TOPN=%d", w.cfg.FFTTopN),
	)
	if out, err := cmd.CombinedOutput(); err != nil {
		return 0, fmt.Errorf("run extractor: %w (%s)", err, strings.TrimSpace(string(out)))
	}

	// The extractor names the output subdir after the input file stem; walk to
	// be resilient to that derivation and pick up every conn.log it produced.
	var count int
	walkErr := filepath.Walk(filepath.Join(w.cfg.WorkDir, "out"), func(p string, info os.FileInfo, err error) error {
		if err != nil || info.IsDir() || filepath.Base(p) != "conn.log" {
			return nil
		}
		n, ierr := w.ingestConnLog(p, filepath.Base(segPath))
		count += n
		return ierr
	})
	return count, walkErr
}

// connRecord captures the promoted fields from one lzprobe conn.log JSON line.
// The full line is preserved verbatim into FlowFeature.Features.
type connRecord struct {
	Ts                   float64 `json:"ts"`
	UID                  string  `json:"uid"`
	UpIP                 string  `json:"up_ip"`
	UpPort               uint16  `json:"up_port"`
	DownIP               string  `json:"down_ip"`
	DownPort             uint16  `json:"down_port"`
	Proto                string  `json:"proto"`
	Service              string  `json:"service"`
	ConnState            string  `json:"conn_state"`
	History              string  `json:"history"`
	Duration             float64 `json:"duration"`
	UpBytes              uint64  `json:"up_bytes"`
	DownBytes            uint64  `json:"down_bytes"`
	UpPkts               uint64  `json:"up_pkts"`
	DownPkts             uint64  `json:"down_pkts"`
	UpIatSkewness        float64 `json:"up_iat_skewness"`
	DownIatSkewness      float64 `json:"down_iat_skewness"`
	UpRttAvg             float64 `json:"up_rtt_avg"`
	DownRttAvg           float64 `json:"down_rtt_avg"`
	UpRexmtDataPkts      uint32  `json:"up_rexmt_data_pkts"`
	DownRexmtDataPkts    uint32  `json:"down_rexmt_data_pkts"`
	BulkTransTransitions uint32  `json:"bulk_trans_transitions"`
	TimeSpentInBulk      float64 `json:"time_spent_in_bulk"`
}

// ingestConnLog parses one conn.log NDJSON file and pushes a FlowFeature per line.
func (w *flowfeatWorker) ingestConnLog(path, segFile string) (int, error) {
	f, err := os.Open(path)
	if err != nil {
		return 0, err
	}
	defer f.Close()

	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 0, 64*1024), 4*1024*1024) // conn records can be a few KB
	var count int
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if line == "" {
			continue
		}
		var rec connRecord
		if err := json.Unmarshal([]byte(line), &rec); err != nil {
			w.log.Warn("flowfeat: bad conn.log line", "seg", segFile, "err", err)
			continue
		}
		ff := w.toFlowFeature(&rec, line, segFile)
		w.store.PushFlowFeature(ff)
		count++
	}
	return count, sc.Err()
}

// toFlowFeature maps a parsed conn record to a model.FlowFeature, computing the
// capture-compatible flow_hash so rows join session_flows / the .idx index.
func (w *flowfeatWorker) toFlowFeature(rec *connRecord, raw, segFile string) *model.FlowFeature {
	service := rec.Service
	if service == "-" {
		service = ""
	}

	var fh uint64
	if up, ok1 := ipTo16(rec.UpIP); ok1 {
		if down, ok2 := ipTo16(rec.DownIP); ok2 {
			if proto, ok3 := protoNumber(rec.Proto); ok3 {
				fh = flowHash(up, down, rec.UpPort, rec.DownPort, proto)
			}
		}
	}

	// ts is unix seconds with microsecond fraction.
	sec := int64(rec.Ts)
	nsec := int64(math.Round((rec.Ts - float64(sec)) * 1e9))
	ts := time.Unix(sec, nsec).UTC()

	return &model.FlowFeature{
		Timestamp:            ts,
		FlowHash:             fh,
		UID:                  rec.UID,
		SrcIP:                rec.UpIP,
		DstIP:                rec.DownIP,
		SrcPort:              rec.UpPort,
		DstPort:              rec.DownPort,
		Protocol:             strings.ToUpper(rec.Proto),
		Service:              service,
		ConnState:            rec.ConnState,
		History:              rec.History,
		Duration:             rec.Duration,
		UpBytes:              rec.UpBytes,
		DownBytes:            rec.DownBytes,
		UpPkts:               rec.UpPkts,
		DownPkts:             rec.DownPkts,
		UpIatSkewness:        rec.UpIatSkewness,
		DownIatSkewness:      rec.DownIatSkewness,
		UpRttAvg:             rec.UpRttAvg,
		DownRttAvg:           rec.DownRttAvg,
		UpRexmtDataPkts:      rec.UpRexmtDataPkts,
		DownRexmtDataPkts:    rec.DownRexmtDataPkts,
		BulkTransTransitions: rec.BulkTransTransitions,
		TimeSpentInBulk:      rec.TimeSpentInBulk,
		Features:             raw,
		SegFile:              segFile,
	}
}

// ─── processed-state persistence ────────────────────────────────────────────

func (w *flowfeatWorker) stateFile() string { return filepath.Join(w.cfg.WorkDir, "processed.json") }

func (w *flowfeatWorker) loadState() map[string]bool {
	m := map[string]bool{}
	data, err := os.ReadFile(w.stateFile())
	if err != nil {
		return m
	}
	var names []string
	if err := json.Unmarshal(data, &names); err != nil {
		return m
	}
	for _, n := range names {
		m[n] = true
	}
	return m
}

// saveState persists the processed set, pruned to segments that still exist on
// disk so the file doesn't grow unbounded as the pcap janitor deletes old ones.
func (w *flowfeatWorker) saveState() {
	present := map[string]bool{}
	_ = filepath.WalkDir(w.pcapDir, func(_ string, d os.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return nil
		}
		present[d.Name()] = true
		return nil
	})
	var names []string
	for n := range w.processed {
		if present[n] {
			names = append(names, n)
		}
	}
	w.processed = map[string]bool{}
	for _, n := range names {
		w.processed[n] = true
	}
	sort.Strings(names)
	data, err := json.Marshal(names)
	if err != nil {
		return
	}
	tmp := w.stateFile() + ".tmp"
	if err := os.WriteFile(tmp, data, 0o644); err != nil {
		w.log.Warn("flowfeat: state save failed", "err", err)
		return
	}
	_ = os.Rename(tmp, w.stateFile())
}
