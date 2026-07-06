// Package ipc_test contains black-box tests for the public ipc API.
// These complement the in-package tests in internal/ipc/ which exercise
// unexported helpers (atomic accessors, fast-forward semantics).
package ipc_test

import (
	"encoding/binary"
	"errors"
	"testing"

	"netsentry/probe/agent/internal/ipc"
)

// ───── Helpers (mirror what the Rust producer writes) ─────────────────

func buildHeader(t ipc.FrameType, payloadLen int, tsNs, flowHash uint64) []byte {
	b := make([]byte, ipc.FrameHeaderSize)
	binary.LittleEndian.PutUint32(b[0:4], ipc.WireMagic)
	binary.LittleEndian.PutUint16(b[4:6], ipc.WireVersion)
	binary.LittleEndian.PutUint16(b[6:8], uint16(t))
	binary.LittleEndian.PutUint32(b[8:12], 0)
	binary.LittleEndian.PutUint64(b[12:20], tsNs)
	binary.LittleEndian.PutUint32(b[20:24], uint32(payloadLen))
	binary.LittleEndian.PutUint64(b[24:32], flowHash)
	return b
}

func buildHeartbeatPayload(workerID uint32, rxPkt, rxBytes, pushed, drops, flows uint64) []byte {
	p := make([]byte, ipc.HeartbeatPayloadSize)
	binary.LittleEndian.PutUint32(p[0:4], workerID)
	// p[4:8] = pad
	binary.LittleEndian.PutUint64(p[8:16], rxPkt)
	binary.LittleEndian.PutUint64(p[16:24], rxBytes)
	binary.LittleEndian.PutUint64(p[24:32], pushed)
	binary.LittleEndian.PutUint64(p[32:40], drops)
	binary.LittleEndian.PutUint64(p[40:48], flows)
	return p
}

func buildFlowSnapshotPayload(srcPort, dstPort uint16, packets, bytes uint64) []byte {
	p := make([]byte, ipc.FlowSnapshotEntrySize)
	for i := 0; i < 16; i++ {
		p[i] = 0xAA
		p[16+i] = 0xBB
	}
	binary.LittleEndian.PutUint16(p[32:34], srcPort)
	binary.LittleEndian.PutUint16(p[34:36], dstPort)
	p[36] = 17 // UDP
	p[37] = 0  // is_v6=false
	// p[38:42] = pad
	binary.LittleEndian.PutUint64(p[42:50], packets)
	binary.LittleEndian.PutUint64(p[50:58], bytes)
	binary.LittleEndian.PutUint64(p[58:66], 1700000000000000000)
	binary.LittleEndian.PutUint64(p[66:74], 1700000001000000000)
	return p
}

// ───── DecodeHeader: validation & negative paths ──────────────────────

func TestDecodeHeader_RoundTrip(t *testing.T) {
	h := buildHeader(ipc.FrameTypeHeartbeat, 48, 999, 0xABCDEF)
	got, err := ipc.DecodeHeader(h)
	if err != nil {
		t.Fatalf("DecodeHeader: %v", err)
	}
	if got.Magic != ipc.WireMagic {
		t.Errorf("Magic=%#x", got.Magic)
	}
	if got.Type != ipc.FrameTypeHeartbeat {
		t.Errorf("Type=%v", got.Type)
	}
	if got.TsNs != 999 {
		t.Errorf("TsNs=%d", got.TsNs)
	}
	if got.PayloadLen != 48 {
		t.Errorf("PayloadLen=%d", got.PayloadLen)
	}
	if got.FlowHash != 0xABCDEF {
		t.Errorf("FlowHash=%#x", got.FlowHash)
	}
}

func TestDecodeHeader_ShortBuffer(t *testing.T) {
	short := make([]byte, ipc.FrameHeaderSize-1)
	_, err := ipc.DecodeHeader(short)
	if !errors.Is(err, ipc.ErrShortFrame) {
		t.Errorf("got %v, want ErrShortFrame", err)
	}
}

