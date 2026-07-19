package flowfeat

import (
	"encoding/json"
	"math"
	"testing"
)

func TestAccumulator_BasicTCPFlow(t *testing.T) {
	cfg := DefaultConfig()
	cfg.FFTTopN = 5

	// Simulate a simple TCP flow: SYN, SYN-ACK, data, FIN
	pi := &PacketInfo{
		TsNs:     1_000_000_000, // 1s
		FlowHash: 0xDEADBEEF,
		SrcIP:    "10.0.0.1",
		DstIP:    "10.0.0.2",
		SrcPort:  12345,
		DstPort:  80,
		Protocol: 6,
		OrigLen:  60,
		TCPFlags: tcpSYN,
		TCPSeq:   100,
	}

	acc := NewAccumulator(0xDEADBEEF, pi, cfg)
	acc.Observe(pi) // SYN

	// SYN-ACK (from responder)
	pi2 := &PacketInfo{
		TsNs:     1_001_000_000, // +1ms
		FlowHash: 0xDEADBEEF,
		SrcIP:    "10.0.0.2",
		DstIP:    "10.0.0.1",
		SrcPort:  80,
		DstPort:  12345,
		Protocol: 6,
		OrigLen:  60,
		TCPFlags: tcpSYN | tcpACK,
		TCPSeq:   200,
		TCPAck:   101,
	}
	acc.Observe(pi2)

	// Data from client
	pi3 := &PacketInfo{
		TsNs:       1_002_000_000,
		FlowHash:   0xDEADBEEF,
		SrcIP:      "10.0.0.1",
		DstIP:      "10.0.0.2",
		SrcPort:    12345,
		DstPort:    80,
		Protocol:   6,
		OrigLen:    1500,
		PayloadLen: 1400,
		TCPFlags:   tcpACK | tcpPSH,
		TCPSeq:     101,
		TCPAck:     201,
	}
	acc.Observe(pi3)

	// FIN from client
	pi4 := &PacketInfo{
		TsNs:     1_100_000_000, // +100ms
		FlowHash: 0xDEADBEEF,
		SrcIP:    "10.0.0.1",
		DstIP:    "10.0.0.2",
		SrcPort:  12345,
		DstPort:  80,
		Protocol: 6,
		OrigLen:  60,
		TCPFlags: tcpACK | tcpFIN,
		TCPSeq:   1501,
		TCPAck:   201,
	}
	acc.Observe(pi4)

	if !acc.IsClosed() {
		t.Error("flow should be closed after FIN")
	}

	ff := acc.Finalize()

	// Basic checks
	if ff.FlowHash != 0xDEADBEEF {
		t.Errorf("FlowHash = %x, want 0xDEADBEEF", ff.FlowHash)
	}
	if ff.SrcIP != "10.0.0.1" || ff.DstIP != "10.0.0.2" {
		t.Errorf("IPs = %s/%s, want 10.0.0.1/10.0.0.2", ff.SrcIP, ff.DstIP)
	}
	if ff.SrcPort != 12345 || ff.DstPort != 80 {
		t.Errorf("ports = %d/%d, want 12345/80", ff.SrcPort, ff.DstPort)
	}
	if ff.Protocol != "TCP" {
		t.Errorf("protocol = %s, want TCP", ff.Protocol)
	}

	// Upstream: SYN + data + FIN = 3 packets
	if ff.UpPkts != 3 {
		t.Errorf("UpPkts = %d, want 3", ff.UpPkts)
	}
	// Downstream: SYN-ACK = 1 packet
	if ff.DownPkts != 1 {
		t.Errorf("DownPkts = %d, want 1", ff.DownPkts)
	}

	if ff.Service != "http" {
		t.Errorf("Service = %s, want http", ff.Service)
	}

	// Duration should be ~100ms (100_000_000ns / 1e9 = 0.1s)
	if math.Abs(ff.Duration-0.1) > 0.001 {
		t.Errorf("Duration = %f, want ≈0.1", ff.Duration)
	}

	// ConnState should be SF (SYN + SYN-ACK + FIN, no RST)
	if ff.ConnState != "SF" {
		t.Errorf("ConnState = %s, want SF", ff.ConnState)
	}

	// Features JSON should be parseable
	var features map[string]any
	if err := json.Unmarshal([]byte(ff.Features), &features); err != nil {
		t.Fatalf("Features JSON parse error: %v", err)
	}
	if features["proto"] != "tcp" {
		t.Errorf("features.proto = %v, want tcp", features["proto"])
	}

	// SegFile should indicate online extraction
	if ff.SegFile != "online" {
		t.Errorf("SegFile = %s, want online", ff.SegFile)
	}
}

func TestAccumulator_UDPFlow(t *testing.T) {
	cfg := DefaultConfig()

	pi := &PacketInfo{
		TsNs:       1_000_000_000,
		FlowHash:   0xCAFE,
		SrcIP:      "10.0.0.1",
		DstIP:      "8.8.8.8",
		SrcPort:    5000,
		DstPort:    53,
		Protocol:   17,
		OrigLen:    100,
		PayloadLen: 60,
	}

	acc := NewAccumulator(0xCAFE, pi, cfg)
	acc.Observe(pi)

	// Response
	pi2 := &PacketInfo{
		TsNs:       1_001_000_000,
		FlowHash:   0xCAFE,
		SrcIP:      "8.8.8.8",
		DstIP:      "10.0.0.1",
		SrcPort:    53,
		DstPort:    5000,
		Protocol:   17,
		OrigLen:    500,
		PayloadLen: 460,
	}
	acc.Observe(pi2)

	// UDP flows never close via flags
	if acc.IsClosed() {
		t.Error("UDP flow should not be closed via flags")
	}

	ff := acc.Finalize()
	if ff.Protocol != "UDP" {
		t.Errorf("protocol = %s, want UDP", ff.Protocol)
	}
	if ff.Service != "dns" {
		t.Errorf("service = %s, want dns", ff.Service)
	}
	if ff.UpPkts != 1 || ff.DownPkts != 1 {
		t.Errorf("pkts = %d/%d, want 1/1", ff.UpPkts, ff.DownPkts)
	}
}

func TestAccumulator_RST(t *testing.T) {
	cfg := DefaultConfig()

	pi := &PacketInfo{
		TsNs:     1_000_000_000,
		FlowHash: 0x1234,
		SrcIP:    "10.0.0.1",
		DstIP:    "10.0.0.2",
		SrcPort:  12345,
		DstPort:  443,
		Protocol: 6,
		OrigLen:  60,
		TCPFlags: tcpSYN,
	}
	acc := NewAccumulator(0x1234, pi, cfg)
	acc.Observe(pi)

	// RST from responder
	pi2 := &PacketInfo{
		TsNs:     1_001_000_000,
		FlowHash: 0x1234,
		SrcIP:    "10.0.0.2",
		DstIP:    "10.0.0.1",
		SrcPort:  443,
		DstPort:  12345,
		Protocol: 6,
		OrigLen:  60,
		TCPFlags: tcpRST | tcpACK,
	}
	acc.Observe(pi2)

	if !acc.IsClosed() {
		t.Error("flow should be closed after RST")
	}
	ff := acc.Finalize()
	if ff.ConnState != "REJ" {
		t.Errorf("ConnState = %s, want REJ", ff.ConnState)
	}
}
