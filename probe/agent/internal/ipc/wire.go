// Package ipc wire-format definitions, mirroring the Rust capture side
// (probe/capture/src/ipc/wire.rs). All multi-byte integers are little-endian
// since IPC is host-local; agent and capture run on the same machine.
package ipc

import (
	"bytes"
	"encoding/binary"
	"errors"
)

// ───── 常量（与 Rust wire.rs 完全一致）──────────────────────────────────

const (
	WireMagic uint32 = 0x53474346 // "SGCF"
	// WireVersionCurrent is the highest version this agent emits/expects.
	// Receivers accept WireVersionMin..WireVersionCurrent for back-compat.
	// v3 added the nDPI-extracted host_server_name to FlowSnapshotEntry.
	// v4 adds L2 link layer fields (MAC, EtherType, VLAN, ARP, L2Proto).
	WireVersionCurrent uint16 = 6
	WireVersionMin     uint16 = 1

	// 文件头 magic（与 ring.rs 一致）
	RingMagic   uint32 = 0x53475247 // "SGRG"
	RingVersion uint32 = 1

	FrameHeaderSize = 32

	// v1 payload sizes (no nDPI fields).
	PacketPayloadHeaderSizeV1 = 48
	FlowSnapshotEntrySizeV1   = 74

	// v2 payload sizes (+ 16 bytes for master_proto / app_proto / category /
	// ndpi_flags / ndpi_risk).
	PacketPayloadHeaderSizeV2 = 64
	FlowSnapshotEntrySizeV2   = 90
	HeartbeatPayloadSize      = 48

	// v3 payload sizes: FlowSnapshotEntry adds a fixed 96-byte
	// host_server_name buffer at the end. PacketPayload is unchanged.
	HostFieldLen              = 96
	FlowSnapshotEntrySizeV3   = 90 + HostFieldLen // = 186
	PacketPayloadHeaderSizeV3 = 64                // unchanged from v2

	// v4 payload sizes: adds L2 link layer fields + L3 protocol info.
	// PacketPayload: +36 bytes (6+6+2+2+1+1+2+1+1+1+1+4+4+1+3 = 36)
	// FlowSnapshotEntry: +24 bytes (6+6+2+2+1+1+2+1+1+1+1 = 24)
	PacketPayloadHeaderSize = 100 // v4
	FlowSnapshotEntrySizeV4 = 210 // v4: 186 + 24

	// v5 payload sizes: adds security extraction fields.
	// FlowSnapshotEntry: +122 bytes (16+16+64+1+1+2+20+2+2pad = 122)
	FlowSnapshotEntrySizeV5 = 332 // v5: 210 + 122

	// v6 payload sizes: adds extended nDPI fields.
	// +444 bytes (1+3pad+37+3pad+32+32+16+64+64+64+64+32+32)
	FlowSnapshotEntrySize = 776 // v6: 332 + 444

	// PacketPayload nDPI flag bits (mirror probe/capture/src/worker.rs).
	NdpiFlagFinal    uint16 = 1 << 0
	NdpiFlagFirstPkt uint16 = 1 << 1

	// L2 flags bits (l2_flags field in v4 wire format)
	L2FlagBroadcast uint8 = 1 << 0
	L2FlagMulticast uint8 = 1 << 1
	L2FlagHasL3     uint8 = 1 << 2

	// Header (ring file) 大小
	RingHeaderSize = 256

	// 4 个 cache-line 隔离的字段在 ring header 中的偏移
	RingHdrOffMagic     = 0
	RingHdrOffVersion   = 4
	RingHdrOffCapacity  = 8
	RingHdrOffSlotSize  = 12
	RingHdrOffWriteIdx  = 64  // 第 2 个 cache line
	RingHdrOffReadIdx   = 128 // 第 3 个 cache line
	RingHdrOffDropCount = 192 // 第 4 个 cache line
)

// FrameType 与 Rust 端 enum 对齐
type FrameType uint16

const (
	FrameTypePacket       FrameType = 1
	FrameTypeFlowSnapshot FrameType = 2
	FrameTypeHeartbeat    FrameType = 3
)

