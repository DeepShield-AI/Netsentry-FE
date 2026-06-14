// Black-box smoke tests for the parser package after NetVisor migration.
// These test the public API only (ParseDNS, ParseHTTP, ParseICMP, ParseTLSRecords,
// FromIPC). They build synthetic ethernet frames with gopacket so we don't
// depend on a fixture PCAP file.

package parser_test

import (
	"net"
	"testing"
	"time"

	"github.com/google/gopacket"
	"github.com/google/gopacket/layers"
	"github.com/miekg/dns"

	"siteguard/probe/agent/internal/ipc"
	"siteguard/probe/agent/internal/parser"
	"siteguard/probe/agent/pkg/model"
)

// ───── FromIPC adapter ────────────────────────────────────────────────

func TestFromIPC_IPv4_TCP(t *testing.T) {
	var src, dst [16]byte
	copy(src[:4], []byte{192, 168, 1, 10})
	copy(dst[:4], []byte{93, 184, 216, 34}) // example.com
	f := &ipc.PacketFrame{
		TsNs:     1_700_000_000_000_000_000,
		SrcIP:    src,
		DstIP:    dst,
		SrcPort:  54321,
		DstPort:  80,
		Protocol: 6, // TCP
		IsV6:     false,
		OrigLen:  1500,
		CapLen:   1500,
		Bytes:    []byte{0xDE, 0xAD},
	}
	p := parser.FromIPC(f)
	if p.SrcIP != "192.168.1.10" {
		t.Errorf("SrcIP=%q", p.SrcIP)
	}
	if p.DstIP != "93.184.216.34" {
		t.Errorf("DstIP=%q", p.DstIP)
	}
	if p.Protocol != "TCP" {
		t.Errorf("Protocol=%q", p.Protocol)
	}
	if p.SrcPort != 54321 || p.DstPort != 80 {
		t.Errorf("ports: %d→%d", p.SrcPort, p.DstPort)
	}
	if p.Length != 1500 || p.CaptureLen != 1500 {
		t.Errorf("len: %d/%d", p.Length, p.CaptureLen)
	}
	if !p.Timestamp.Equal(time.Unix(0, 1_700_000_000_000_000_000)) {
		t.Errorf("ts mismatch")
	}
	// Borrowed bytes
	if &p.Data[0] != &f.Bytes[0] {
		t.Errorf("FromIPC should borrow, not copy")
	}
}

func TestFromIPC_IPv6_UDP(t *testing.T) {
	var src, dst [16]byte
	copy(src[:], net.ParseIP("2001:db8::1").To16())
	copy(dst[:], net.ParseIP("2001:db8::2").To16())
	f := &ipc.PacketFrame{
		SrcIP: src, DstIP: dst,
		SrcPort: 53, DstPort: 5353,
		Protocol: 17, // UDP
		IsV6:     true,
	}
	p := parser.FromIPC(f)
	if p.SrcIP != "2001:db8::1" || p.DstIP != "2001:db8::2" {
		t.Errorf("v6 stringify: %q → %q", p.SrcIP, p.DstIP)
	}
	if p.Protocol != "UDP" {
		t.Errorf("Protocol=%q", p.Protocol)
	}
}

func TestFromIPCCopy_DetachesBytes(t *testing.T) {
	src := [16]byte{}
	f := &ipc.PacketFrame{
		SrcIP: src, DstIP: src,
		Bytes: []byte{1, 2, 3, 4},
	}
	p := parser.FromIPCCopy(f)
	if &p.Data[0] == &f.Bytes[0] {
		t.Errorf("FromIPCCopy must copy, not borrow")
	}
	if string(p.Data) != string(f.Bytes) {
		t.Errorf("content mismatch")
	}
}

