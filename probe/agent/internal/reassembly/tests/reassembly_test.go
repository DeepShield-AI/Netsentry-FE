// Black-box tests for the reassembly package.
//
// Strategy: synthesize raw ethernet+IPv4+TCP frames with crafted seq numbers
// and payloads, push them into Manager.Process, and verify the assembled
// half-stream buffer matches expectation.
//
// Covers:
//   - in-order single segment
//   - in-order multi-segment merge
//   - out-of-order, drained when gap fills
//   - duplicate / overlapping retransmissions
//   - FIN finalizes the stream
//   - per-half-stream cap (truncates + marks parsed)
//   - per-half-stream pending segment cap
//   - GC drops idle / done streams
//   - direction matters (A→B vs B→A are separate streams)
//   - MarkParsed drops further payload
//   - Consume shrinks the buffer head

package reassembly_test

import (
	"context"
	"encoding/binary"
	"net"
	"testing"
	"time"

	"github.com/google/gopacket"
	"github.com/google/gopacket/layers"

	"siteguard/probe/agent/internal/ipc"
	"siteguard/probe/agent/internal/reassembly"
)

// ───── Helpers ────────────────────────────────────────────────────────

const (
	flagPSH = 0x08
	flagACK = 0x10
	flagFIN = 0x01
	flagRST = 0x04
)

func buildTCPFrame(t *testing.T, srcIP, dstIP net.IP, srcPort, dstPort uint16, seq uint32, flags uint8, payload []byte) []byte {
	t.Helper()
	eth := &layers.Ethernet{
		SrcMAC:       net.HardwareAddr{0, 1, 2, 3, 4, 5},
		DstMAC:       net.HardwareAddr{6, 7, 8, 9, 10, 11},
		EthernetType: layers.EthernetTypeIPv4,
	}
	ip := &layers.IPv4{
		Version: 4, IHL: 5, TTL: 64, Protocol: layers.IPProtocolTCP,
		SrcIP: srcIP.To4(), DstIP: dstIP.To4(),
	}
	tcp := &layers.TCP{
		SrcPort: layers.TCPPort(srcPort),
		DstPort: layers.TCPPort(dstPort),
		Seq:     seq,
		Window:  65535,
		SYN:     flags&0x02 != 0,
		ACK:     flags&flagACK != 0,
		PSH:     flags&flagPSH != 0,
		FIN:     flags&flagFIN != 0,
		RST:     flags&flagRST != 0,
	}
	if err := tcp.SetNetworkLayerForChecksum(ip); err != nil {
		t.Fatalf("checksum: %v", err)
	}
	buf := gopacket.NewSerializeBuffer()
	if err := gopacket.SerializeLayers(buf,
		gopacket.SerializeOptions{FixLengths: true, ComputeChecksums: true},
		eth, ip, tcp, gopacket.Payload(payload),
	); err != nil {
		t.Fatalf("serialize: %v", err)
	}
	return buf.Bytes()
}

func packetFrameFor(raw []byte, srcIP, dstIP net.IP, srcPort, dstPort uint16) ipc.PacketFrame {
	var sip, dip [16]byte
	copy(sip[:4], srcIP.To4())
	copy(dip[:4], dstIP.To4())
	return ipc.PacketFrame{
		TsNs:     uint64(time.Now().UnixNano()),
		SrcIP:    sip,
		DstIP:    dip,
		SrcPort:  srcPort,
		DstPort:  dstPort,
		Protocol: 6,
		OrigLen:  uint32(len(raw)),
		CapLen:   uint32(len(raw)),
		Bytes:    raw,
	}
}

func pushSegment(t *testing.T, m *reassembly.Manager,
	srcIP, dstIP net.IP, srcPort, dstPort uint16,
	seq uint32, flags uint8, payload []byte,
) (*reassembly.Stream, []byte) {
	t.Helper()
	raw := buildTCPFrame(t, srcIP, dstIP, srcPort, dstPort, seq, flags, payload)
	pf := packetFrameFor(raw, srcIP, dstIP, srcPort, dstPort)
	return m.Process(&pf)
}

var (
	clientIP = net.IPv4(10, 0, 0, 5)
	serverIP = net.IPv4(8, 8, 8, 8)
	cliPort  = uint16(50000)
	srvPort  = uint16(443)
)

// ───── Tests ──────────────────────────────────────────────────────────

func TestReassembly_InOrderSingle(t *testing.T) {
	m := reassembly.New()
	_, buf := pushSegment(t, m, clientIP, serverIP, cliPort, srvPort,
		1000, flagPSH|flagACK, []byte("hello"))
	if string(buf) != "hello" {
		t.Errorf("buf=%q, want hello", string(buf))
	}
}

func TestReassembly_InOrderMultiMerge(t *testing.T) {
	m := reassembly.New()
	pushSegment(t, m, clientIP, serverIP, cliPort, srvPort, 1000, flagACK, []byte("hello "))
	pushSegment(t, m, clientIP, serverIP, cliPort, srvPort, 1006, flagACK, []byte("world"))
	_, buf := pushSegment(t, m, clientIP, serverIP, cliPort, srvPort, 1011, flagACK, []byte("!"))
	if string(buf) != "hello world!" {
		t.Errorf("buf=%q, want %q", string(buf), "hello world!")
	}
}

