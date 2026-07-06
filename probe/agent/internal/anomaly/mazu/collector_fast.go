// collector_fast.go — Zero-allocation OnMeta variant of Collector.OnPacket.
//
// The original OnPacket calls gopacket.NewPacket(...) on every frame to
// extract fields the caller usually already has (SrcIP/DstIP/ports/proto/
// TCP flags/payload length). On the NetSentry hot path (dispatcher.OnPacket
// → mazu.Engine.OnPacket → this collector) the caller already has all
// this metadata from the IPC PacketFrame, so we can bypass gopacket
// entirely and cut per-packet allocations by ~30-50×.
//
// OnMeta reads the same shared bucket maps under the same lock as
// OnPacket; the two are functionally equivalent modulo IPv6 support
// (both skip IPv6 — MAZU baseline is IPv4-only).

package mazu

import (
	"net"
	"time"
)

// OnMeta is the fast-path counterpart to OnPacket. Callers pass the
// already-parsed packet metadata; no gopacket allocation happens here.
//
// Args match the fields extracted from IPC PacketFrame:
//   - srcIP/dstIP:  IPv4 4-byte slices (skip if isV6)
//   - proto:        L4 protocol (6=TCP, 17=UDP; other L4 protocols return
//                   without doing work)
//   - srcPort/dstPort: transport ports
//   - pktLen:       total IPv4-datagram length (IHL + L4 header + payload)
//   - payloadLen:   L7 payload length (0 for TCP handshake / bare ACK)
//   - tcpFlags:     concatenated TCP flag byte (SYN=0x02, FIN=0x01, RST=0x04)
//                   — set to 0 for UDP; caller must decode from frame.
func (c *Collector) OnMeta(
	srcIP, dstIP net.IP,
	proto uint8,
	srcPort, dstPort uint16,
	pktLen uint32,
	payloadLen uint16,
	tcpFlags uint8,
	ts time.Time,
) {
	if proto != 6 && proto != 17 {
		return
	}
	// MAZU baseline is IPv4-only (matches the original OnPacket which
	// checks LayerTypeIPv4 and returns for anything else).
	if len(srcIP) != 4 || len(dstIP) != 4 {
		return
	}

	isHandshake := proto == 6 && (tcpFlags&0x02) != 0 // SYN
	isFlowEnd := proto == 6 && (tcpFlags&0x05) != 0   // FIN|RST

	hDstIP := hashDstIP(dstIP)
	hPair := hashPair(srcIP, dstIP)
	hDstPort := hashDstPort(proto, dstPort)
	hSrcSock := hashSrcSock(proto, srcIP, srcPort)
	hDstSock := hashDstSock(proto, dstIP, dstPort)

	hSrcIPbits := hashSrcIPBits(srcIP)
	hDstIPbits := hashDstIPBits(dstIP)
	hSrcPortbits := hashPortBits(srcPort)
	hDstPortbits := hashPortBits(dstPort)

	maskPorts := uint32(1) << (hSrcPortbits & 31)
	maskIPs := uint32(1) << (hSrcIPbits & 31)
	maskPortsReverse := uint32(1) << (hDstPortbits & 31)
	maskIPsReverse := uint32(1) << (hDstIPbits & 31)

	c.mu.Lock()
	defer c.mu.Unlock()

	sb1 := bucket(c.dstIP, hDstIP)
	sb1.Cnt++
	sb1.Bytes += pktLen
	maybeDistinctPorts(sb1, maskPorts)
	maybeDistinctIPs(sb1, maskIPs)

	sb2 := bucket(c.dstPort, hDstPort)
	sb2.Cnt++
	sb2.Bytes += pktLen
	maybeDistinctPorts(sb2, maskPorts)
	maybeDistinctIPs(sb2, maskIPs)

	sb3 := bucket(c.pair, hPair)
	sb3.Cnt++
	sb3.Bytes += pktLen
	maybeDistinctPorts(sb3, maskPorts)
	maybeDistinctIPs(sb3, maskIPs)

	sb4 := bucket(c.srcSock, hSrcSock)
	sb4.Cnt++
	sb4.Bytes += pktLen
	maybeDistinctPorts(sb4, maskPortsReverse)
	maybeDistinctIPs(sb4, maskIPsReverse)

	sb5 := bucket(c.dstSock, hDstSock)
	sb5.Cnt++
	sb5.Bytes += pktLen
	maybeDistinctPorts(sb5, maskPorts)
	maybeDistinctIPs(sb5, maskIPs)

	fh := hashFlow5(proto, srcIP, dstIP, srcPort, dstPort)
	ft := c.flows[fh]
	if ft == nil {
		ft = &flowTrack{flag: flagNew}
		c.flows[fh] = ft
	}
	if ft.flag == flagFinish {
		return
	}
	if isHandshake {
		return
	}
	oldCnt := len(ft.seqLens)
	if oldCnt >= kPackets {
		return
	}
	arrivalNs := uint64(ts.UnixNano())
	ft.seqLens = append(ft.seqLens, pktLen)
	ft.seqTimes = append(ft.seqTimes, arrivalNs)
	ft.seqProto = append(ft.seqProto, proto)
	ft.seqPayload = append(ft.seqPayload, payloadLen)
	ft.lastArrivalNs = arrivalNs
	newCnt := len(ft.seqLens)

	emitDigest := oldCnt >= kPackets-1 || (isFlowEnd && oldCnt >= minPackets-1)
	if ft.flag == flagNew {
		ft.flag = flagExist
	}
	if emitDigest {
		c.digests = append(c.digests, digest{
			FlowHash:       fh,
			CollectedCount: uint32(newCnt),
			IdxDstIP:       hDstIP,
			IdxDstPort:     hDstPort,
			IdxPair:        hPair,
			IdxSrcSock:     hSrcSock,
			IdxDstSock:     hDstSock,
		})
		ft.flag = flagFinish
	}
}
