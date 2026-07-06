package mazu

import (
	"context"
	"errors"
	"io"
	"math/rand"
	"os"
	"time"

	"github.com/google/gopacket/pcapgo"
)

// DetectPCAPFile processes one PCAP as a single Mazu window.
func DetectPCAPFile(ctx context.Context, cfg *Config, pcapPath string, hist []float64) (verdict string, detail string, flowsSampled int, err error) {
	f, err := os.Open(pcapPath)
	if err != nil {
		return "", "", 0, err
	}
	defer f.Close()

	r, err := pcapgo.NewReader(f)
	if err != nil {
		return "", "", 0, err
	}

	col := NewCollector()
	var first, last time.Time
	set := false

	for {
		data, ci, rerr := r.ReadPacketData()
		if errors.Is(rerr, io.EOF) {
			break
		}
		if rerr != nil {
			return "", "", 0, rerr
		}
		ts := ci.Timestamp
		if !set {
			first = ts
			last = ts
			set = true
		} else {
			if ts.Before(first) {
				first = ts
			}
			if ts.After(last) {
				last = ts
			}
		}
		col.OnPacket(data, ts)
	}

	span := last.Sub(first).Seconds()
	if span <= 0 {
		span = cfg.GetMazuWindowSecFloat()
	}

	rnd := rand.New(rand.NewSource(time.Now().UnixNano()))
	v, d, _, n, ierr := InferOnce(ctx, cfg, col, rnd, hist, span)
	return v, d, n, ierr
}
