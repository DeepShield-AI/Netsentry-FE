package mazu

import (
	"sync"
	"time"

	"github.com/google/gopacket"
	"github.com/google/gopacket/layers"
)

type StatBucket struct {
	Cnt           uint32
	Bytes         uint32
	DistinctPorts uint32
	DistinctIPs   uint32
	BitmapPorts   uint32
	BitmapIPs     uint32
}

type digest struct {
	FlowHash       uint32
	CollectedCount uint32
	IdxDstIP       uint32
	IdxDstPort     uint32
	IdxPair        uint32
	IdxSrcSock     uint32
	IdxDstSock     uint32
}

type flowTrack struct {
	flag          uint8
	lastArrivalNs uint64
	seqLens       []uint32
	seqTimes      []uint64
	seqProto      []uint8
	seqPayload    []uint16
}

// Collector mirrors mazu1.p4 register updates + digest emission within one reset window.
type Collector struct {
	mu sync.Mutex

	dstIP   map[uint32]*StatBucket
	dstPort map[uint32]*StatBucket
	pair    map[uint32]*StatBucket
	srcSock map[uint32]*StatBucket
	dstSock map[uint32]*StatBucket

	flows   map[uint32]*flowTrack
	digests []digest
}

func NewCollector() *Collector {
	return &Collector{
		dstIP:   make(map[uint32]*StatBucket),
		dstPort: make(map[uint32]*StatBucket),
		pair:    make(map[uint32]*StatBucket),
		srcSock: make(map[uint32]*StatBucket),
		dstSock: make(map[uint32]*StatBucket),
		flows:   make(map[uint32]*flowTrack),
	}
}

func (c *Collector) Reset() {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.dstIP = make(map[uint32]*StatBucket)
	c.dstPort = make(map[uint32]*StatBucket)
	c.pair = make(map[uint32]*StatBucket)
	c.srcSock = make(map[uint32]*StatBucket)
	c.dstSock = make(map[uint32]*StatBucket)
	c.flows = make(map[uint32]*flowTrack)
	c.digests = nil
}

func bucket(m map[uint32]*StatBucket, idx uint32) *StatBucket {
	sb, ok := m[idx]
	if !ok {
		sb = &StatBucket{}
		m[idx] = sb
	}
	return sb
}

func maybeDistinctPorts(sb *StatBucket, mask uint32) {
	if sb.BitmapPorts&mask != 0 {
		return
	}
	sb.BitmapPorts |= mask
	sb.DistinctPorts++
}

func maybeDistinctIPs(sb *StatBucket, mask uint32) {
	if sb.BitmapIPs&mask != 0 {
		return
	}
	sb.BitmapIPs |= mask
	sb.DistinctIPs++
}

