package ipc

import (
	"context"
	"encoding/binary"
	"log/slog"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
	"syscall"
	"testing"
	"time"
	"unsafe"
)

// ───── Test producer: mimics the Rust capture writer at byte level ─────

type testProducer struct {
	mmap     []byte
	capacity uint64
	slotSize uint64
	mask     uint64
	write    uint64
	slots    *byte
}

func createRing(t testing.TB, path string, capacity, slotSize uint64) *testProducer {
	t.Helper()
	total := int(RingHeaderSize) + int(capacity*slotSize)
	f, err := os.OpenFile(path, os.O_RDWR|os.O_CREATE|os.O_TRUNC, 0o600)
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	if err := f.Truncate(int64(total)); err != nil {
		t.Fatalf("truncate: %v", err)
	}
	mm, err := syscall.Mmap(int(f.Fd()), 0, total,
		syscall.PROT_READ|syscall.PROT_WRITE, syscall.MAP_SHARED)
	if err != nil {
		t.Fatalf("mmap: %v", err)
	}
	_ = f.Close()

	// Write ring header (matches Rust ipc/ring.rs init).
	binary.LittleEndian.PutUint32(mm[RingHdrOffMagic:], RingMagic)
	binary.LittleEndian.PutUint32(mm[RingHdrOffVersion:], RingVersion)
	binary.LittleEndian.PutUint32(mm[RingHdrOffCapacity:], uint32(capacity))
	binary.LittleEndian.PutUint32(mm[RingHdrOffSlotSize:], uint32(slotSize))
	atomic.StoreUint64(writeIdxPtr(mm), 0)
	atomic.StoreUint64(readIdxPtr(mm), 0)
	atomic.StoreUint64(dropCountPtr(mm), 0)

	return &testProducer{
		mmap:     mm,
		capacity: capacity,
		slotSize: slotSize,
		mask:     capacity - 1,
		slots:    &mm[RingHeaderSize],
	}
}

func (p *testProducer) push(payload []byte) bool {
	w := p.write
	r := atomic.LoadUint64(readIdxPtr(p.mmap))
	if w-r >= p.capacity {
		atomic.AddUint64(dropCountPtr(p.mmap), 1)
		return false
	}
	slotIdx := w & p.mask
	slotPtr := unsafe.Add(unsafe.Pointer(p.slots), slotIdx*p.slotSize)
	*(*uint32)(slotPtr) = uint32(len(payload))
	dst := unsafe.Slice((*byte)(unsafe.Add(slotPtr, 4)), len(payload))
	copy(dst, payload)
	p.write++
	atomic.StoreUint64(writeIdxPtr(p.mmap), p.write)
	return true
}

func (p *testProducer) close() {
	_ = syscall.Munmap(p.mmap)
}

// ───── Frame builders ──────────────────────────────────────────────────

func buildHeader(t FrameType, payloadLen int, tsNs, flowHash uint64) []byte {
	b := make([]byte, FrameHeaderSize)
	binary.LittleEndian.PutUint32(b[0:4], WireMagic)
	binary.LittleEndian.PutUint16(b[4:6], WireVersion)
	binary.LittleEndian.PutUint16(b[6:8], uint16(t))
	binary.LittleEndian.PutUint32(b[8:12], 0)
	binary.LittleEndian.PutUint64(b[12:20], tsNs)
	binary.LittleEndian.PutUint32(b[20:24], uint32(payloadLen))
	binary.LittleEndian.PutUint64(b[24:32], flowHash)
	return b
}

func buildPacketFrame(srcPort, dstPort uint16, raw []byte) []byte {
	payload := make([]byte, PacketPayloadHeaderSize+len(raw))
	payload[0], payload[1], payload[2], payload[3] = 1, 2, 3, 4 // src_ip[0..4]
	payload[16], payload[17], payload[18], payload[19] = 5, 6, 7, 8
	binary.LittleEndian.PutUint16(payload[32:34], srcPort)
	binary.LittleEndian.PutUint16(payload[34:36], dstPort)
	payload[36] = 6 // TCP
	payload[37] = 0 // is_v6=false
	binary.LittleEndian.PutUint32(payload[40:44], uint32(len(raw)))
	binary.LittleEndian.PutUint32(payload[44:48], uint32(len(raw)))
	copy(payload[PacketPayloadHeaderSize:], raw)

	hdr := buildHeader(FrameTypePacket, len(payload), 12345, 0xDEADBEEF)
	return append(hdr, payload...)
}

func buildHeartbeatFrame(workerID uint32, rxPackets uint64) []byte {
	payload := make([]byte, HeartbeatPayloadSize)
	binary.LittleEndian.PutUint32(payload[0:4], workerID)
	binary.LittleEndian.PutUint64(payload[8:16], rxPackets)
	hdr := buildHeader(FrameTypeHeartbeat, len(payload), 99, 0)
	return append(hdr, payload...)
}

// ───── Tests ─────────────────────────────────────────────────────────────

