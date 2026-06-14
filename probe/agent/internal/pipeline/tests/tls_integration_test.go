// End-to-end test: build a real TLS Client Hello, split it across two TCP
// segments in *reverse* order (worst case for reassembly), feed both into the
// Dispatcher, and verify caches.TLS gets a Session with the right SNI + JA3.

package pipeline_test

import (
	"encoding/binary"
	"net"
	"testing"

	"github.com/google/gopacket"
	"github.com/google/gopacket/layers"

	"siteguard/probe/agent/internal/ipc"
	"siteguard/probe/agent/internal/pipeline"
	"siteguard/probe/agent/internal/reassembly"
	"siteguard/probe/agent/internal/store"
)

// buildClientHello returns a syntactically-valid TLS Client Hello (including
// record header) carrying the given SNI. Kept small so we can split it.
func buildClientHello(t *testing.T, sni string) []byte {
	t.Helper()

	// --- Extensions ---
	// server_name (0x0000): list[ name_type=0 + name_len + name ]
	hostBytes := []byte(sni)
	snList := make([]byte, 0, 3+len(hostBytes))
	snList = append(snList, 0) // name_type: host_name
	snList = appendU16(snList, uint16(len(hostBytes)))
	snList = append(snList, hostBytes...)
	sniExtData := make([]byte, 0, 2+len(snList))
	sniExtData = appendU16(sniExtData, uint16(len(snList))) // list length
	sniExtData = append(sniExtData, snList...)
	sniExt := buildExtension(0x0000, sniExtData)

	// supported_groups (0x000a) with one curve x25519 (0x001d)
	curvesData := []byte{0x00, 0x02, 0x00, 0x1d}
	curvesExt := buildExtension(0x000a, curvesData)

	// ec_point_formats (0x000b) uncompressed (0)
	pfData := []byte{0x01, 0x00}
	pfExt := buildExtension(0x000b, pfData)

	exts := append(append(sniExt, curvesExt...), pfExt...)

	// --- Body of ClientHello (handshake body, no msg header) ---
	body := make([]byte, 0, 256)
	body = appendU16(body, 0x0303)           // legacy_version TLS 1.2
	body = append(body, make([]byte, 32)...) // random (zeros, fine for parser)
	body = append(body, 0)                   // session id length

	// Cipher suites: one valid suite TLS_AES_128_GCM_SHA256 (0x1301)
	body = appendU16(body, 2)
	body = append(body, 0x13, 0x01)

	// Compression methods: null
	body = append(body, 1, 0)

	// Extensions
	body = appendU16(body, uint16(len(exts)))
	body = append(body, exts...)

	// --- Handshake message header (ClientHello = type 1) ---
	hs := make([]byte, 0, 4+len(body))
	hs = append(hs, 0x01) // ClientHello
	hs = append(hs, byte(len(body)>>16), byte(len(body)>>8), byte(len(body)))
	hs = append(hs, body...)

	// --- TLS record header (Handshake = 22, version 0x0301, length) ---
	rec := make([]byte, 0, 5+len(hs))
	rec = append(rec, 22, 0x03, 0x01)
	rec = appendU16(rec, uint16(len(hs)))
	rec = append(rec, hs...)
	return rec
}

func appendU16(b []byte, v uint16) []byte {
	return append(b, byte(v>>8), byte(v))
}

func buildExtension(id uint16, data []byte) []byte {
	out := make([]byte, 0, 4+len(data))
	out = appendU16(out, id)
	out = appendU16(out, uint16(len(data)))
	return append(out, data...)
}