func TestDecodeHeader_BadMagic(t *testing.T) {
	h := buildHeader(ipc.FrameTypePacket, 0, 0, 0)
	// Corrupt magic
	binary.LittleEndian.PutUint32(h[0:4], 0xDEADBEEF)
	_, err := ipc.DecodeHeader(h)
	if !errors.Is(err, ipc.ErrBadMagic) {
		t.Errorf("got %v, want ErrBadMagic", err)
	}
}

func TestDecodeHeader_BadVersion(t *testing.T) {
	h := buildHeader(ipc.FrameTypePacket, 0, 0, 0)
	binary.LittleEndian.PutUint16(h[4:6], 99)
	_, err := ipc.DecodeHeader(h)
	if !errors.Is(err, ipc.ErrBadVersion) {
		t.Errorf("got %v, want ErrBadVersion", err)
	}
}

// ───── DecodePacket: bounds checks ────────────────────────────────────

func TestDecodePacket_PayloadHeaderShort(t *testing.T) {
	h := ipc.FrameHeader{Magic: ipc.WireMagic, Version: ipc.WireVersion, Type: ipc.FrameTypePacket, PayloadLen: 10}
	_, err := ipc.DecodePacket(h, make([]byte, 10))
	if !errors.Is(err, ipc.ErrPayloadShort) {
		t.Errorf("got %v, want ErrPayloadShort (need ≥ 48 bytes)", err)
	}
}

func TestDecodePacket_BytesTruncated(t *testing.T) {
	// PayloadHeader OK (48B) but CapLen says 100 bytes of raw payload follow
	// while we only provide 10 → must error.
	payload := make([]byte, ipc.PacketPayloadHeaderSize+10)
	binary.LittleEndian.PutUint32(payload[44:48], 100) // cap_len = 100
	h := ipc.FrameHeader{Magic: ipc.WireMagic, Version: ipc.WireVersion, Type: ipc.FrameTypePacket}
	_, err := ipc.DecodePacket(h, payload)
	if !errors.Is(err, ipc.ErrPayloadShort) {
		t.Errorf("got %v, want ErrPayloadShort", err)
	}
}

// ───── DecodeFlowSnapshot: round-trip + bounds ────────────────────────

func TestDecodeFlowSnapshot_RoundTrip(t *testing.T) {
	payload := buildFlowSnapshotPayload(1234, 5678, 42, 84_000)
	h := ipc.FrameHeader{TsNs: 500, FlowHash: 0xCAFE}
	f, err := ipc.DecodeFlowSnapshot(h, payload)
	if err != nil {
		t.Fatalf("decode: %v", err)
	}
	if f.SrcPort != 1234 || f.DstPort != 5678 {
		t.Errorf("ports: src=%d dst=%d", f.SrcPort, f.DstPort)
	}
	if f.Protocol != 17 || f.IsV6 {
		t.Errorf("proto/v6: %d %v", f.Protocol, f.IsV6)
	}
	if f.Packets != 42 || f.Bytes != 84_000 {
		t.Errorf("pkt/bytes: %d %d", f.Packets, f.Bytes)
	}
	if f.FirstSeenNs != 1700000000000000000 || f.LastSeenNs != 1700000001000000000 {
		t.Errorf("ts: first=%d last=%d", f.FirstSeenNs, f.LastSeenNs)
	}
	if f.TsNs != 500 || f.FlowHash != 0xCAFE {
		t.Errorf("header propagation lost")
	}
}

func TestDecodeFlowSnapshot_Short(t *testing.T) {
	short := make([]byte, ipc.FlowSnapshotEntrySize-1)
	h := ipc.FrameHeader{Magic: ipc.WireMagic, Version: ipc.WireVersionCurrent}
	_, err := ipc.DecodeFlowSnapshot(h, short)
	if !errors.Is(err, ipc.ErrPayloadShort) {
		t.Errorf("got %v", err)
	}
}

// ───── DecodeHeartbeat: round-trip + bounds ───────────────────────────