func TestRingRoundTrip(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "cap-w0.ring")
	prod := createRing(t, path, 16, 256)
	defer prod.close()

	ring, err := OpenRing(path)
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	defer ring.Close()

	frame := buildPacketFrame(12345, 80, []byte{0xAA, 0xBB, 0xCC, 0xDD})
	if !prod.push(frame) {
		t.Fatal("push failed")
	}

	got, ok := ring.Pop()
	if !ok {
		t.Fatal("Pop returned false")
	}
	if len(got) != len(frame) {
		t.Fatalf("len mismatch: got %d, want %d", len(got), len(frame))
	}
	for i := range got {
		if got[i] != frame[i] {
			t.Fatalf("byte %d: got %#x want %#x", i, got[i], frame[i])
		}
	}
	ring.Commit()

	if _, ok := ring.Pop(); ok {
		t.Fatal("second Pop should return false (ring empty)")
	}
}

func TestFastForwardOnAttach(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "cap-w0.ring")
	prod := createRing(t, path, 16, 128)
	defer prod.close()

	// Push 3 frames BEFORE consumer attaches — they should be skipped.
	for i := 0; i < 3; i++ {
		prod.push(buildHeartbeatFrame(0, uint64(i)))
	}

	ring, err := OpenRing(path)
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	defer ring.Close()

	if _, ok := ring.Pop(); ok {
		t.Fatal("expected empty ring on first Pop (fast-forward did not skip pre-attach frames)")
	}

	// Now push one new frame — should see only this one.
	prod.push(buildHeartbeatFrame(0, 999))
	got, ok := ring.Pop()
	if !ok {
		t.Fatal("Pop after push failed")
	}
	hdr, err := DecodeHeader(got)
	if err != nil {
		t.Fatalf("decode header: %v", err)
	}
	end := FrameHeaderSize + int(hdr.PayloadLen)
	hb, err := DecodeHeartbeat(hdr, got[FrameHeaderSize:end])
	if err != nil {
		t.Fatalf("decode hb: %v", err)
	}
	if hb.RxPackets != 999 {
		t.Errorf("got rx_packets=%d, want 999", hb.RxPackets)
	}
}

// ───── Counting handler for Reader integration test ─────────────────────

type countingHandler struct {
	mu                  sync.Mutex
	packets, flows, hbs int
	lastPacketSrcPort   uint16
	lastHbWorker        uint32
}

func (h *countingHandler) OnPacket(p PacketFrame) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.packets++
	h.lastPacketSrcPort = p.SrcPort
}
func (h *countingHandler) OnFlowSnapshot(FlowSnapshotFrame) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.flows++
}
func (h *countingHandler) OnHeartbeat(hb HeartbeatFrame) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.hbs++
	h.lastHbWorker = hb.WorkerID
}
func (h *countingHandler) snapshot() (p, f, hb int) {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.packets, h.flows, h.hbs
}

func TestReaderEndToEnd(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "cap-w0.ring")
	prod := createRing(t, path, 64, 512)
	defer prod.close()

	h := &countingHandler{}
	r := New(Config{
		ShmDir:         dir,
		PollIdle:       100 * time.Microsecond,
		RescanInterval: 100 * time.Millisecond,
		Logger:         slog.New(slog.NewTextHandler(os.Stderr, nil)),
	}, h)

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	errCh := make(chan error, 1)
	go func() { errCh <- r.Start(ctx) }()

	// give the reader a moment to discover and attach
	time.Sleep(200 * time.Millisecond)

	// produce a mix of frames
	for i := 0; i < 50; i++ {
		prod.push(buildPacketFrame(uint16(1000+i), 80, []byte{0x11, 0x22}))
	}
	prod.push(buildHeartbeatFrame(7, 50))

	// wait for delivery
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		p, _, hb := h.snapshot()
		if p == 50 && hb == 1 {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}

	p, _, hb := h.snapshot()
	if p != 50 {
		t.Errorf("got %d packets, want 50", p)
	}
	if hb != 1 {
		t.Errorf("got %d heartbeats, want 1", hb)
	}
	if h.lastHbWorker != 7 {
		t.Errorf("got hb worker=%d, want 7", h.lastHbWorker)
	}

	cancel()
	if err := <-errCh; err != nil && err != context.Canceled {
		t.Errorf("Start returned: %v", err)
	}
}

func TestDecodePacketRoundTrip(t *testing.T) {
	raw := []byte{0xAA, 0xBB, 0xCC, 0xDD, 0xEE, 0xFF}
	frame := buildPacketFrame(54321, 443, raw)

	hdr, err := DecodeHeader(frame)
	if err != nil {
		t.Fatalf("DecodeHeader: %v", err)
	}
	if hdr.Type != FrameTypePacket {
		t.Errorf("type=%v", hdr.Type)
	}
	pf, err := DecodePacket(hdr, frame[FrameHeaderSize:FrameHeaderSize+int(hdr.PayloadLen)])
	if err != nil {
		t.Fatalf("DecodePacket: %v", err)
	}
	if pf.SrcPort != 54321 || pf.DstPort != 443 {
		t.Errorf("ports: src=%d dst=%d", pf.SrcPort, pf.DstPort)
	}
	if int(pf.CapLen) != len(raw) {
		t.Errorf("CapLen=%d want %d", pf.CapLen, len(raw))
	}
	for i := range raw {
		if pf.Bytes[i] != raw[i] {
			t.Errorf("byte %d: got %#x want %#x", i, pf.Bytes[i], raw[i])
		}
	}
}