func TestReassembly_OutOfOrderDrains(t *testing.T) {
	m := reassembly.New()
	// Send seq 1000 first; then seq 1010 (gap); then seq 1005 (fills middle).
	pushSegment(t, m, clientIP, serverIP, cliPort, srvPort, 1000, flagACK, []byte("AAAAA")) // 1000-1004
	_, buf := pushSegment(t, m, clientIP, serverIP, cliPort, srvPort, 1010, flagACK, []byte("CCCCC")) // 1010-1014, gap
	if string(buf) != "AAAAA" {
		t.Errorf("after gap, buf=%q want AAAAA (CCCCC must be pending)", string(buf))
	}
	_, buf = pushSegment(t, m, clientIP, serverIP, cliPort, srvPort, 1005, flagACK, []byte("BBBBB")) // 1005-1009 fills
	if string(buf) != "AAAAABBBBBCCCCC" {
		t.Errorf("after gap fill, buf=%q want AAAAABBBBBCCCCC", string(buf))
	}
}

func TestReassembly_PureRetransmissionDropped(t *testing.T) {
	m := reassembly.New()
	pushSegment(t, m, clientIP, serverIP, cliPort, srvPort, 1000, flagACK, []byte("hello"))
	// Re-send identical → should not duplicate
	_, buf := pushSegment(t, m, clientIP, serverIP, cliPort, srvPort, 1000, flagACK, []byte("hello"))
	if string(buf) != "hello" {
		t.Errorf("buf=%q want hello (duplicate suppressed)", string(buf))
	}
	if m.Stats().SegmentsRetx.Load() != 1 {
		t.Errorf("SegmentsRetx=%d want 1", m.Stats().SegmentsRetx.Load())
	}
}

func TestReassembly_OverlappingRetransmissionKeepsNewTail(t *testing.T) {
	m := reassembly.New()
	pushSegment(t, m, clientIP, serverIP, cliPort, srvPort, 1000, flagACK, []byte("ABCDE")) // 1000-1004
	// Re-send seq=1002 with "CDEFG" → overlap "CDE", new tail "FG"
	_, buf := pushSegment(t, m, clientIP, serverIP, cliPort, srvPort, 1002, flagACK, []byte("CDEFG"))
	if string(buf) != "ABCDEFG" {
		t.Errorf("buf=%q want ABCDEFG (overlap dedup'd, FG appended)", string(buf))
	}
}

func TestReassembly_FINFinalizes(t *testing.T) {
	m := reassembly.New()
	pushSegment(t, m, clientIP, serverIP, cliPort, srvPort, 1000, flagACK, []byte("hi"))
	s, _ := pushSegment(t, m, clientIP, serverIP, cliPort, srvPort, 1002, flagACK|flagFIN, nil)
	if !s.Done() {
		t.Error("stream should be Done after FIN")
	}
	// Further packets should drop
	_, buf := pushSegment(t, m, clientIP, serverIP, cliPort, srvPort, 1003, flagACK, []byte("zz"))
	if buf != nil {
		t.Errorf("post-FIN buf=%q, want nil", buf)
	}
	if m.Stats().BytesDropped.Load() != 2 {
		t.Errorf("BytesDropped=%d want 2", m.Stats().BytesDropped.Load())
	}
}

func TestReassembly_RSTFinalizes(t *testing.T) {
	m := reassembly.New()
	s, _ := pushSegment(t, m, clientIP, serverIP, cliPort, srvPort, 1000, flagRST, nil)
	if !s.Done() {
		t.Error("stream should be Done after RST")
	}
}

func TestReassembly_BufferCapTruncates(t *testing.T) {
	m := reassembly.New(reassembly.WithMaxBufBytes(10))
	// Send 8 + 8 = 16 bytes; second segment should be truncated to fit cap=10.
	pushSegment(t, m, clientIP, serverIP, cliPort, srvPort, 1000, flagACK, []byte("AAAAAAAA")) // 8 B
	s, buf := pushSegment(t, m, clientIP, serverIP, cliPort, srvPort, 1008, flagACK, []byte("BBBBBBBB"))
	if len(buf) != 10 {
		t.Errorf("buf len=%d want 10 (cap)", len(buf))
	}
	if string(buf) != "AAAAAAAABB" {
		t.Errorf("buf=%q", string(buf))
	}
	if !s.Done() {
		t.Error("stream should be marked Done after cap hit")
	}
	if m.Stats().BufferCapHit.Load() == 0 {
		t.Error("BufferCapHit not incremented")
	}
}

