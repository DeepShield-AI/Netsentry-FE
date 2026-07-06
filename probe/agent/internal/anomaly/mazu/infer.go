package mazu

import (
	"context"
	"fmt"
	"math/rand"
	"os"
	"path/filepath"
)

// InferOnce runs Mazu feature fusion + optional Python AE/OCSVM on the current collector state.
func InferOnce(ctx context.Context, cfg *Config, col *Collector, rnd *rand.Rand, hist []float64, windowSec float64) (verdict string, detail string, newHist []float64, sampled int, err error) {
	if cfg == nil || col == nil {
		return "SKIP", "nil_config_or_collector", hist, 0, nil
	}
	if windowSec <= 0 {
		windowSec = cfg.GetMazuWindowSecFloat()
	}
	digs := col.SnapshotDigests()
	if len(digs) == 0 {
		return "SKIP", "no_flow_digests", hist, 0, nil
	}

	sf := cfg.MazuSampleFlows
	if sf <= 0 {
		sf = 50
	}
	da := cfg.MazuDecayAlpha
	if da <= 0 || da >= 1 {
		da = 0.7
	}

	sampledDigests := sampleDigests(digs, sf, rnd)
	matrices := col.SequenceMatrices(sampledDigests)

	batchRaw := make([][]float64, len(sampledDigests))
	for i := range sampledDigests {
		batchRaw[i] = col.StatsRawForDigest(sampledDigests[i])
	}

	stats80, nh := windowStats80(batchRaw, windowSec, da, hist)

	cwd, _ := os.Getwd()
	exeDir := ""
	if exe, e := os.Executable(); e == nil {
		exeDir = filepath.Dir(exe)
	}
	python := ResolvePython(cfg.MazuPython)
	script := ResolveDetectScript(cfg.MazuDetectScript, cwd, exeDir)
	modelDir := ResolveModelDir(cfg.MazuModelDir, cwd, exeDir)

	if script == "" || !fileExists(script) {
		return "SKIP", fmt.Sprintf("no_script:%s", script), nh, len(sampledDigests), nil
	}
	if ctx == nil {
		ctx = context.Background()
	}
	v, d, err := RunDetect(ctx, python, script, modelDir, windowSec, matrices, stats80)
	if err != nil {
		return "SKIP", d, nh, len(sampledDigests), err
	}
	return v, d, nh, len(sampledDigests), nil
}