func buildTCPSegment(t *testing.T, srcIP, dstIP net.IP, srcPort, dstPort uint16, seq uint32, payload []byte) []byte {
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
		ACK:     true,
		PSH:     true,
		Window:  65535,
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

func frameOf(raw []byte, srcIP, dstIP net.IP, srcPort, dstPort uint16) ipc.PacketFrame {
	var sip, dip [16]byte
	copy(sip[:4], srcIP.To4())
	copy(dip[:4], dstIP.To4())
	return ipc.PacketFrame{
		SrcIP: sip, DstIP: dip,
		SrcPort: srcPort, DstPort: dstPort,
		Protocol: 6,
		OrigLen:  uint32(len(raw)),
		CapLen:   uint32(len(raw)),
		Bytes:    raw,
	}
}

func TestDispatcher_TLSClientHello_OutOfOrderReassembled(t *testing.T) {
	caches := pipeline.NewCaches(64, 64, 64, 64, 64, 64)
	stats := &pipeline.Stats{}
	d := pipeline.New(caches, stats, reassembly.New(), store.NewNoop(), nil)

	ch := buildClientHello(t, "example.com")
	if len(ch) < 80 {
		t.Fatalf("client hello too small (%d) — test won't exercise split", len(ch))
	}
	// Split at midpoint
	half := len(ch) / 2
	part1 := ch[:half]
	part2 := ch[half:]

	cli := net.IPv4(10, 0, 0, 5)
	srv := net.IPv4(8, 8, 8, 8)

	// Send part2 (seq=baseSeq+half) FIRST, then part1 (seq=baseSeq)
	const baseSeq uint32 = 1000
	raw2 := buildTCPSegment(t, cli, srv, 50000, 443, baseSeq+uint32(half), part2)
	raw1 := buildTCPSegment(t, cli, srv, 50000, 443, baseSeq, part1)

	pf2 := frameOf(raw2, cli, srv, 50000, 443)
	pf1 := frameOf(raw1, cli, srv, 50000, 443)

	d.OnPacket(pf2) // out of order, gets queued
	if caches.TLS.Len() != 0 {
		t.Errorf("TLS cache should be empty after only OOO segment, got %d", caches.TLS.Len())
	}

	d.OnPacket(pf1) // fills the gap → parser sees full Client Hello

	if got := caches.TLS.Len(); got != 1 {
		t.Fatalf("TLS cache len=%d, want 1 after reassembly", got)
	}
	items := caches.TLS.Snapshot()
	if items[0].SNI != "example.com" {
		t.Errorf("SNI=%q want example.com", items[0].SNI)
	}
	if items[0].JA3 == "" {
		t.Errorf("JA3 empty, expected non-empty md5")
	}
	if len(items[0].JA3) != 32 {
		t.Errorf("JA3 len=%d want 32", len(items[0].JA3))
	}
	if stats.TLSParsed.Load() != 1 {
		t.Errorf("TLSParsed=%d want 1", stats.TLSParsed.Load())
	}
}

func TestDispatcher_TLSClientHello_SinglePacket(t *testing.T) {
	caches := pipeline.NewCaches(64, 64, 64, 64, 64, 64)
	stats := &pipeline.Stats{}
	d := pipeline.New(caches, stats, reassembly.New(), store.NewNoop(), nil)

	ch := buildClientHello(t, "github.com")
	cli := net.IPv4(10, 0, 0, 5)
	srv := net.IPv4(140, 82, 121, 4)
	raw := buildTCPSegment(t, cli, srv, 50001, 443, 9000, ch)
	d.OnPacket(frameOf(raw, cli, srv, 50001, 443))

	if caches.TLS.Len() != 1 {
		t.Fatalf("TLS cache len=%d, want 1", caches.TLS.Len())
	}
	if got := caches.TLS.Snapshot()[0].SNI; got != "github.com" {
		t.Errorf("SNI=%q want github.com", got)
	}
}

func TestDispatcher_TLSMarkParsedSkipsFurtherTraffic(t *testing.T) {
	caches := pipeline.NewCaches(64, 64, 64, 64, 64, 64)
	stats := &pipeline.Stats{}
	reasm := reassembly.New()
	d := pipeline.New(caches, stats, reasm, store.NewNoop(), nil)

	ch := buildClientHello(t, "x.com")
	cli := net.IPv4(10, 0, 0, 5)
	srv := net.IPv4(8, 8, 8, 8)
	const baseSeq uint32 = 1000
	raw := buildTCPSegment(t, cli, srv, 50002, 443, baseSeq, ch)
	d.OnPacket(frameOf(raw, cli, srv, 50002, 443))

	// After parsing succeeds, the dispatcher MarkParsed()'s the half-stream.
	// A follow-up packet on the same flow should be cheap-dropped.
	tail := buildTCPSegment(t, cli, srv, 50002, 443, baseSeq+uint32(len(ch)), []byte("garbage"))
	d.OnPacket(frameOf(tail, cli, srv, 50002, 443))

	if stats.TLSParsed.Load() != 1 {
		t.Errorf("TLSParsed=%d want 1 (second pkt should not re-parse)", stats.TLSParsed.Load())
	}
	// Quick sanity: confirm we have a record header in the raw bytes
	if binary.BigEndian.Uint16(ch[3:5]) == 0 {
		t.Fatalf("malformed client hello in test fixture")
	}
}
