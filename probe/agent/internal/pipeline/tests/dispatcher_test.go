// End-to-end pipeline tests: feed synthetic IPC PacketFrames into the
// Dispatcher and verify that the parser→cache wiring produces the expected
// model.Session entries.

package pipeline_test

import (
	"net"
	"testing"

	"github.com/google/gopacket"
	"github.com/google/gopacket/layers"
	"github.com/miekg/dns"

	"netsentry/probe/agent/internal/ipc"
	"netsentry/probe/agent/internal/pipeline"
	"netsentry/probe/agent/internal/reassembly"
	"netsentry/probe/agent/internal/store"
)

// ───── Helpers: synthesize raw ethernet frames ────────────────────────

func dnsQueryFrame(t *testing.T, domain string) []byte {
	t.Helper()
	msg := new(dns.Msg)
	msg.SetQuestion(dns.Fqdn(domain), dns.TypeA)
	dnsBytes, err := msg.Pack()
	if err != nil {
		t.Fatalf("dns pack: %v", err)
	}

	eth := &layers.Ethernet{
		SrcMAC:       net.HardwareAddr{0, 1, 2, 3, 4, 5},
		DstMAC:       net.HardwareAddr{6, 7, 8, 9, 10, 11},
		EthernetType: layers.EthernetTypeIPv4,
	}
	ip := &layers.IPv4{
		Version: 4, IHL: 5, TTL: 64, Protocol: layers.IPProtocolUDP,
		SrcIP: net.IPv4(10, 0, 0, 1), DstIP: net.IPv4(8, 8, 8, 8),
	}
	udp := &layers.UDP{SrcPort: 54321, DstPort: 53}
	if err := udp.SetNetworkLayerForChecksum(ip); err != nil {
		t.Fatalf("checksum: %v", err)
	}

	buf := gopacket.NewSerializeBuffer()
	if err := gopacket.SerializeLayers(buf,
		gopacket.SerializeOptions{FixLengths: true, ComputeChecksums: true},
		eth, ip, udp, gopacket.Payload(dnsBytes),
	); err != nil {
		t.Fatalf("serialize: %v", err)
	}
	return buf.Bytes()
}

func httpGetFrame(t *testing.T, host, path string) []byte {
	t.Helper()
	req := "GET " + path + " HTTP/1.1\r\nHost: " + host + "\r\nUser-Agent: SGT/1.0\r\n\r\n"
	eth := &layers.Ethernet{
		SrcMAC:       net.HardwareAddr{0, 1, 2, 3, 4, 5},
		DstMAC:       net.HardwareAddr{6, 7, 8, 9, 10, 11},
		EthernetType: layers.EthernetTypeIPv4,
	}
	ip := &layers.IPv4{
		Version: 4, IHL: 5, TTL: 64, Protocol: layers.IPProtocolTCP,
		SrcIP: net.IPv4(10, 0, 0, 1), DstIP: net.IPv4(93, 184, 216, 34),
	}
	tcp := &layers.TCP{SrcPort: 50000, DstPort: 80, Seq: 1, ACK: true, PSH: true, Window: 65535}
	if err := tcp.SetNetworkLayerForChecksum(ip); err != nil {
		t.Fatalf("checksum: %v", err)
	}
	buf := gopacket.NewSerializeBuffer()
	if err := gopacket.SerializeLayers(buf,
		gopacket.SerializeOptions{FixLengths: true, ComputeChecksums: true},
		eth, ip, tcp, gopacket.Payload([]byte(req)),
	); err != nil {
		t.Fatalf("serialize: %v", err)
	}
	return buf.Bytes()
}

// fakePacketFrame builds an ipc.PacketFrame around a raw ethernet frame.
// It populates the 5-tuple fields the dispatcher routes on.
func fakePacketFrame(raw []byte, srcIP, dstIP [16]byte, srcPort, dstPort uint16, proto uint8) ipc.PacketFrame {
	return ipc.PacketFrame{
		TsNs:     1_700_000_000_000_000_000,
		FlowHash: 0xdeadbeef,
		SrcIP:    srcIP,
		DstIP:    dstIP,
		SrcPort:  srcPort,
		DstPort:  dstPort,
		Protocol: proto,
		IsV6:     false,
		OrigLen:  uint32(len(raw)),
		CapLen:   uint32(len(raw)),
		Bytes:    raw,
	}
}

