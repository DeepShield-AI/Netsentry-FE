package parser

// http2.go — HTTP/2 frame parser (L7 enhancement).
//
// HTTP/2 starts with a "PRI * HTTP/2.0\r\n\r\nSM\r\n\r\n" connection preface
// followed by SETTINGS frames. After that, HEADERS frames carry request/response
// metadata (HPACK-encoded, so we can only extract the frame structure, not the
// header values without a full HPACK decoder).
//
// This parser detects HTTP/2 traffic and extracts frame-level metadata:
//   - Frame type (SETTINGS, HEADERS, DATA, RST_STREAM, etc.)
//   - Stream ID
//   - Frame length
//   - Whether this is the connection preface (client-side)
//
// HPACK header values (method, path, host, status) require a full HPACK
// decoder. For the baseline we extract what we can from the wire format
// and leave HPACK for a future enhancement.

import (
	"encoding/binary"
	"errors"
	"strings"
	"time"

	"netsentry/probe/agent/pkg/model"

	"github.com/google/gopacket"
	"github.com/google/gopacket/layers"
)

var ErrNotHTTP2 = errors.New("not an HTTP/2 packet")

// HTTP/2 connection preface (client sends this first).
const http2Preface = "PRI * HTTP/2.0\r\n\r\nSM\r\n\r\n"

// HTTP/2 frame types.
const (
	h2FrameData         = 0x0
	h2FrameHeaders      = 0x1
	h2FramePriority     = 0x2
	h2FrameRSTStream    = 0x3
	h2FrameSettings     = 0x4
	h2FramePushPromise  = 0x5
	h2FramePing         = 0x6
	h2FrameGoAway       = 0x7
	h2FrameWindowUpdate = 0x8
	h2FrameContinuation = 0x9
)

var h2FrameTypeNames = map[uint8]string{
	h2FrameData:         "DATA",
	h2FrameHeaders:      "HEADERS",
	h2FramePriority:     "PRIORITY",
	h2FrameRSTStream:    "RST_STREAM",
	h2FrameSettings:     "SETTINGS",
	h2FramePushPromise:  "PUSH_PROMISE",
	h2FramePing:         "PING",
	h2FrameGoAway:       "GOAWAY",
	h2FrameWindowUpdate: "WINDOW_UPDATE",
	h2FrameContinuation: "CONTINUATION",
}

// HTTP2Result holds extracted HTTP/2 frame metadata.
type HTTP2Result struct {
	IsPreface   bool   // true if this packet contains the connection preface
	FrameType   string // frame type name
	StreamID    uint32 // stream identifier (bit 0 reserved)
	FrameLength uint32 // frame payload length
	Flags       uint8  // frame flags
	EndStream   bool   // END_STREAM flag set
	EndHeaders  bool   // END_HEADERS flag set
	HasSettings bool   // SETTINGS frame present
	HasGoAway   bool   // GOAWAY frame present
}

// ParseHTTP2 detects and parses HTTP/2 frames from a TCP payload.
// Returns nil if the payload is not HTTP/2.
func ParseHTTP2(pkt *model.Packet) (*model.Session, error) {
	if pkt.Protocol != "TCP" {
		return nil, ErrNotHTTP2
	}

	// HTTP/2 typically runs on 443 (h2) or 80 (h2c upgrade) or 8080/8000
	isH2Port := pkt.SrcPort == 443 || pkt.DstPort == 443 ||
		pkt.SrcPort == 80 || pkt.DstPort == 80 ||
		pkt.SrcPort == 8080 || pkt.DstPort == 8080
	if !isH2Port {
		return nil, ErrNotHTTP2
	}

	packet := gopacket.NewPacket(pkt.Data, layers.LayerTypeEthernet, gopacket.Default)
	tcpLayer := packet.Layer(layers.LayerTypeTCP)
	if tcpLayer == nil {
		return nil, ErrNotHTTP2
	}
	tcp, _ := tcpLayer.(*layers.TCP)
	payload := tcp.Payload
	if len(payload) == 0 {
		return nil, ErrNotHTTP2
	}

	// Check for connection preface (client-initiated)
	isPreface := strings.HasPrefix(string(payload), http2Preface)

	// Quick validation: must have either the preface or a valid first frame
	// header with a known frame type to avoid false positives on arbitrary
	// TCP payloads that happen to be on port 80/443.
	if !isPreface {
		if len(payload) < 9 {
			return nil, ErrNotHTTP2
		}
		firstFrameType := payload[3]
		if _, ok := h2FrameTypeNames[firstFrameType]; !ok {
			return nil, ErrNotHTTP2
		}
		firstStreamID := binary.BigEndian.Uint32(payload[5:9]) & 0x7FFFFFFF
		// SETTINGS on stream 0 is the expected first server frame
		if firstFrameType != h2FrameSettings || firstStreamID != 0 {
			return nil, ErrNotHTTP2
		}
	}

	var results []HTTP2Result
	offset := 0

	if isPreface {
		results = append(results, HTTP2Result{IsPreface: true})
		offset = len(http2Preface)
	}

	// Parse HTTP/2 frames (9-byte header: length(3) + type(1) + flags(1) + streamID(4))
	const maxFrames = 32 // cap iterations to avoid runaway parsing
	for i := 0; offset+9 <= len(payload) && i < maxFrames; i++ {
		frameLen := uint32(payload[offset])<<16 | uint32(payload[offset+1])<<8 | uint32(payload[offset+2])
		frameType := payload[offset+3]
		flags := payload[offset+4]
		streamID := binary.BigEndian.Uint32(payload[offset+5:offset+9]) & 0x7FFFFFFF

		// Sanity: frame length should not exceed 16 MB (HTTP/2 spec max)
		if frameLen > 16*1024*1024 {
			break
		}

		result := HTTP2Result{
			FrameType:   h2FrameTypeNames[frameType],
			StreamID:    streamID,
			FrameLength: frameLen,
			Flags:       flags,
			EndStream:   flags&0x1 != 0,
			EndHeaders:  flags&0x4 != 0,
			HasSettings: frameType == h2FrameSettings,
			HasGoAway:   frameType == h2FrameGoAway,
		}
		results = append(results, result)

		// Advance past frame header + payload
		offset += 9 + int(frameLen)
	}

	if len(results) == 0 {
		return nil, ErrNotHTTP2
	}

	// Build session from the first meaningful frame
	session := &model.Session{
		Timestamp: pkt.Timestamp,
		FiveTuple: model.FiveTuple{
			SrcIP:    pkt.SrcIP,
			DstIP:    pkt.DstIP,
			SrcPort:  pkt.SrcPort,
			DstPort:  pkt.DstPort,
			Protocol: "TCP",
		},
		Type:        "HTTP2",
		PayloadSize: len(payload),
		TTL:         pkt.Timestamp.Add(7 * 24 * time.Hour),

		ProcessPID:  pkt.ProcessPID,
		ProcessName: pkt.ProcessName,
		ProcessExe:  pkt.ProcessExe,
	}

	// Extract metadata from frames
	for _, r := range results {
		if r.IsPreface {
			session.Method = "H2_PREFACE"
			continue
		}
		if r.FrameType == "HEADERS" && r.StreamID > 0 {
			// First HEADERS frame on a stream is the request
			if session.Method == "" || session.Method == "H2_PREFACE" {
				session.Method = "H2_HEADERS"
			}
		}
		if r.FrameType == "RST_STREAM" {
			session.StatusCode = 503 // approximate: stream reset
		}
		if r.FrameType == "GOAWAY" {
			session.StatusCode = 502 // approximate: connection going away
		}
	}

	return session, nil
}