func TestProtocolMapping(t *testing.T) {
	cases := []struct {
		proto uint8
		want  string
	}{
		{1, "ICMP"}, {6, "TCP"}, {17, "UDP"}, {58, "ICMPv6"}, {99, "OTHER"},
	}
	for _, c := range cases {
		f := &ipc.PacketFrame{Protocol: c.proto}
		p := parser.FromIPC(f)
		if p.Protocol != c.want {
			t.Errorf("proto=%d → %q, want %q", c.proto, p.Protocol, c.want)
		}
	}
}

// ───── ParseDNS: build a real DNS query frame and round-trip ──────────

func buildDNSQueryFrame(t *testing.T, domain string) []byte {
	t.Helper()
	msg := new(dns.Msg)
	msg.SetQuestion(dns.Fqdn(domain), dns.TypeA)
	dnsBytes, err := msg.Pack()
	if err != nil {
		t.Fatalf("dns pack: %v", err)
	}

	eth := &layers.Ethernet{
		SrcMAC: net.HardwareAddr{0x00, 0x11, 0x22, 0x33, 0x44, 0x55},
		DstMAC: net.HardwareAddr{0xAA, 0xBB, 0xCC, 0xDD, 0xEE, 0xFF},
		EthernetType: layers.EthernetTypeIPv4,
	}
	ip := &layers.IPv4{
		Version: 4, IHL: 5, TTL: 64, Protocol: layers.IPProtocolUDP,
		SrcIP: net.IPv4(10, 0, 0, 1), DstIP: net.IPv4(8, 8, 8, 8),
	}
	udp := &layers.UDP{SrcPort: 54321, DstPort: 53}
	if err := udp.SetNetworkLayerForChecksum(ip); err != nil {
		t.Fatalf("udp checksum: %v", err)
	}

	buf := gopacket.NewSerializeBuffer()
	opts := gopacket.SerializeOptions{FixLengths: true, ComputeChecksums: true}
	if err := gopacket.SerializeLayers(buf, opts, eth, ip, udp, gopacket.Payload(dnsBytes)); err != nil {
		t.Fatalf("serialize: %v", err)
	}
	return buf.Bytes()
}

func TestParseDNS_RealQuery(t *testing.T) {
	raw := buildDNSQueryFrame(t, "example.com")
	pkt := &model.Packet{
		Timestamp: time.Now(),
		Protocol:  "UDP",
		SrcPort:   54321,
		DstPort:   53,
		Data:      raw,
		Length:    len(raw),
	}
	sess, err := parser.ParseDNS(pkt)
	if err != nil {
		t.Fatalf("ParseDNS: %v", err)
	}
	if sess.Type != "DNS" {
		t.Errorf("Type=%q", sess.Type)
	}
	if sess.Domain != "example.com" {
		t.Errorf("Domain=%q, want example.com", sess.Domain)
	}
	if sess.QueryType != "A" {
		t.Errorf("QueryType=%q", sess.QueryType)
	}
}

func TestParseDNS_RejectsNonDNS(t *testing.T) {
	pkt := &model.Packet{Protocol: "TCP", DstPort: 53}
	if _, err := parser.ParseDNS(pkt); err == nil {
		t.Errorf("expected ErrNotDNS for TCP")
	}
	pkt2 := &model.Packet{Protocol: "UDP", DstPort: 80}
	if _, err := parser.ParseDNS(pkt2); err == nil {
		t.Errorf("expected ErrNotDNS for UDP/80")
	}
}

// ───── ParseHTTP: build a real HTTP GET frame ─────────────────────────