func ip4(a, b, c, d byte) [16]byte {
	var ip [16]byte
	ip[0], ip[1], ip[2], ip[3] = a, b, c, d
	return ip
}

// ───── Tests ──────────────────────────────────────────────────────────

func TestDispatcher_DNSRoundTrip(t *testing.T) {
	caches := pipeline.NewCaches(64, 64, 64, 64, 64, 64)
	stats := &pipeline.Stats{}
	d := pipeline.New(caches, stats, reassembly.New(), store.NewNoop(), nil)

	raw := dnsQueryFrame(t, "example.com")
	f := fakePacketFrame(raw, ip4(10, 0, 0, 1), ip4(8, 8, 8, 8), 54321, 53, 17 /*UDP*/)
	d.OnPacket(f)
	d.FlushPacketBatch(1, uint64(f.OrigLen)) // production path: pump flushes stats

	if got := stats.Packets.Load(); got != 1 {
		t.Errorf("Packets=%d, want 1", got)
	}
	if got := stats.DNSParsed.Load(); got != 1 {
		t.Errorf("DNSParsed=%d, want 1", got)
	}
	if got := stats.ParseErrors.Load(); got != 0 {
		t.Errorf("ParseErrors=%d, want 0", got)
	}

	dnsItems := caches.DNS.Snapshot()
	if len(dnsItems) != 1 {
		t.Fatalf("DNS cache len=%d, want 1", len(dnsItems))
	}
	if dnsItems[0].Domain != "example.com" {
		t.Errorf("Domain=%q, want example.com", dnsItems[0].Domain)
	}
	if dnsItems[0].QueryType != "A" {
		t.Errorf("QueryType=%q", dnsItems[0].QueryType)
	}
}

func TestDispatcher_HTTPRoundTrip(t *testing.T) {
	caches := pipeline.NewCaches(64, 64, 64, 64, 64, 64)
	stats := &pipeline.Stats{}
	d := pipeline.New(caches, stats, reassembly.New(), store.NewNoop(), nil)

	raw := httpGetFrame(t, "example.com", "/index.html")
	f := fakePacketFrame(raw, ip4(10, 0, 0, 1), ip4(93, 184, 216, 34), 50000, 80, 6 /*TCP*/)
	d.OnPacket(f)

	if got := stats.HTTPParsed.Load(); got != 1 {
		t.Errorf("HTTPParsed=%d, want 1", got)
	}
	httpItems := caches.HTTP.Snapshot()
	if len(httpItems) != 1 {
		t.Fatalf("HTTP cache len=%d, want 1", len(httpItems))
	}
	if httpItems[0].Method != "GET" {
		t.Errorf("Method=%q", httpItems[0].Method)
	}
	if httpItems[0].Path != "/index.html" {
		t.Errorf("Path=%q", httpItems[0].Path)
	}
	if httpItems[0].Host != "example.com" {
		t.Errorf("Host=%q", httpItems[0].Host)
	}
}

func TestDispatcher_NonMatchingPortsSkipped(t *testing.T) {
	caches := pipeline.NewCaches(64, 64, 64, 64, 64, 64)
	stats := &pipeline.Stats{}
	d := pipeline.New(caches, stats, reassembly.New(), store.NewNoop(), nil)

	// UDP/12345 → not DNS port, should not even attempt DNS parse
	f := fakePacketFrame([]byte{0xDE, 0xAD}, ip4(10, 0, 0, 1), ip4(10, 0, 0, 2), 12345, 12346, 17)
	d.OnPacket(f)
	d.FlushPacketBatch(1, uint64(f.OrigLen))

	if got := stats.Packets.Load(); got != 1 {
		t.Errorf("Packets=%d, want 1", got)
	}
	if got := stats.DNSParsed.Load(); got != 0 {
		t.Errorf("DNSParsed=%d on non-DNS port, want 0", got)
	}
	if got := stats.ParseErrors.Load(); got != 0 {
		t.Errorf("ParseErrors=%d on non-DNS port, want 0", got)
	}
	if caches.DNS.Len() != 0 {
		t.Errorf("DNS cache should be empty")
	}
}

