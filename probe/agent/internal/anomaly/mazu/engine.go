package mazu

import (
	"context"
	"fmt"
	"log"
	"math"
	"math/rand"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
	"time"
)

// Engine ties Collector → window stats → optional Python AE+OCSVM.
type Engine struct {
	cfg *Config

	col *Collector
	rnd *rand.Rand

	python   string
	script   string
	modelDir string

	sampleFlows int
	decayAlpha  float64

	mu        sync.Mutex
	histPrime []float64

	lastSummary atomic.Value // string
}

func NewEngine(cfg *Config) *Engine {
	cwd, _ := os.Getwd()
	exeDir := ""
	if exe, err := os.Executable(); err == nil {
		exeDir = filepath.Dir(exe)
	}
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
		python:      ResolvePython(cfg.MazuPython),
		script:      ResolveDetectScript(cfg.MazuDetectScript, cwd, exeDir),
		modelDir:    ResolveModelDir(cfg.MazuModelDir, cwd, exeDir),
		sampleFlows: sf,
		decayAlpha:  da,
	}
}

func (e *Engine) OnPacket(packetData []byte, ts time.Time) {
	e.col.OnPacket(packetData, ts)
}

// RunWindow executes one detection window, then resets collector state.
func (e *Engine) RunWindow(parent context.Context) {
	winSec := e.cfg.GetMazuWindowSecFloat()
	ctx := parent
	if ctx == nil {
		ctx = context.Background()
	}

	hist := e.copyHist()
	verdict, detail, newHist, sampled, err := InferOnce(ctx, e.cfg, e.col, e.rnd, hist, winSec)

	e.setHist(newHist)
	e.col.Reset()

	ts := time.Now().Format(time.RFC3339)

	if verdict == "SKIP" && detail == "no_flow_digests" {
		e.lastSummary.Store(fmt.Sprintf("%s empty_window", ts))
		return
	}

	if e.script == "" || !fileExists(e.script) {
		log.Printf("[MAZU] detect script missing (%q); skipped inference (features computed for %d sampled flows)", e.script, sampled)
		e.lastSummary.Store(fmt.Sprintf("%s no_script flows=%d", ts, sampled))
		return
	}

	if err != nil {
		log.Printf("[MAZU] detect error: %v (%s)", err, detail)
		e.lastSummary.Store(fmt.Sprintf("%s error=%v", ts, err))
		return
	}

	log.Printf("[MAZU] verdict=%s flows_sampled=%d detail=%s", verdict, sampled, detail)
	e.lastSummary.Store(fmt.Sprintf("%s verdict=%s flows=%d %s", ts, verdict, sampled, detail))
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
