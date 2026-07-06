// tls_stream.go: high-level adapter that turns a reassembled TCP byte stream
// into model.Session entries.
//
// Designed to be called by the dispatcher after reassembly:
//
//   sessions, consumed := parser.ParseTLSStream(p, halfStream.Bytes())
//   halfStream.Consume(consumed)
//   for _, s := range sessions { caches.TLS.Push(s) }
//
// Returns:
//   - sessions: zero or more (Client Hello → JA3+SNI, Certificate → cert SHA1)
//   - consumed: how many bytes from the head of buf were turned into complete
//     records and can be released by the reassembly layer
//
// Implementation: walks the stream as TLS records, accumulates Handshake
// bodies across records (handshake messages may be fragmented), then parses
// the concatenated handshake stream.

package parser

import (
	"time"

	"netsentry/probe/agent/pkg/model"
)

// TLS record types we care about.
const (
	tlsRecordHandshake = 22
)

// ParseTLSStream extracts TLS evidence (Client Hello → SNI/JA3, Certificate →
// SHA1) from a half-stream byte buffer. Returns one *model.Session per piece
// of evidence found, plus the number of bytes consumed from the buffer head.
//
// The input `pkt` provides the 5-tuple and timestamp (used to fill the Session
// fields). `buf` is the accumulated half-stream bytes — caller passes the full
// buffer and shrinks it by `consumed` after this call returns.
func ParseTLSStream(pkt *model.Packet, buf []byte) (sessions []*model.Session, consumed int) {
	records, recConsumed := ParseTLSRecords(buf)
	if recConsumed == 0 {
		return nil, 0
	}

	// Concatenate Handshake record bodies so we can parse handshake messages
	// that span multiple records (rare but spec-allowed; common when client
	// sends very large extension lists).
	var handshakeStream []byte
	for _, r := range records {
		if r.Type == tlsRecordHandshake {
			handshakeStream = append(handshakeStream, r.Body...)
		}
	}
	if len(handshakeStream) == 0 {
		return nil, recConsumed
	}

	results, _ := ParseTLSHandshakeMessagesFromBuffer(handshakeStream)
	if len(results) == 0 {
		return nil, recConsumed
	}

	ts := pkt.Timestamp
	if ts.IsZero() {
		ts = time.Now()
	}
	ft := model.FiveTuple{
		SrcIP:    pkt.SrcIP,
		DstIP:    pkt.DstIP,
		SrcPort:  pkt.SrcPort,
		DstPort:  pkt.DstPort,
		Protocol: pkt.Protocol,
	}
	for _, r := range results {
		s := &model.Session{
			Timestamp:   ts,
			FiveTuple:   ft,
			Type:        "TLS",
			SNI:         r.SNI,
			JA3:         r.JA3MD5,
			CertSHA1:    r.CertSHA1,
			Domain:      r.SNI,
			PayloadSize: len(buf),
			TTL:         ts.Add(7 * 24 * time.Hour),

			TLSVersion:     r.TLSVersion,
			CipherSuite:    r.CipherSuite,
			ALPN:           r.ALPN,
			JA3S:           r.JA3S,
			CertSubject:    r.CertSubject,
			CertIssuer:     r.CertIssuer,
			CertNotBefore:  r.CertNotBefore,
			CertNotAfter:   r.CertNotAfter,
			CertSelfSigned: r.CertSelfSigned,
		}
		sessions = append(sessions, s)
	}
	return sessions, recConsumed
}