func (t FrameType) String() string {
	switch t {
	case FrameTypePacket:
		return "packet"
	case FrameTypeFlowSnapshot:
		return "flow_snapshot"
	case FrameTypeHeartbeat:
		return "heartbeat"
	default:
		return "unknown"
	}
}

// ───── Frame 顶层结构（解码后给业务层）────────────────────────────────

// FrameHeader is the 32-byte fixed header at the start of every wire frame.
type FrameHeader struct {
	Magic      uint32
	Version    uint16
	Type       FrameType
	Flags      uint32
	TsNs       uint64
	PayloadLen uint32
	FlowHash   uint64
}

// PacketFrame is the decoded form of a FrameTypePacket frame.
//
// Bytes is a slice into the SHM ring memory — DO NOT retain past the handler
// callback. Copy if you need to keep it.
//
// MasterProto / AppProto / Category / NdpiFlags / NdpiRisk are populated
// from the capture-side nDPI engine (wire v2). For v1 frames these are 0.
type PacketFrame struct {
	TsNs     uint64
	FlowHash uint64

	SrcIP    [16]byte
	DstIP    [16]byte
	SrcPort  uint16
	DstPort  uint16
	Protocol uint8
	IsV6     bool
	OrigLen  uint32
	CapLen   uint32

	// nDPI classification (v2). All zero on v1 frames.
	MasterProto uint16
	AppProto    uint16
	Category    uint16
	NdpiFlags   uint16
	NdpiRisk    uint64

	// L2 link layer fields (v4). Zero on v1/v2/v3 frames.
	SrcMAC         [6]byte
	DstMAC         [6]byte
	EtherType      uint16
	InnerEtherType uint16
	L2Proto        uint8
	VlanDepth      uint8
	VlanID         uint16
	L2Flags        uint8
	ArpOp          uint8
	L3Proto        uint8 // L3 protocol classification (TCP/UDP/ICMP/GRE/ESP/OSPF/VRRP...)
	Icmpv6Type     uint8 // ICMPv6 message type (RA/RS/NS/NA/Echo...)
	ArpSenderIP    [4]byte
	ArpTargetIP    [4]byte
	Ipv6ExtMask    uint8 // bit0=HBH, bit1=Routing, bit2=Fragment, bit3=Dest, bit4=AH, bit5=ESP

	// Bytes references the raw frame inside the SHM ring (CapLen bytes).
	// Lifetime: only valid during the current Handler invocation.
	Bytes []byte
}

// NdpiFinal returns true when the capture-side nDPI engine has decided
// on this flow's protocol and won't change its mind. Use this to gate
// alerting / persistence on the agent side.
func (p *PacketFrame) NdpiFinal() bool { return p.NdpiFlags&NdpiFlagFinal != 0 }

// FlowSnapshotFrame is one flow record from a FrameTypeFlowSnapshot frame.
type FlowSnapshotFrame struct {
	TsNs     uint64
	FlowHash uint64

	SrcIP       [16]byte
	DstIP       [16]byte
	SrcPort     uint16
	DstPort     uint16
	Protocol    uint8
	IsV6        bool
	Packets     uint64
	Bytes       uint64
	FirstSeenNs uint64
	LastSeenNs  uint64

	// nDPI classification (v2). All zero on v1 frames.
	MasterProto uint16
	AppProto    uint16
	Category    uint16
	NdpiFlags   uint16
	NdpiRisk    uint64

	// nDPI host_server_name (v3). DNS query / HTTP Host / TLS SNI /
	// QUIC SNI — universal hostname dimension. Empty on v1/v2 frames
	// or when nDPI hasn't seen one for this flow yet.
	Host string

	// L2 link layer fields (v4). Zero on v1/v2/v3 frames.
	SrcMAC         [6]byte
	DstMAC         [6]byte
	EtherType      uint16
	InnerEtherType uint16
	L2Proto        uint8
	VlanDepth      uint8
	VlanID         uint16
	L2Flags        uint8
	L3Proto        uint8 // L3 protocol classification
	Icmpv6Type     uint8 // ICMPv6 message type
	Ipv6ExtMask    uint8 // IPv6 extension header bitmask

	// Security extraction fields (v5). Zero on v1/v2/v3/v4 frames.
	JA3Hash        [16]byte // JA3 client fingerprint (MD5)
	JA3SHash       [16]byte // JA3S server fingerprint (MD5)
	DNSAnswers     [64]byte // up to 4 IPv4/IPv6 answer IPs
	DNSAnswerCount uint8    // number of DNS answers
	HTTPMethod     uint8    // 0=unknown, 1=GET, 2=POST, ...
	HTTPStatus     uint16   // HTTP response status code
	TLSCertSHA1    [20]byte // first cert SHA1 (TLS 1.2)
	TLSVersion     uint16   // 0x0303=TLS1.2, 0x0304=TLS1.3

	// Extended nDPI fields (v6). Zero on older frames.
	Confidence      uint8  // ndpi_confidence_t
	JA4Client       string // JA4 fingerprint (up to 37 chars)
	SSHHasshClient  string // SSH HASSH client (32-char hex)
	SSHHasshServer  string // SSH HASSH server (32-char hex)
	TLSAlpn         string // negotiated ALPN (up to 16 chars)
	TLSIssuerDN     string // TLS cert issuer DN
	TLSSubjectDN    string // TLS cert subject DN
	HTTPUrl         string // HTTP request URL
	HTTPUserAgent   string // HTTP User-Agent
	HTTPContentType string // HTTP response Content-Type
	HTTPServer      string // HTTP response Server header
}