func TestDecodeHeartbeat_RoundTrip(t *testing.T) {
	payload := buildHeartbeatPayload(7, 1_000_000, 1_500_000_000, 999_999, 12, 3_141)
	h := ipc.FrameHeader{TsNs: 12345}
	hb, err := ipc.DecodeHeartbeat(h, payload)
	if err != nil {
		t.Fatalf("decode: %v", err)
	}
	if hb.WorkerID != 7 {
		t.Errorf("worker_id=%d", hb.WorkerID)
	}
	if hb.RxPackets != 1_000_000 {
		t.Errorf("rx_packets=%d", hb.RxPackets)
	}
	if hb.RxBytes != 1_500_000_000 {
		t.Errorf("rx_bytes=%d", hb.RxBytes)
	}
	if hb.IPCPushed != 999_999 {
		t.Errorf("pushed=%d", hb.IPCPushed)
	}
	if hb.IPCDrops != 12 {
		t.Errorf("drops=%d", hb.IPCDrops)
	}
	if hb.FlowCount != 3_141 {
		t.Errorf("flows=%d", hb.FlowCount)
	}
	if hb.TsNs != 12345 {
		t.Errorf("ts header lost")
	}
}

func TestDecodeHeartbeat_Short(t *testing.T) {
	short := make([]byte, ipc.HeartbeatPayloadSize-1)
	_, err := ipc.DecodeHeartbeat(ipc.FrameHeader{}, short)
	if !errors.Is(err, ipc.ErrPayloadShort) {
		t.Errorf("got %v", err)
	}
}

// ───── FrameType: string mapping (for log messages) ───────────────────

func TestFrameTypeString(t *testing.T) {
	cases := map[ipc.FrameType]string{
		ipc.FrameTypePacket:       "packet",
		ipc.FrameTypeFlowSnapshot: "flow_snapshot",
		ipc.FrameTypeHeartbeat:    "heartbeat",
		ipc.FrameType(999):        "unknown",
	}
	for ft, want := range cases {
		if got := ft.String(); got != want {
			t.Errorf("FrameType(%d).String() = %q, want %q", ft, got, want)
		}
	}
}

// ───── Backward compat: v1 frames must still decode ──────────────────

func TestDecodePacket_V1BackwardCompat(t *testing.T) {
	// Build a v1 PacketPayload (48 bytes header, no nDPI fields) + 4 raw bytes.
	payload := make([]byte, ipc.PacketPayloadHeaderSizeV1+4)
	// src/dst IP, ports, proto, is_v6, pad, orig_len, cap_len
	binary.LittleEndian.PutUint16(payload[32:34], 1234)
	binary.LittleEndian.PutUint16(payload[34:36], 5678)
	payload[36] = 6 // TCP
	binary.LittleEndian.PutUint32(payload[40:44], 1500)
	binary.LittleEndian.PutUint32(payload[44:48], 4)
	copy(payload[48:], []byte{0xAA, 0xBB, 0xCC, 0xDD})

	h := ipc.FrameHeader{Magic: ipc.WireMagic, Version: 1, Type: ipc.FrameTypePacket}
	pf, err := ipc.DecodePacket(h, payload)
	if err != nil {
		t.Fatalf("v1 decode err: %v", err)
	}
	if pf.SrcPort != 1234 || pf.DstPort != 5678 || pf.Protocol != 6 || pf.CapLen != 4 {
		t.Errorf("v1 fields wrong: %+v", pf)
	}
	if pf.MasterProto != 0 || pf.AppProto != 0 || pf.NdpiRisk != 0 {
		t.Errorf("v1 should leave nDPI fields zero, got %+v", pf)
	}
	if string(pf.Bytes) != "\xAA\xBB\xCC\xDD" {
		t.Errorf("v1 bytes payload wrong: %x", pf.Bytes)
	}
}

