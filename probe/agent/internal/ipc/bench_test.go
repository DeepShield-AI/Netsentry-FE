package ipc

import (
	"context"
	"path/filepath"
	"runtime"
	"sync/atomic"
	"testing"
	"time"
)

// BenchmarkPopSingleProducer measures raw Ring.Pop() throughput with one
// producer goroutine and one consumer goroutine.
//
// Target: ≥ 5 Mpps per Reader pump (capture single-worker capacity at 10G).
// On modern x86_64 we expect 10-20 Mpps in pure-memory mode.
func BenchmarkPopSingleProducer(b *testing.B) {
	dir := b.TempDir()
	path := filepath.Join(dir, "cap-w0.ring")

	const capacity = 4096
	const slotSize = 256

	prod := createRing(b, path, capacity, slotSize)
	defer prod.close()

	ring, err := OpenRing(path)
	if err != nil {
		b.Fatalf("open: %v", err)
	}
	defer ring.Close()

	// Minimal Heartbeat-sized frame (32 hdr + 48 hb = 80 bytes)
	frame := buildHeartbeatFrame(0, 0)

	stopProducer := make(chan struct{})
	var produced atomic.Uint64
	go func() {
		for {
			select {
			case <-stopProducer:
				return
			default:
				if prod.push(frame) {
					produced.Add(1)
				}
			}
		}
	}()

	b.ResetTimer()
	consumed := 0
	for consumed < b.N {
		if _, ok := ring.Pop(); ok {
			ring.Commit()
			consumed++
		} else {
			runtime.Gosched()
		}
	}
	b.StopTimer()
	close(stopProducer)

	b.ReportMetric(float64(consumed)/b.Elapsed().Seconds()/1e6, "Mpps")
	b.ReportMetric(float64(consumed*len(frame))/b.Elapsed().Seconds()/(1<<30)*8, "Gbps_wire")
}

// BenchmarkReaderEndToEnd measures full Reader → Handler dispatch throughput
// for Packet frames (the dominant workload at 10G).
func BenchmarkReaderEndToEnd(b *testing.B) {
	dir := b.TempDir()
	path := filepath.Join(dir, "cap-w0.ring")

	const capacity = 8192
	const slotSize = 2048

	prod := createRing(b, path, capacity, slotSize)
	defer prod.close()

	// 1500-byte packet (full MTU) — worst case for memcpy
	rawPkt := make([]byte, 1500)
	for i := range rawPkt {
		rawPkt[i] = byte(i)
	}
	frame := buildPacketFrame(12345, 80, rawPkt)

	h := &benchHandler{}
	r := New(Config{
		ShmDir:         dir,
		PollIdle:       10 * time.Microsecond,
		RescanInterval: 10 * time.Second,
	}, h)

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go func() { _ = r.Start(ctx) }()
	time.Sleep(50 * time.Millisecond) // let reader attach

	stopProducer := make(chan struct{})
	go func() {
		for {
			select {
			case <-stopProducer:
				return
			default:
				prod.push(frame)
			}
		}
	}()

	b.ResetTimer()
	deadline := time.Now().Add(time.Duration(b.N/1000) * time.Millisecond)
	if deadline.Before(time.Now().Add(100 * time.Millisecond)) {
		deadline = time.Now().Add(500 * time.Millisecond)
	}
	for h.packets.Load() < uint64(b.N) && time.Now().Before(deadline) {
		runtime.Gosched()
	}
	b.StopTimer()
	close(stopProducer)

	got := int(h.packets.Load())
	if got == 0 {
		b.Fatal("no packets delivered")
	}
	b.ReportMetric(float64(got)/b.Elapsed().Seconds()/1e6, "Mpps_e2e")
	b.ReportMetric(float64(got*1500)/b.Elapsed().Seconds()/(1<<30)*8, "Gbps_wire")
}

// ───── helpers (avoid pulling test producer into prod code) ─────────────

type benchHandler struct {
	packets atomic.Uint64
}

func (h *benchHandler) OnPacket(_ PacketFrame)             { h.packets.Add(1) }
func (h *benchHandler) OnFlowSnapshot(_ FlowSnapshotFrame) {}
func (h *benchHandler) OnHeartbeat(_ HeartbeatFrame)       {}
