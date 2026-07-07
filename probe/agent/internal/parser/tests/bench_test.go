package parser_test

import (
	"testing"
	"time"

	"netsentry/probe/agent/internal/parser"
)

// BenchmarkIsHTTPData measures the zero-alloc HTTP prefix check.
func BenchmarkIsHTTPData(b *testing.B) {
	data := []byte("GET /index.html HTTP/1.1\r\nHost: example.com\r\n\r\n")
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		parser.IsHTTPData(data)
	}
}

// BenchmarkIsHTTPData_NonHTTP measures rejection of non-HTTP data.
func BenchmarkIsHTTPData_NonHTTP(b *testing.B) {
	data := []byte("\x16\x03\x01\x00\xf1\x01\x00\x00\xed") // TLS ClientHello
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		parser.IsHTTPData(data)
	}
}

// BenchmarkParseHTTPPayload_GET benchmarks the zero-alloc HTTP GET parser.
func BenchmarkParseHTTPPayload_GET(b *testing.B) {
	payload := []byte("GET /api/v1/users?page=1 HTTP/1.1\r\nHost: api.example.com\r\nUser-Agent: bench/1.0\r\nContent-Type: text/html\r\n\r\n")
	now := time.Now()
	b.ResetTimer()
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		parser.ParseHTTPPayload(payload, "10.0.0.1", "10.0.0.2", 12345, 80, now)
	}
}

// BenchmarkParseHTTPPayload_Response benchmarks HTTP response parsing.
func BenchmarkParseHTTPPayload_Response(b *testing.B) {
	payload := []byte("HTTP/1.1 200 OK\r\nContent-Type: application/json\r\nContent-Length: 42\r\n\r\n")
	now := time.Now()
	b.ResetTimer()
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		parser.ParseHTTPPayload(payload, "10.0.0.2", "10.0.0.1", 80, 12345, now)
	}
}

// BenchmarkL4Payload_TCP benchmarks zero-alloc L4 payload extraction.
func BenchmarkL4Payload_TCP(b *testing.B) {
	// Minimal Ethernet + IPv4 + TCP frame (14+20+20+10 bytes payload)
	frame := make([]byte, 64)
	// Ethernet header (14 bytes) — EtherType IPv4
	frame[12] = 0x08
	frame[13] = 0x00
	// IPv4 header (20 bytes) — version+IHL=0x45, protocol=6 (TCP)
	frame[14] = 0x45
	frame[23] = 6 // protocol TCP
	// TCP header (20 bytes) — data offset = 5 (20 bytes)
	frame[34+12] = 0x50 // data offset = 5 << 4

	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		parser.L4Payload(frame, false, 6, 0)
	}
}

// BenchmarkL4PayloadTCP benchmarks combined TCP flags+payload extraction.
func BenchmarkL4PayloadTCP(b *testing.B) {
	frame := make([]byte, 64)
	frame[12] = 0x08
	frame[13] = 0x00
	frame[14] = 0x45
	frame[23] = 6
	frame[34+12] = 0x50
	frame[34+13] = 0x02 // SYN flag

	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		parser.L4PayloadTCP(frame, false, 0)
	}
}

// BenchmarkParseDNSPayload benchmarks DNS parsing with pooled Msg.
func BenchmarkParseDNSPayload(b *testing.B) {
	// Minimal DNS query: ID=0x1234, flags=0x0100 (standard query),
	// 1 question, 0 answers/ns/extra, QNAME=example.com, QTYPE=A, QCLASS=IN
	payload := []byte{
		0x12, 0x34, 0x01, 0x00, 0x00, 0x01, 0x00, 0x00,
		0x00, 0x00, 0x00, 0x00, 0x07, 0x65, 0x78, 0x61,
		0x6d, 0x70, 0x6c, 0x65, 0x03, 0x63, 0x6f, 0x6d,
		0x00, 0x00, 0x01, 0x00, 0x01,
	}
	now := time.Now()
	b.ResetTimer()
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		parser.ParseDNSPayload(payload, "10.0.0.1", "10.0.0.53", 12345, 53, now)
	}
}