func TestDecodePacket_V2NdpiFields(t *testing.T) {
	payload := make([]byte, ipc.PacketPayloadHeaderSize+1)
	binary.LittleEndian.PutUint16(payload[32:34], 443)
	binary.LittleEndian.PutUint16(payload[34:36], 50000)
	payload[36] = 6
	binary.LittleEndian.PutUint32(payload[44:48], 1)
	// nDPI fields at offsets 48..64
	binary.LittleEndian.PutUint16(payload[48:50], 0x005B) // master = TLS-ish
	binary.LittleEndian.PutUint16(payload[50:52], 0x007C) // app = YouTube
	binary.LittleEndian.PutUint16(payload[52:54], 0x0001) // category = MEDIA
	binary.LittleEndian.PutUint16(payload[54:56], 0x0001) // ndpi_flags = FINAL
	binary.LittleEndian.PutUint64(payload[56:64], 0xDEAD_BEEF_CAFE_BABE)
	payload[64] = 0x55

	h := ipc.FrameHeader{Magic: ipc.WireMagic, Version: 2, Type: ipc.FrameTypePacket}
	pf, err := ipc.DecodePacket(h, payload)
	if err != nil {
		t.Fatalf("v2 decode err: %v", err)
	}
	if pf.MasterProto != 0x005B || pf.AppProto != 0x007C || pf.Category != 1 {
		t.Errorf("nDPI fields wrong: %+v", pf)
	}
	if !pf.NdpiFinal() {
		t.Errorf("expected NdpiFinal() true, got flags=%b", pf.NdpiFlags)
	}
	if pf.NdpiRisk != 0xDEAD_BEEF_CAFE_BABE {
		t.Errorf("risk wrong: %x", pf.NdpiRisk)
	}
}

// ───── Constant pinning (must equal Rust wire.rs sizes) ───────────────

func TestConstantsMatchRust(t *testing.T) {
	if ipc.FrameHeaderSize != 32 {
		t.Errorf("FrameHeaderSize=%d, want 32", ipc.FrameHeaderSize)
	}
	// v4 sizes: PacketPayload +36 (L2+L3 fields), FlowSnapshotEntry +24 (L2+L3 fields).
	if ipc.PacketPayloadHeaderSize != 100 {
		t.Errorf("PacketPayloadHeaderSize=%d, want 100 (v4)", ipc.PacketPayloadHeaderSize)
	}
	if ipc.PacketPayloadHeaderSizeV2 != 64 {
		t.Errorf("PacketPayloadHeaderSizeV2=%d, want 64", ipc.PacketPayloadHeaderSizeV2)
	}
	if ipc.PacketPayloadHeaderSizeV1 != 48 {
		t.Errorf("PacketPayloadHeaderSizeV1=%d, want 48", ipc.PacketPayloadHeaderSizeV1)
	}
	if ipc.FlowSnapshotEntrySize != 210 {
		t.Errorf("FlowSnapshotEntrySize=%d, want 210 (v4)", ipc.FlowSnapshotEntrySize)
	}
	if ipc.FlowSnapshotEntrySizeV3 != 186 {
		t.Errorf("FlowSnapshotEntrySizeV3=%d, want 186", ipc.FlowSnapshotEntrySizeV3)
	}
	if ipc.FlowSnapshotEntrySizeV2 != 90 {
		t.Errorf("FlowSnapshotEntrySizeV2=%d, want 90", ipc.FlowSnapshotEntrySizeV2)
	}
	if ipc.FlowSnapshotEntrySizeV1 != 74 {
		t.Errorf("FlowSnapshotEntrySizeV1=%d, want 74", ipc.FlowSnapshotEntrySizeV1)
	}
	if ipc.HeartbeatPayloadSize != 48 {
		t.Errorf("HeartbeatPayloadSize=%d, want 48", ipc.HeartbeatPayloadSize)
	}
	if ipc.WireMagic != 0x53474346 {
		t.Errorf("WireMagic=%#x", ipc.WireMagic)
	}
	if ipc.WireVersionCurrent != 4 {
		t.Errorf("WireVersionCurrent=%d, want 4", ipc.WireVersionCurrent)
	}
}