// HeartbeatFrame is the decoded form of a FrameTypeHeartbeat frame.
type HeartbeatFrame struct {
	TsNs      uint64
	WorkerID  uint32
	RxPackets uint64
	RxBytes   uint64
	IPCPushed uint64
	IPCDrops  uint64
	FlowCount uint64
}

// ───── 解码 helpers ─────────────────────────────────────────────────────

var (
	ErrShortFrame   = errors.New("ipc: frame shorter than header")
	ErrBadMagic     = errors.New("ipc: bad magic in frame header")
	ErrBadVersion   = errors.New("ipc: unsupported wire version")
	ErrPayloadShort = errors.New("ipc: payload shorter than declared")
	ErrUnknownType  = errors.New("ipc: unknown frame type")
)

// trimNul trims a NUL-padded byte slice to a Go string.
func trimNul(b []byte) string {
	n := bytes.IndexByte(b, 0)
	if n < 0 {
		n = len(b)
	}
	if n == 0 {
		return ""
	}
	return string(b[:n])
}

// DecodeHeader parses the first 32 bytes of `b` as a FrameHeader.
// It validates magic + version.
func DecodeHeader(b []byte) (FrameHeader, error) {
	if len(b) < FrameHeaderSize {
		return FrameHeader{}, ErrShortFrame
	}
	h := FrameHeader{
		Magic:      binary.LittleEndian.Uint32(b[0:4]),
		Version:    binary.LittleEndian.Uint16(b[4:6]),
		Type:       FrameType(binary.LittleEndian.Uint16(b[6:8])),
		Flags:      binary.LittleEndian.Uint32(b[8:12]),
		TsNs:       binary.LittleEndian.Uint64(b[12:20]),
		PayloadLen: binary.LittleEndian.Uint32(b[20:24]),
		FlowHash:   binary.LittleEndian.Uint64(b[24:32]),
	}
	if h.Magic != WireMagic {
		return h, ErrBadMagic
	}
	if h.Version < WireVersionMin || h.Version > WireVersionCurrent {
		return h, ErrBadVersion
	}
	return h, nil
}

// WireVersion is kept as a deprecated alias for code that referenced the
// old single-version constant. New code should use WireVersionCurrent /
// WireVersionMin.
//
// Deprecated: use WireVersionCurrent.
const WireVersion = WireVersionCurrent

