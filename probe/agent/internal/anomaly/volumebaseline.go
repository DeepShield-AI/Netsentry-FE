// volumebaseline.go: per-source-IP EWMA traffic baseline with spike
// detection.
//
// Heuristic: maintain an exponentially-weighted moving average of
// bytes/sec per source IP, sampled once per reporting tick (driven by
// the caller, typically once per second from flow snapshots). When the
// current tick's rate exceeds baseline×multiplier (and baseline has had
// time to stabilise), report a spike. This is intentionally simple and
// explainable — no ML — matching the codebase's stated design
// philosophy of small, auditable rules over black-box models.
package anomaly

import (
	"sync"
	"time"
)

// VolumeBaselineConfig controls sensitivity.
type VolumeBaselineConfig struct {
	// Alpha is the EWMA smoothing factor (0,1]. Lower = slower-adapting
	// baseline (more resistant to being "trained" by a slow ramp attack).
	Alpha float64
	// Multiplier: current rate must exceed baseline*Multiplier to trigger.
	Multiplier float64
	// MinSamples: minimum observations before a source's baseline is
	// considered stable enough to alert on (avoids false positives on
	// a brand-new source's first burst, which IS the baseline).
	MinSamples int
	// MinBaselineBps: floor under which we don't alert regardless of
	// multiplier (a jump from 10B/s to 1000B/s is not interesting).
	MinBaselineBps float64
	MaxTrackedSources int
}

// DefaultVolumeBaselineConfig: fairly conservative defaults suited to a
// campus edge — 5x baseline, needs 10 stable samples, floor 100KB/s.
func DefaultVolumeBaselineConfig() VolumeBaselineConfig {
	return VolumeBaselineConfig{
		Alpha: 0.2, Multiplier: 5.0, MinSamples: 10,
		MinBaselineBps: 100 * 1024, MaxTrackedSources: 16384,
	}
}

type srcVolState struct {
	ewma       float64
	samples    int
	lastTs     time.Time
	windowByte uint64
	alerted    bool
}

// VolumeBaseline tracks per-source bytes/sec EWMA and flags sustained
// spikes. Not concurrency-safe by construction; mutex is defense in depth.
type VolumeBaseline struct {
	mu       sync.Mutex
	cfg      VolumeBaselineConfig
	srcs     map[string]*srcVolState
	srcOrder []string
}

// NewVolumeBaseline creates a tracker.
func NewVolumeBaseline(cfg VolumeBaselineConfig) *VolumeBaseline {
	if cfg.Alpha <= 0 || cfg.Alpha > 1 {
		cfg = DefaultVolumeBaselineConfig()
	}
	if cfg.MaxTrackedSources <= 0 {
		cfg.MaxTrackedSources = 16384
	}
	return &VolumeBaseline{cfg: cfg, srcs: make(map[string]*srcVolState, 256)}
}

// AddBytes accumulates bytes for srcIP within the current unflushed tick.
// Call this as often as you like (e.g. once per flow snapshot); call
// Tick periodically (e.g. once per second) to convert accumulated bytes
// into a rate sample and check against the baseline.
func (v *VolumeBaseline) AddBytes(srcIP string, n uint64) {
	if srcIP == "" || n == 0 {
		return
	}
	v.mu.Lock()
	defer v.mu.Unlock()
	s := v.getOrCreate(srcIP)
	s.windowByte += n
}

// Tick converts each source's accumulated byte count since the last Tick
// into a bytes/sec sample (using the actual elapsed time, not an assumed
// interval, so irregular call spacing doesn't skew the rate), updates its
// EWMA baseline, and returns the set of sources currently spiking.
// Intended to be called roughly once per second from a periodic sweep.
func (v *VolumeBaseline) Tick(now time.Time) []SpikeEvent {
	v.mu.Lock()
	defer v.mu.Unlock()

	var spikes []SpikeEvent
	for ip, s := range v.srcs {
		if s.lastTs.IsZero() {
			s.lastTs = now
			continue
		}
		elapsed := now.Sub(s.lastTs).Seconds()
		if elapsed <= 0 {
			continue
		}
		rate := float64(s.windowByte) / elapsed
		s.windowByte = 0
		s.lastTs = now

		if s.samples < v.cfg.MinSamples {
			// Still warming up: fold into baseline but don't alert yet.
			s.ewma = s.ewma*float64(s.samples)/float64(s.samples+1) + rate/float64(s.samples+1)
			s.samples++
			continue
		}

		spiking := s.ewma >= v.cfg.MinBaselineBps && rate > s.ewma*v.cfg.Multiplier
		if spiking && !s.alerted {
			s.alerted = true
			spikes = append(spikes, SpikeEvent{SrcIP: ip, RateBps: rate, BaselineBps: s.ewma, Ts: now})
		} else if !spiking {
			s.alerted = false
		}

		// Update EWMA after the comparison so the spike itself doesn't
		// immediately drag the baseline up (a sustained spike would
		// still gradually raise the baseline over subsequent ticks,
		// which is intended — legitimate new-normal traffic shouldn't
		// alert forever).
		s.ewma = v.cfg.Alpha*rate + (1-v.cfg.Alpha)*s.ewma
	}
	return spikes
}

// SpikeEvent describes one detected volume anomaly.
type SpikeEvent struct {
	SrcIP       string
	RateBps     float64
	BaselineBps float64
	Ts          time.Time
}

func (v *VolumeBaseline) getOrCreate(srcIP string) *srcVolState {
	s, ok := v.srcs[srcIP]
	if ok {
		return s
	}
	if len(v.srcOrder) >= v.cfg.MaxTrackedSources {
		victim := v.srcOrder[0]
		v.srcOrder = v.srcOrder[1:]
		delete(v.srcs, victim)
	}
	s = &srcVolState{}
	v.srcs[srcIP] = s
	v.srcOrder = append(v.srcOrder, srcIP)
	return s
}

// Sweep drops sources idle for a long time (no AddBytes/Tick activity),
// bounding memory for sources that vanish entirely.
func (v *VolumeBaseline) Sweep(now time.Time, maxIdle time.Duration) {
	v.mu.Lock()
	defer v.mu.Unlock()
	for ip, s := range v.srcs {
		if !s.lastTs.IsZero() && now.Sub(s.lastTs) > maxIdle {
			delete(v.srcs, ip)
		}
	}
}
