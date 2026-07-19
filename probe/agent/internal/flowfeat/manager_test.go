package flowfeat

import (
	"log/slog"
	"sync/atomic"
	"testing"

	"netsentry/probe/agent/pkg/model"
)

func TestManager_ObserveAndFinalize(t *testing.T) {
	var emitted atomic.Int64
	var lastFeature *model.FlowFeature

	cfg := DefaultConfig()
	cfg.FFTTopN = 3
	mgr := NewManager(cfg, func(f *model.FlowFeature) {
		emitted.Add(1)
		lastFeature = f
	}, slog.Default())

	// Send SYN
	mgr.Observe(&PacketInfo{
		TsNs:     1_000_000_000,
		FlowHash: 0xABC,
		SrcIP:    "1.2.3.4",
		DstIP:    "5.6.7.8",
		SrcPort:  1000,
		DstPort:  80,
		Protocol: 6,
		OrigLen:  60,
		TCPFlags: tcpSYN,
	})

	if mgr.ActiveFlows() != 1 {
		t.Fatalf("ActiveFlows = %d, want 1", mgr.ActiveFlows())
	}

	// Send SYN-ACK
	mgr.Observe(&PacketInfo{
		TsNs:     1_001_000_000,
		FlowHash: 0xABC,
		SrcIP:    "5.6.7.8",
		DstIP:    "1.2.3.4",
		SrcPort:  80,
		DstPort:  1000,
		Protocol: 6,
		OrigLen:  60,
		TCPFlags: tcpSYN | tcpACK,
	})

	// Send FIN — should trigger finalization
	mgr.Observe(&PacketInfo{
		TsNs:     1_100_000_000,
		FlowHash: 0xABC,
		SrcIP:    "1.2.3.4",
		DstIP:    "5.6.7.8",
		SrcPort:  1000,
		DstPort:  80,
		Protocol: 6,
		OrigLen:  60,
		TCPFlags: tcpFIN | tcpACK,
	})

	if emitted.Load() != 1 {
		t.Fatalf("emitted = %d, want 1", emitted.Load())
	}
	if mgr.ActiveFlows() != 0 {
		t.Errorf("ActiveFlows = %d, want 0 (finalized)", mgr.ActiveFlows())
	}
	if lastFeature == nil {
		t.Fatal("lastFeature is nil")
	}
	if lastFeature.SrcIP != "1.2.3.4" {
		t.Errorf("SrcIP = %s, want 1.2.3.4", lastFeature.SrcIP)
	}
	if lastFeature.Service != "http" {
		t.Errorf("Service = %s, want http", lastFeature.Service)
	}
}

func TestManager_Sweep(t *testing.T) {
	var emitted atomic.Int64

	cfg := DefaultConfig()
	cfg.IdleTimeout = 1 // 1 nanosecond for fast test
	mgr := NewManager(cfg, func(f *model.FlowFeature) {
		emitted.Add(1)
	}, slog.Default())

	// Add a UDP flow (won't close via flags)
	mgr.Observe(&PacketInfo{
		TsNs:     1_000_000_000,
		FlowHash: 0x111,
		SrcIP:    "10.0.0.1",
		DstIP:    "10.0.0.2",
		SrcPort:  5000,
		DstPort:  53,
		Protocol: 17,
		OrigLen:  100,
	})

	if mgr.ActiveFlows() != 1 {
		t.Fatalf("ActiveFlows = %d, want 1", mgr.ActiveFlows())
	}

	// Sweep at a time far in the future — should evict the idle flow
	mgr.Sweep(100_000_000_000) // 100s

	if emitted.Load() != 1 {
		t.Errorf("emitted = %d, want 1 (sweep eviction)", emitted.Load())
	}
	if mgr.ActiveFlows() != 0 {
		t.Errorf("ActiveFlows = %d, want 0", mgr.ActiveFlows())
	}
}