// DecodePacket parses a Packet frame body starting at offset FrameHeaderSize.
// `payload` must be the slice [FrameHeaderSize : FrameHeaderSize+h.PayloadLen].
//
// Supports v1..v4 wire formats by inspecting h.Version. Older versions leave
// newer fields zero-valued.
func DecodePacket(h FrameHeader, payload []byte) (PacketFrame, error) {
	headerSize := PacketPayloadHeaderSize // v4
	switch {
	case h.Version <= 1:
		headerSize = PacketPayloadHeaderSizeV1
	case h.Version <= 3:
		headerSize = PacketPayloadHeaderSizeV2
	}
	if len(payload) < headerSize {
		return PacketFrame{}, ErrPayloadShort
	}
	var pf PacketFrame
	pf.TsNs = h.TsNs
	pf.FlowHash = h.FlowHash
	copy(pf.SrcIP[:], payload[0:16])
	copy(pf.DstIP[:], payload[16:32])
	pf.SrcPort = binary.LittleEndian.Uint16(payload[32:34])
	pf.DstPort = binary.LittleEndian.Uint16(payload[34:36])
	pf.Protocol = payload[36]
	pf.IsV6 = payload[37] != 0
	// payload[38:40] = _pad
	pf.OrigLen = binary.LittleEndian.Uint32(payload[40:44])
	pf.CapLen = binary.LittleEndian.Uint32(payload[44:48])

	if h.Version >= 2 {
		pf.MasterProto = binary.LittleEndian.Uint16(payload[48:50])
		pf.AppProto = binary.LittleEndian.Uint16(payload[50:52])
		pf.Category = binary.LittleEndian.Uint16(payload[52:54])
		pf.NdpiFlags = binary.LittleEndian.Uint16(payload[54:56])
		pf.NdpiRisk = binary.LittleEndian.Uint64(payload[56:64])
	}

	if h.Version >= 4 {
		copy(pf.SrcMAC[:], payload[64:70])
		copy(pf.DstMAC[:], payload[70:76])
		pf.EtherType = binary.LittleEndian.Uint16(payload[76:78])
		pf.InnerEtherType = binary.LittleEndian.Uint16(payload[78:80])
		pf.L2Proto = payload[80]
		pf.VlanDepth = payload[81]
		pf.VlanID = binary.LittleEndian.Uint16(payload[82:84])
		pf.L2Flags = payload[84]
		pf.ArpOp = payload[85]
		pf.L3Proto = payload[86]
		pf.Icmpv6Type = payload[87]
		copy(pf.ArpSenderIP[:], payload[88:92])
		copy(pf.ArpTargetIP[:], payload[92:96])
		if len(payload) > 96 {
			pf.Ipv6ExtMask = payload[96]
		}
	}

	bytesStart := headerSize
	bytesEnd := bytesStart + int(pf.CapLen)
	if bytesEnd > len(payload) {
		return pf, ErrPayloadShort
	}
	pf.Bytes = payload[bytesStart:bytesEnd]
	return pf, nil
}