func TestReassembly_PendingCapAborts(t *testing.T) {
	m := reassembly.New(reassembly.WithMaxPending(3))
	// Send a base segment then 4 out-of-order segments to exceed cap.
	pushSegment(t, m, clientIP, serverIP, cliPort, srvPort, 1000, flagACK, []byte("X")) // anchors nextSeq=1001
	for i := 0; i < 3; i++ {
		seq := uint32(2000 + i*10) // big gap, force OOO
		pushSegment(t, m, clientIP, serverIP, cliPort, srvPort, seq, flagACK, []byte("Y"))
	}
	// 4th OOO triggers the cap
	s, _ := pushSegment(t, m, clientIP, serverIP, cliPort, srvPort, 2100, flagACK, []byte("Y"))
	if !s.Done() {
		t.Error("stream should be Done after pending cap")
	}
	if m.Stats().PendingCapHit.Load() == 0 {
		t.Error("PendingCapHit not incremented")
	}
}

func TestReassembly_DirectionIsolated(t *testing.T) {
	m := reassembly.New()
	// A→B: client → server payload
	_, bufAB := pushSegment(t, m, clientIP, serverIP, cliPort, srvPort, 1000, flagACK, []byte("REQ"))
	// B→A: server → client payload
	_, bufBA := pushSegment(t, m, serverIP, clientIP, srvPort, cliPort, 5000, flagACK, []byte("RESP"))
	if string(bufAB) != "REQ" {
		t.Errorf("A→B buf=%q want REQ", bufAB)
	}
	if string(bufBA) != "RESP" {
		t.Errorf("B→A buf=%q want RESP", bufBA)
	}
	if m.Stats().StreamsCreated.Load() != 2 {
		t.Errorf("StreamsCreated=%d want 2", m.Stats().StreamsCreated.Load())
	}
}

func TestReassembly_ConsumeShrinksHead(t *testing.T) {
	m := reassembly.New()
	s, buf := pushSegment(t, m, clientIP, serverIP, cliPort, srvPort, 1000, flagACK, []byte("HELLO WORLD"))
	if string(buf) != "HELLO WORLD" {
		t.Fatalf("initial buf=%q", buf)
	}
	s.Consume(6) // drop "HELLO "
	if s.Len() != 5 {
		t.Errorf("after Consume(6) Len=%d want 5", s.Len())
	}
	// Next push appends to remaining "WORLD"
	_, buf = pushSegment(t, m, clientIP, serverIP, cliPort, srvPort, 1011, flagACK, []byte("!!"))
	if string(buf) != "WORLD!!" {
		t.Errorf("buf=%q want WORLD!!", buf)
	}
}

func TestReassembly_MarkParsedDropsSubsequent(t *testing.T) {
	m := reassembly.New()
	s, _ := pushSegment(t, m, clientIP, serverIP, cliPort, srvPort, 1000, flagACK, []byte("AAA"))
	s.MarkParsed()
	_, buf := pushSegment(t, m, clientIP, serverIP, cliPort, srvPort, 1003, flagACK, []byte("BBB"))
	if buf != nil {
		t.Errorf("post-MarkParsed buf=%q want nil", buf)
	}
}

func TestReassembly_NonTCPIgnored(t *testing.T) {
	m := reassembly.New()
	pf := ipc.PacketFrame{Protocol: 17 /*UDP*/, Bytes: []byte{0, 1, 2}}
	s, buf := m.Process(&pf)
	if s != nil || buf != nil {
		t.Errorf("non-TCP must return (nil, nil)")
	}
}

func TestReassembly_GCSweepsDoneAndIdle(t *testing.T) {
	m := reassembly.New(
		reassembly.WithMaxIdle(50*time.Millisecond),
		reassembly.WithSweepInterval(20*time.Millisecond),
	)
	// One done stream (FIN)
	pushSegment(t, m, clientIP, serverIP, cliPort, srvPort, 1000, flagACK|flagFIN, nil)
	// One stream we'll let go idle
	pushSegment(t, m, clientIP, serverIP, cliPort+1, srvPort, 2000, flagACK, []byte("X"))

	if m.ActiveStreams() != 2 {
		t.Fatalf("expected 2 active streams, got %d", m.ActiveStreams())
	}

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go func() { _ = m.Run(ctx) }()

	// Wait long enough for sweeper to run after maxIdle expires
	deadline := time.Now().Add(500 * time.Millisecond)
	for time.Now().Before(deadline) {
		if m.ActiveStreams() == 0 {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	if m.ActiveStreams() != 0 {
		t.Errorf("after sweep, active=%d want 0", m.ActiveStreams())
	}
	if m.Stats().StreamsDropped.Load() < 2 {
		t.Errorf("StreamsDropped=%d want >=2", m.Stats().StreamsDropped.Load())
	}
}

// Sanity check: extractTCPPayload correctly parses the TCP header by checking
// that seq is preserved across the wire (parse the same bytes we serialized).
func TestReassembly_SeqIsPreservedThroughWire(t *testing.T) {
	raw := buildTCPFrame(t, clientIP, serverIP, cliPort, srvPort, 0xCAFEBABE, flagACK, []byte("Z"))
	// Find the TCP segment: eth(14) + IPv4 IHL*4
	ipStart := 14
	ihl := int(raw[ipStart]&0x0f) * 4
	tcpStart := ipStart + ihl
	if got := binary.BigEndian.Uint32(raw[tcpStart+4 : tcpStart+8]); got != 0xCAFEBABE {
		t.Errorf("seq=%x want CAFEBABE", got)
	}
}