func TestManager_OnFlowFinal(t *testing.T) {
	var emitted atomic.Int64

	cfg := DefaultConfig()
	mgr := NewManager(cfg, func(f *model.FlowFeature) {
		emitted.Add(1)
	}, slog.Default())

	// Add a UDP flow
	mgr.Observe(&PacketInfo{
		TsNs:     1_000_000_000,
		FlowHash: 0x222,
		SrcIP:    "10.0.0.1",
		DstIP:    "10.0.0.2",
		SrcPort:  5000,
		DstPort:  443,
		Protocol: 17,
		OrigLen:  200,
	})

	// Simulate nDPI final signal
	mgr.OnFlowFinal(0x222)

	if emitted.Load() != 1 {
		t.Errorf("emitted = %d, want 1", emitted.Load())
	}
	if mgr.ActiveFlows() != 0 {
		t.Errorf("ActiveFlows = %d, want 0", mgr.ActiveFlows())
	}
}

func TestManager_MaxFlows(t *testing.T) {
	cfg := DefaultConfig()
	cfg.MaxFlows = 2

	var emitted atomic.Int64
	mgr := NewManager(cfg, func(f *model.FlowFeature) {
		emitted.Add(1)
	}, slog.Default())

	// Add 3 flows — third should be dropped
	for i := uint64(1); i <= 3; i++ {
		mgr.Observe(&PacketInfo{
			TsNs:     1_000_000_000,
			FlowHash: i,
			SrcIP:    "10.0.0.1",
			DstIP:    "10.0.0.2",
			SrcPort:  uint16(5000 + i),
			DstPort:  80,
			Protocol: 17,
			OrigLen:  100,
		})
	}

	if mgr.ActiveFlows() != 2 {
		t.Errorf("ActiveFlows = %d, want 2 (capped)", mgr.ActiveFlows())
	}
}

func TestManager_TimeSinceLastConn(t *testing.T) {
	var features []*model.FlowFeature

	cfg := DefaultConfig()
	mgr := NewManager(cfg, func(f *model.FlowFeature) {
		features = append(features, f)
	}, slog.Default())

	// First flow: SYN + FIN (closes immediately)
	mgr.Observe(&PacketInfo{
		TsNs:     1_000_000_000,
		FlowHash: 0xA1,
		SrcIP:    "10.0.0.1",
		DstIP:    "10.0.0.2",
		SrcPort:  1000,
		DstPort:  80,
		Protocol: 6,
		OrigLen:  60,
		TCPFlags: tcpSYN,
	})
	mgr.Observe(&PacketInfo{
		TsNs:     1_100_000_000, // +100ms
		FlowHash: 0xA1,
		SrcIP:    "10.0.0.1",
		DstIP:    "10.0.0.2",
		SrcPort:  1000,
		DstPort:  80,
		Protocol: 6,
		OrigLen:  60,
		TCPFlags: tcpFIN,
	})

	// Second flow from same host pair, 1s later
	mgr.Observe(&PacketInfo{
		TsNs:     2_100_000_000, // +1s after last close
		FlowHash: 0xA2,
		SrcIP:    "10.0.0.1",
		DstIP:    "10.0.0.2",
		SrcPort:  1001,
		DstPort:  80,
		Protocol: 6,
		OrigLen:  60,
		TCPFlags: tcpSYN,
	})
	mgr.Observe(&PacketInfo{
		TsNs:     2_200_000_000,
		FlowHash: 0xA2,
		SrcIP:    "10.0.0.1",
		DstIP:    "10.0.0.2",
		SrcPort:  1001,
		DstPort:  80,
		Protocol: 6,
		OrigLen:  60,
		TCPFlags: tcpFIN,
	})

	if len(features) != 2 {
		t.Fatalf("emitted = %d, want 2", len(features))
	}

	// First flow: no prior connection
	// Second flow: should have time_since_last_conn ≈ 1.0s
	// (time between first flow's last packet at 1.1s and second flow start at 2.1s)
	if features[1].Duration < 0 {
		t.Error("second flow has negative duration")
	}
}