// DecodeFlowSnapshot parses a FlowSnapshot frame body. PayloadLen is exactly
// one FlowSnapshotEntry (current capture impl pushes one entry per frame).
// Supports v1 (74B), v2 (90B), v3 (186B), v4 (210B), v5 (332B), v6 (776B).
func DecodeFlowSnapshot(h FrameHeader, payload []byte) (FlowSnapshotFrame, error) {
	entrySize := FlowSnapshotEntrySize // v6
	switch {
	case h.Version <= 1:
		entrySize = FlowSnapshotEntrySizeV1
	case h.Version == 2:
		entrySize = FlowSnapshotEntrySizeV2
	case h.Version == 3:
		entrySize = FlowSnapshotEntrySizeV3
	case h.Version == 4:
		entrySize = FlowSnapshotEntrySizeV4
	case h.Version == 5:
		entrySize = FlowSnapshotEntrySizeV5
	}
	if len(payload) < entrySize {
		return FlowSnapshotFrame{}, ErrPayloadShort
	}
	var f FlowSnapshotFrame
	f.TsNs = h.TsNs
	f.FlowHash = h.FlowHash
	copy(f.SrcIP[:], payload[0:16])
	copy(f.DstIP[:], payload[16:32])
	f.SrcPort = binary.LittleEndian.Uint16(payload[32:34])
	f.DstPort = binary.LittleEndian.Uint16(payload[34:36])
	f.Protocol = payload[36]
	f.IsV6 = payload[37] != 0
	// payload[38:42] = _pad
	f.Packets = binary.LittleEndian.Uint64(payload[42:50])
	f.Bytes = binary.LittleEndian.Uint64(payload[50:58])
	f.FirstSeenNs = binary.LittleEndian.Uint64(payload[58:66])
	f.LastSeenNs = binary.LittleEndian.Uint64(payload[66:74])
	if h.Version >= 2 {
		f.MasterProto = binary.LittleEndian.Uint16(payload[74:76])
		f.AppProto = binary.LittleEndian.Uint16(payload[76:78])
		f.Category = binary.LittleEndian.Uint16(payload[78:80])
		f.NdpiFlags = binary.LittleEndian.Uint16(payload[80:82])
		f.NdpiRisk = binary.LittleEndian.Uint64(payload[82:90])
	}
	if h.Version >= 3 {
		// payload[90:90+96] = host_server_name, NUL-padded.
		hostBytes := payload[90 : 90+HostFieldLen]
		n := bytes.IndexByte(hostBytes, 0)
		if n < 0 {
			n = HostFieldLen
		}
		if n > 0 {
			f.Host = string(hostBytes[:n])
		}
	}
	if h.Version >= 4 {
		off := 90 + HostFieldLen // = 186
		copy(f.SrcMAC[:], payload[off:off+6])
		copy(f.DstMAC[:], payload[off+6:off+12])
		f.EtherType = binary.LittleEndian.Uint16(payload[off+12 : off+14])
		f.InnerEtherType = binary.LittleEndian.Uint16(payload[off+14 : off+16])
		f.L2Proto = payload[off+16]
		f.VlanDepth = payload[off+17]
		f.VlanID = binary.LittleEndian.Uint16(payload[off+18 : off+20])
		f.L2Flags = payload[off+20]
		f.L3Proto = payload[off+21]
		f.Icmpv6Type = payload[off+22]
		f.Ipv6ExtMask = payload[off+23]
	}
	if h.Version >= 5 {
		off := 90 + HostFieldLen + 24 // = 210
		copy(f.JA3Hash[:], payload[off:off+16])
		copy(f.JA3SHash[:], payload[off+16:off+32])
		copy(f.DNSAnswers[:], payload[off+32:off+96])
		f.DNSAnswerCount = payload[off+96]
		f.HTTPMethod = payload[off+97]
		f.HTTPStatus = binary.LittleEndian.Uint16(payload[off+98 : off+100])
		copy(f.TLSCertSHA1[:], payload[off+100:off+120])
		f.TLSVersion = binary.LittleEndian.Uint16(payload[off+120 : off+122])
	}
	if h.Version >= 6 {
		off := 332 // v5 size
		f.Confidence = payload[off]
		// off+1..off+4 = _pad_v6
		f.JA4Client = trimNul(payload[off+4 : off+4+37])
		// off+41..off+44 = _pad_v6b
		f.SSHHasshClient = trimNul(payload[off+44 : off+44+32])
		f.SSHHasshServer = trimNul(payload[off+76 : off+76+32])
		f.TLSAlpn = trimNul(payload[off+108 : off+108+16])
		f.TLSIssuerDN = trimNul(payload[off+124 : off+124+64])
		f.TLSSubjectDN = trimNul(payload[off+188 : off+188+64])
		f.HTTPUrl = trimNul(payload[off+252 : off+252+64])
		f.HTTPUserAgent = trimNul(payload[off+316 : off+316+64])
		f.HTTPContentType = trimNul(payload[off+380 : off+380+32])
		f.HTTPServer = trimNul(payload[off+412 : off+412+32])
	}
	return f, nil
}

// DecodeHeartbeat parses a Heartbeat frame body.
func DecodeHeartbeat(h FrameHeader, payload []byte) (HeartbeatFrame, error) {
	if len(payload) < HeartbeatPayloadSize {
		return HeartbeatFrame{}, ErrPayloadShort
	}
	return HeartbeatFrame{
		TsNs:     h.TsNs,
		WorkerID: binary.LittleEndian.Uint32(payload[0:4]),
		// payload[4:8] = _pad
		RxPackets: binary.LittleEndian.Uint64(payload[8:16]),
		RxBytes:   binary.LittleEndian.Uint64(payload[16:24]),
		IPCPushed: binary.LittleEndian.Uint64(payload[24:32]),
		IPCDrops:  binary.LittleEndian.Uint64(payload[32:40]),
		FlowCount: binary.LittleEndian.Uint64(payload[40:48]),
	}, nil
}