// OnPacket parses Ethernet IPv4 TCP/UDP only (IPv6 skipped).
func (c *Collector) OnPacket(packetData []byte, ts time.Time) {
	p := gopacket.NewPacket(packetData, layers.LayerTypeEthernet, gopacket.Default)
	ip4Layer := p.Layer(layers.LayerTypeIPv4)
	if ip4Layer == nil {
		return
	}
	ip4, _ := ip4Layer.(*layers.IPv4)
	srcIP := ip4.SrcIP
	dstIP := ip4.DstIP
	proto := uint8(ip4.Protocol)
	pktLen := uint32(ip4.Length)

	var tcp *layers.TCP
	var udp *layers.UDP
	tcpLayer := p.Layer(layers.LayerTypeTCP)
	if tcpLayer != nil {
		tcp, _ = tcpLayer.(*layers.TCP)
	}
	udpLayer := p.Layer(layers.LayerTypeUDP)
	if udpLayer != nil {
		udp, _ = udpLayer.(*layers.UDP)
	}
	if tcp == nil && udp == nil {
		return
	}

	var sport, dport uint16
	var payloadLen uint16
	isHandshake := false
	isFlowEnd := false

	if tcp != nil {
		sport = uint16(tcp.SrcPort)
		dport = uint16(tcp.DstPort)
		if tcp.SYN {
			isHandshake = true
		}
		if tcp.FIN || tcp.RST {
			isFlowEnd = true
		}
		ipHdrLen := uint16(ip4.IHL) * 4
		tcpHdrLen := uint16(tcp.DataOffset) * 4
		if ip4.Length >= ipHdrLen+tcpHdrLen {
			payloadLen = ip4.Length - ipHdrLen - tcpHdrLen
		}
	} else {
		sport = uint16(udp.SrcPort)
		dport = uint16(udp.DstPort)
		ipHdrLen := uint16(ip4.IHL) * 4
		if ip4.Length >= ipHdrLen+8 {
			payloadLen = ip4.Length - ipHdrLen - 8
		}
	}

	hDstIP := hashDstIP(dstIP)
	hPair := hashPair(srcIP, dstIP)
	hDstPort := hashDstPort(proto, dport)
	hSrcSock := hashSrcSock(proto, srcIP, sport)
	hDstSock := hashDstSock(proto, dstIP, dport)

	hSrcIPbits := hashSrcIPBits(srcIP)
	hDstIPbits := hashDstIPBits(dstIP)
	hSrcPortbits := hashPortBits(sport)
	hDstPortbits := hashPortBits(dport)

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

	fh := hashFlow5(proto, srcIP, dstIP, sport, dport)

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

// SnapshotDigests returns digests accumulated since last Reset (copy).
func (c *Collector) SnapshotDigests() []digest {
	c.mu.Lock()
	defer c.mu.Unlock()
	out := make([]digest, len(c.digests))
	copy(out, c.digests)
	return out
}

func readStatVec(sb *StatBucket) []float64 {
	if sb == nil {
		return []float64{0, 0, 0, 0}
	}
	return []float64{
		float64(sb.Cnt),
		float64(sb.Bytes),
		float64(sb.DistinctPorts),
		float64(sb.DistinctIPs),
	}
}

// StatsRawForDigest reads 20 counters from the five bucket indices.
func (c *Collector) StatsRawForDigest(d digest) []float64 {
	c.mu.Lock()
	defer c.mu.Unlock()
	vec := make([]float64, 0, statsRawDim)
	appendFour := func(sb *StatBucket) {
		vec = append(vec, readStatVec(sb)...)
	}
	appendFour(c.dstIP[d.IdxDstIP])
	appendFour(c.dstPort[d.IdxDstPort])
	appendFour(c.pair[d.IdxPair])
	appendFour(c.srcSock[d.IdxSrcSock])
	appendFour(c.dstSock[d.IdxDstSock])
	return vec
}

// SequenceMatrices builds per-flow 5×5 FVG matrices for sampled digests.
func (c *Collector) SequenceMatrices(digs []digest) [][matrixRows][matrixCols]float32 {
	c.mu.Lock()
	defer c.mu.Unlock()
	out := make([][matrixRows][matrixCols]float32, 0, len(digs))
	for _, di := range digs {
		ft := c.flows[di.FlowHash]
		if ft == nil || len(ft.seqLens) == 0 {
			img := ComputeDFTMatrix(nil, nil, nil, nil)
			out = append(out, img)
			continue
		}
		n := min(len(ft.seqLens), kPackets)
		sl := ft.seqLens[:n]
		st := ft.seqTimes[:n]
		sp := ft.seqProto[:n]
		py := ft.seqPayload[:n]
		sTime32 := make([]uint32, len(st))
		for i := range st {
			sTime32[i] = uint32(st[i])
		}
		if sumUint32(sl) == 0 {
			z := ComputeDFTMatrix(nil, nil, nil, nil)
			out = append(out, z)
			continue
		}
		img := ComputeDFTMatrix(sl, sTime32, sp, py)
		out = append(out, img)
	}
	return out
}

func sumUint32(s []uint32) uint32 {
	var t uint32
	for _, v := range s {
		t += v
	}
	return t
}

func min(a, b int) int {
	if a < b {
		return a
	}
	return b
}
