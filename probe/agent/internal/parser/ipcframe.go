// SiteGuard-specific adapter: bridge between the binary `ipc.PacketFrame`
// (from Rust capture via SHM) and NetVisor-style `model.Packet`.
//
// NetVisor parser was written against `*model.Packet` with stringified IPs
// and protocol names. Rather than rewrite every parser, we synthesize a
// `model.Packet` from the IPC frame.
//
// LIFETIME WARNING: `pkt.Data` aliases the SHM ring slot. It is only valid
// inside the IPC Handler callback. Do not retain `pkt.Data` past it; either
// finish parsing synchronously (emit `*model.Session` which does NOT keep
// raw bytes), or copy first via `FromIPCCopy`.

package parser

import (
	"net"
	"time"

	"siteguard/probe/agent/internal/ipc"
	"siteguard/probe/agent/pkg/model"
)

// FromIPC converts an IPC PacketFrame into a model.Packet without copying
// the raw ethernet bytes. The returned packet borrows from `f.Bytes` and
// MUST only be used within the current Handler callback.
func FromIPC(f *ipc.PacketFrame) *model.Packet {
	return &model.Packet{
		Timestamp:  time.Unix(0, int64(f.TsNs)),
		Length:     int(f.OrigLen),
		CaptureLen: int(f.CapLen),
		SrcIP:      ipString(f.SrcIP[:], f.IsV6),
		DstIP:      ipString(f.DstIP[:], f.IsV6),
		SrcPort:    f.SrcPort,
		DstPort:    f.DstPort,
		Protocol:   protocolName(f.Protocol),
		Data:       f.Bytes, // borrowed; do not retain past Handler call
	}
}

// FromIPCCopy is like FromIPC but copies the raw ethernet bytes so the
// resulting Packet outlives the Handler invocation. Use this if you need
// to queue the packet for asynchronous processing.
func FromIPCCopy(f *ipc.PacketFrame) *model.Packet {
	pkt := FromIPC(f)
	if pkt.Data != nil {
		buf := make([]byte, len(pkt.Data))
		copy(buf, pkt.Data)
		pkt.Data = buf
	}
	return pkt
}

func ipString(raw []byte, isV6 bool) string {
	if isV6 {
		return net.IP(raw[:16]).String()
	}
	// IPv4: capture writes the v4 address in the first 4 bytes, rest zero
	return net.IP(raw[:4]).String()
}

// protocolName mirrors NetVisor's gopacket-based string protocol names so
// downstream parsers (ParseDNS/HTTP/ICMP) can keep their existing checks.
func protocolName(p uint8) string {
	switch p {
	case 1:
		return "ICMP"
	case 6:
		return "TCP"
	case 17:
		return "UDP"
	case 58:
		return "ICMPv6"
	default:
		return "OTHER"
	}
}
