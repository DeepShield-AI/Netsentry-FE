package mazu

import (
	"encoding/binary"
	"hash/crc32"
	"net"
)

func crc32bm(data []byte) uint32 {
	return crc32.ChecksumIEEE(data)
}

func hashMod(data []byte) uint32 {
	return crc32bm(data) % tableSize
}

func hashBits32(data []byte) uint32 {
	return crc32bm(data) % 32
}

func ipv4Key(ip net.IP) []byte {
	v4 := ip.To4()
	if v4 == nil {
		return nil
	}
	return []byte{v4[0], v4[1], v4[2], v4[3]}
}

func hashDstIP(dst net.IP) uint32 {
	k := ipv4Key(dst)
	if k == nil {
		return 0
	}
	return hashMod(k)
}

func hashPair(src, dst net.IP) uint32 {
	s := ipv4Key(src)
	d := ipv4Key(dst)
	if s == nil || d == nil {
		return 0
	}
	buf := make([]byte, 8)
	copy(buf[0:4], s)
	copy(buf[4:8], d)
	return hashMod(buf)
}

func hashDstPort(proto uint8, dstPort uint16) uint32 {
	buf := []byte{proto, byte(dstPort >> 8), byte(dstPort)}
	return hashMod(buf)
}

func hashSrcSock(proto uint8, src net.IP, srcPort uint16) uint32 {
	k := ipv4Key(src)
	if k == nil {
		return 0
	}
	buf := make([]byte, 7)
	copy(buf[0:4], k)
	buf[4] = proto
	buf[5] = byte(srcPort >> 8)
	buf[6] = byte(srcPort)
	return hashMod(buf)
}

func hashDstSock(proto uint8, dst net.IP, dstPort uint16) uint32 {
	k := ipv4Key(dst)
	if k == nil {
		return 0
	}
	buf := make([]byte, 7)
	copy(buf[0:4], k)
	buf[4] = proto
	buf[5] = byte(dstPort >> 8)
	buf[6] = byte(dstPort)
	return hashMod(buf)
}

func hashFlow5(proto uint8, src, dst net.IP, sport, dport uint16) uint32 {
	s := ipv4Key(src)
	d := ipv4Key(dst)
	if s == nil || d == nil {
		return 0
	}
	buf := make([]byte, 13)
	copy(buf[0:4], s)
	copy(buf[4:8], d)
	buf[8] = proto
	binary.BigEndian.PutUint16(buf[9:11], sport)
	binary.BigEndian.PutUint16(buf[11:13], dport)
	return hashMod(buf)
}

func hashSrcIPBits(src net.IP) uint32 {
	k := ipv4Key(src)
	if k == nil {
		return 0
	}
	return hashBits32(k)
}

func hashDstIPBits(dst net.IP) uint32 {
	k := ipv4Key(dst)
	if k == nil {
		return 0
	}
	return hashBits32(k)
}

func hashPortBits(port uint16) uint32 {
	var b [2]byte
	binary.BigEndian.PutUint16(b[:], port)
	return hashBits32(b[:])
}