func TestDispatcher_TCPNonHTTPSkipped(t *testing.T) {
	caches := pipeline.NewCaches(64, 64, 64, 64, 64, 64)
	stats := &pipeline.Stats{}
	d := pipeline.New(caches, stats, reassembly.New(), store.NewNoop(), nil)

	// TCP/22 (SSH) → not HTTP port, should be skipped silently
	f := fakePacketFrame([]byte{0xDE, 0xAD}, ip4(10, 0, 0, 1), ip4(10, 0, 0, 2), 22, 50000, 6)
	d.OnPacket(f)

	if stats.HTTPParsed.Load() != 0 {
		t.Errorf("HTTPParsed should be 0 for SSH port")
	}
	if stats.ParseErrors.Load() != 0 {
		t.Errorf("ParseErrors should be 0 for SSH port")
	}
}

func TestDispatcher_HeartbeatAndFlow(t *testing.T) {
	caches := pipeline.NewCaches(64, 64, 64, 64, 64, 64)
	stats := &pipeline.Stats{}
	d := pipeline.New(caches, stats, reassembly.New(), store.NewNoop(), nil)

	d.OnHeartbeat(ipc.HeartbeatFrame{WorkerID: 7, RxPackets: 12345})
	d.OnFlowSnapshot(ipc.FlowSnapshotFrame{})

	if stats.Heartbeats.Load() != 1 || stats.Flows.Load() != 1 {
		t.Errorf("hb=%d flows=%d", stats.Heartbeats.Load(), stats.Flows.Load())
	}
	if stats.LastHbWorker.Load() != 7 || stats.LastHbRxPkts.Load() != 12345 {
		t.Errorf("hb worker/rx mismatch")
	}
}

func TestDispatcher_MultiPacketRouting(t *testing.T) {
	caches := pipeline.NewCaches(64, 64, 64, 64, 64, 64)
	stats := &pipeline.Stats{}
	d := pipeline.New(caches, stats, reassembly.New(), store.NewNoop(), nil)

	// Mix: 3 DNS, 2 HTTP, 1 SSH (skipped), 1 random UDP (skipped)
	dnsRaw := dnsQueryFrame(t, "a.example.com")
	httpRaw := httpGetFrame(t, "a.com", "/")
	for i := 0; i < 3; i++ {
		d.OnPacket(fakePacketFrame(dnsRaw, ip4(10, 0, 0, 1), ip4(8, 8, 8, 8), 54321, 53, 17))
	}
	for i := 0; i < 2; i++ {
		d.OnPacket(fakePacketFrame(httpRaw, ip4(10, 0, 0, 1), ip4(1, 2, 3, 4), 50000, 80, 6))
	}
	d.OnPacket(fakePacketFrame([]byte{0}, ip4(10, 0, 0, 1), ip4(1, 2, 3, 4), 22, 12345, 6))
	d.OnPacket(fakePacketFrame([]byte{0}, ip4(10, 0, 0, 1), ip4(1, 2, 3, 4), 12345, 12346, 17))
	d.FlushPacketBatch(7, 0) // stand in for pump's batched flush after 7 packets

	if stats.Packets.Load() != 7 {
		t.Errorf("Packets=%d, want 7", stats.Packets.Load())
	}
	if stats.DNSParsed.Load() != 3 {
		t.Errorf("DNSParsed=%d, want 3", stats.DNSParsed.Load())
	}
	if stats.HTTPParsed.Load() != 2 {
		t.Errorf("HTTPParsed=%d, want 2", stats.HTTPParsed.Load())
	}
	if stats.ParseErrors.Load() != 0 {
		t.Errorf("ParseErrors=%d, want 0", stats.ParseErrors.Load())
	}
	if caches.DNS.Len() != 3 || caches.HTTP.Len() != 2 {
		t.Errorf("cache lens: dns=%d http=%d", caches.DNS.Len(), caches.HTTP.Len())
	}
}