func buildHTTPGetFrame(t *testing.T, host, path string) []byte {
	t.Helper()
	httpReq := "GET " + path + " HTTP/1.1\r\nHost: " + host +
		"\r\nUser-Agent: SiteGuardTest/1.0\r\n\r\n"

	eth := &layers.Ethernet{
		SrcMAC: net.HardwareAddr{0x00, 0x11, 0x22, 0x33, 0x44, 0x55},
		DstMAC: net.HardwareAddr{0xAA, 0xBB, 0xCC, 0xDD, 0xEE, 0xFF},
		EthernetType: layers.EthernetTypeIPv4,
	}
	ip := &layers.IPv4{
		Version: 4, IHL: 5, TTL: 64, Protocol: layers.IPProtocolTCP,
		SrcIP: net.IPv4(10, 0, 0, 1), DstIP: net.IPv4(93, 184, 216, 34),
	}
	tcp := &layers.TCP{
		SrcPort: 50000, DstPort: 80, Seq: 1, ACK: true, PSH: true,
		Window: 65535,
	}
	if err := tcp.SetNetworkLayerForChecksum(ip); err != nil {
		t.Fatalf("tcp checksum: %v", err)
	}

	buf := gopacket.NewSerializeBuffer()
	opts := gopacket.SerializeOptions{FixLengths: true, ComputeChecksums: true}
	if err := gopacket.SerializeLayers(buf, opts, eth, ip, tcp, gopacket.Payload([]byte(httpReq))); err != nil {
		t.Fatalf("serialize: %v", err)
	}
	return buf.Bytes()
}

func TestParseHTTP_GetRequest(t *testing.T) {
	raw := buildHTTPGetFrame(t, "example.com", "/index.html")
	pkt := &model.Packet{
		Timestamp: time.Now(),
		Protocol:  "TCP",
		SrcPort:   50000,
		DstPort:   80,
		Data:      raw,
		Length:    len(raw),
	}
	sess, err := parser.ParseHTTP(pkt)
	if err != nil {
		t.Fatalf("ParseHTTP: %v", err)
	}
	if sess.Type != "HTTP" {
		t.Errorf("Type=%q", sess.Type)
	}
	if sess.Method != "GET" {
		t.Errorf("Method=%q", sess.Method)
	}
	if sess.Path != "/index.html" {
		t.Errorf("Path=%q", sess.Path)
	}
	if sess.Host != "example.com" {
		t.Errorf("Host=%q", sess.Host)
	}
	if sess.UserAgent != "SiteGuardTest/1.0" {
		t.Errorf("UserAgent=%q", sess.UserAgent)
	}
}

func TestParseHTTP_RejectsNonHTTPPort(t *testing.T) {
	pkt := &model.Packet{Protocol: "TCP", SrcPort: 22, DstPort: 12345}
	if _, err := parser.ParseHTTP(pkt); err == nil {
		t.Errorf("expected ErrNotHTTP for SSH port")
	}
}

// ───── ParseTLSRecords: minimal record-framing sanity ─────────────────

func TestParseTLSRecords_MinimalRecord(t *testing.T) {
	// One TLS record: type=22 (Handshake), version=0x0303, length=4, payload=4B
	rec := []byte{
		22,                   // ContentType: Handshake
		0x03, 0x03,           // Version: TLS 1.2
		0x00, 0x04,           // Length: 4
		0xDE, 0xAD, 0xBE, 0xEF, // Payload
	}
	records, consumed := parser.ParseTLSRecords(rec)
	if consumed != len(rec) {
		t.Errorf("consumed=%d, want %d", consumed, len(rec))
	}
	if len(records) != 1 {
		t.Fatalf("got %d records, want 1", len(records))
	}
	if records[0].Type != 22 {
		t.Errorf("record type=%d", records[0].Type)
	}
	if len(records[0].Body) != 4 {
		t.Errorf("body len=%d", len(records[0].Body))
	}
}

func TestParseTLSRecords_PartialRecord(t *testing.T) {
	// Header says 100 bytes follow, but we only provide 2 → should consume 0
	rec := []byte{22, 0x03, 0x03, 0x00, 0x64, 0xAA, 0xBB}
	records, consumed := parser.ParseTLSRecords(rec)
	if consumed != 0 {
		t.Errorf("partial record should consume 0, got %d", consumed)
	}
	if len(records) != 0 {
		t.Errorf("partial record should yield 0 records, got %d", len(records))
	}
}
