package mazu

import (
	"context"
	"fmt"
	"math"
	"math/rand"
	"net"
	"sync"
	"sync/atomic"
	"time"
)

// Engine ties Collector → window stats extraction → uplink upload.
// In the hybrid architecture, the agent only collects flow digests and
// computes feature vectors (FFT + stats80). The heavy inference (AE+OCSVM)
// is delegated to the DeepShield Server which bills per-window tokens.
type Engine struct {
	cfg *Config

	col *Collector
	rnd *rand.Rand

	sampleFlows int
	decayAlpha  float64

	mu        sync.Mutex
	histPrime []float64

	// Pending window data for server upload
	pendingMu   sync.Mutex
	pendingData *WindowData

	lastSummary atomic.Value // string
}

// WindowData is the feature payload extracted from one detection window.
// It is uploaded to the server for AE+OCSVM inference.
type WindowData struct {
	AgentID   uint32                            `json:"agent_id"`
	Timestamp string                            `json:"timestamp"`
	WindowSec float64                           `json:"window_sec"`
	Sequences [][matrixRows][matrixCols]float32 `json:"sequences"`
	Stats80   []float64                         `json:"stats_80"`
	FlowCount int                               `json:"flow_count"`
}

func NewEngine(cfg *Config) *Engine {
	sf := cfg.MazuSampleFlows
	if sf <= 0 {
		sf = 50
	}
	da := cfg.MazuDecayAlpha
	if da <= 0 || da >= 1 {
		da = 0.7
	}
	return &Engine{
		cfg:         cfg,
		col:         NewCollector(),
		rnd:         rand.New(rand.NewSource(time.Now().UnixNano())),
		sampleFlows: sf,
		decayAlpha:  da,
	}
}

func (e *Engine) OnPacket(packetData []byte, ts time.Time) {
	e.col.OnPacket(packetData, ts)
}

// OnMeta is the fast-path counterpart to OnPacket that takes pre-parsed
// metadata (from the IPC PacketFrame) instead of a raw Ethernet frame.
// Callers should prefer this on the hot path to avoid gopacket allocations.
func (e *Engine) OnMeta(
	srcIP, dstIP []byte,
	proto uint8,
	srcPort, dstPort uint16,
	pktLen uint32,
	payloadLen uint16,
	tcpFlags uint8,
	ts time.Time,
) {
	e.col.OnMeta(net.IP(srcIP), net.IP(dstIP), proto, srcPort, dstPort, pktLen, payloadLen, tcpFlags, ts)
}

// RunWindow extracts features from the current window and prepares
// them for server upload. The heavy inference is done server-side.
func (e *Engine) RunWindow(_ context.Context) {
	winSec := e.cfg.GetMazuWindowSecFloat()

	digs := e.col.SnapshotDigests()
	ts := time.Now().Format(time.RFC3339)

	if len(digs) == 0 {
		e.col.Reset()
		e.lastSummary.Store(fmt.Sprintf("%s empty_window", ts))
		return
	}

	// Sample digests
	sampledDigests := sampleDigests(digs, e.sampleFlows, e.rnd)

	// Build 5×5 FVG matrices (FFT feature extraction — lightweight)
	matrices := e.col.SequenceMatrices(sampledDigests)

	// Build raw stats and compute stats80 (EWMA windowed features)
	batchRaw := make([][]float64, len(sampledDigests))
	for i := range sampledDigests {
		batchRaw[i] = e.col.StatsRawForDigest(sampledDigests[i])
	}

	hist := e.copyHist()
	stats80, newHist := windowStats80(batchRaw, winSec, e.decayAlpha, hist)
	e.setHist(newHist)

	// Reset collector for next window
	e.col.Reset()

	if len(stats80) != stats80Dim {
		e.lastSummary.Store(fmt.Sprintf("%s stats80_dim_mismatch=%d", ts, len(stats80)))
		return
	}

	// Store pending window data for server upload
	wd := &WindowData{
		Timestamp: ts,
		WindowSec: winSec,
		Sequences: matrices,
		Stats80:   stats80,
		FlowCount: len(sampledDigests),
	}
	e.pendingMu.Lock()
	e.pendingData = wd
	e.pendingMu.Unlock()

	e.lastSummary.Store(fmt.Sprintf("%s extracted flows=%d pending_upload", ts, len(sampledDigests)))
}

// TakePendingWindow atomically retrieves and clears the pending window data.
// Returns nil if no data is pending.
func (e *Engine) TakePendingWindow() *WindowData {
	e.pendingMu.Lock()
	wd := e.pendingData
	e.pendingData = nil
	e.pendingMu.Unlock()
	return wd
}

func (e *Engine) copyHist() []float64 {
	e.mu.Lock()
	defer e.mu.Unlock()
	if len(e.histPrime) == 0 {
		return nil
	}
	return append([]float64(nil), e.histPrime...)
}

func (e *Engine) setHist(h []float64) {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.histPrime = h
}

func (e *Engine) LastSummary() string {
	v := e.lastSummary.Load()
	if v == nil {
		return ""
	}
	s, _ := v.(string)
	return s
}

func sampleDigests(d []digest, k int, rnd *rand.Rand) []digest {
	if len(d) == 0 || k <= 0 {
		return nil
	}
	if len(d) >= k {
		cp := append([]digest(nil), d...)
		rnd.Shuffle(len(cp), func(i, j int) { cp[i], cp[j] = cp[j], cp[i] })
		return cp[:k]
	}
	out := make([]digest, k)
	for i := range out {
		out[i] = d[rnd.Intn(len(d))]
	}
	return out
}

func windowStats80(batchRaw [][]float64, windowSec float64, decayAlpha float64, hist []float64) ([]float64, []float64) {
	n := len(batchRaw)
	dim := statsRawDim
	g := make([]float64, dim)
	if n == 0 {
		return nil, hist
	}
	for j := 0; j < dim; j++ {
		var s float64
		for i := 0; i < n; i++ {
			s += batchRaw[i][j]
		}
		g[j] = s / float64(n)
	}
	l := make([]float64, dim)
	invW := 1.0 / windowSec
	for j := 0; j < dim; j++ {
		l[j] = g[j] * invW
	}

	newHist := hist
	if len(newHist) != dim {
		newHist = append([]float64(nil), l...)
	}
	cp := make([]float64, dim)
	for j := 0; j < dim; j++ {
		cp[j] = decayAlpha*newHist[j] + (1.0-decayAlpha)*l[j]
	}

	d := make([]float64, dim)
	for j := 0; j < dim; j++ {
		den := cp[j] + 1e-9
		d[j] = math.Abs(l[j]-cp[j]) / den
	}

	out := make([]float64, 0, stats80Dim)
	out = append(out, g...)
	out = append(out, l...)
	out = append(out, cp...)
	out = append(out, d...)
	return out, cp
}
