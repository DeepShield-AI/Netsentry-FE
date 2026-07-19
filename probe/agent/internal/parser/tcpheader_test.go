package parser

import (
	"testing"
)

// buildTCPFrame constructs a minimal Ethernet+IPv4+TCP frame for testing.
func buildTCPFrame(seq, ack uint32, flags uint8, payloadLen int, opts []byte) []byte {
	// Ethernet header: 14 bytes
	frame := make([]byte, 14+20+20+len(opts)+payloadLen)

	// Ethernet: dst(6) + src(6) + type(2) = 0x0800 (IPv4)
	frame[12] = 0x08
	frame[13] = 0x00

	// IPv4 header at offset 14 (20 bytes, IHL=5)
	ipOff := 14
	frame[ipOff] = 0x45 // version=4, IHL=5 (20 bytes)
	totalLen := 20 + 20 + len(opts) + payloadLen
	frame[ipOff+2] = byte(totalLen >> 8)
	frame[ipOff+3] = byte(totalLen)
	frame[ipOff+9] = 6 // protocol = TCP

	// TCP header at offset 34
	tcpOff := 34
	tcpHdrLen := 20 + len(opts)
	dataOffset := byte(tcpHdrLen/4) << 4

	// Seq (4 bytes)
	frame[tcpOff+0] = byte(seq >> 24)
	frame[tcpOff+1] = byte(seq >> 16)
	frame[tcpOff+2] = byte(seq >> 8)
	frame[tcpOff+3] = byte(seq)

	// Ack (4 bytes)
	frame[tcpOff+4] = byte(ack >> 24)
	frame[tcpOff+5] = byte(ack >> 16)
	frame[tcpOff+6] = byte(ack >> 8)
	frame[tcpOff+7] = byte(ack)

	// Data offset + flags
	frame[tcpOff+12] = dataOffset
	frame[tcpOff+13] = flags

	// Window
	frame[tcpOff+14] = 0xFF
	frame[tcpOff+15] = 0xFF

	// Copy TCP options
	copy(frame[tcpOff+20:], opts)

	return frame
}

func TestExtractTCPHeader_Basic(t *testing.T) {
	frame := buildTCPFrame(12345, 67890, 0x12, 100, nil) // SYN+ACK
	h := ExtractTCPHeader(frame, false, 0)

	if !h.Ok {
		t.Fatal("Ok = false, want true")
	}
	if h.Seq != 12345 {
		t.Errorf("Seq = %d, want 12345", h.Seq)
	}
	if h.Ack != 67890 {
		t.Errorf("Ack = %d, want 67890", h.Ack)
	}
	if h.Flags != 0x12 {
		t.Errorf("Flags = 0x%02x, want 0x12", h.Flags)
	}
	if h.Window != 0xFFFF {
		t.Errorf("Window = %d, want 65535", h.Window)
	}
	if h.DataOffset != 20 {
		t.Errorf("DataOffset = %d, want 20", h.DataOffset)
	}
	if h.PayloadLen != 100 {
		t.Errorf("PayloadLen = %d, want 100", h.PayloadLen)
	}
}

func TestExtractTCPHeader_WithSACK(t *testing.T) {
	// SACK option: kind=5, len=10, 1 block (8 bytes)
	sackOpt := []byte{
		1,    // NOP
		1,    // NOP
		5,    // SACK kind
		10,   // length = 10
		0, 0, 0, 100, // left edge = 100
		0, 0, 0, 200, // right edge = 200
	}
	frame := buildTCPFrame(1000, 2000, 0x10, 50, sackOpt) // ACK
	h := ExtractTCPHeader(frame, false, 0)

	if !h.Ok {
		t.Fatal("Ok = false")
	}
	if !h.HasSACK {
		t.Error("HasSACK = false, want true")
	}
	if h.SACKBlocks != 1 {
		t.Errorf("SACKBlocks = %d, want 1", h.SACKBlocks)
	}
}

func TestExtractTCPHeader_Truncated(t *testing.T) {
	frame := make([]byte, 30) // too short for IP+TCP
	h := ExtractTCPHeader(frame, false, 0)
	if h.Ok {
		t.Error("Ok = true for truncated frame, want false")
	}
}

func TestExtractTCPHeader_VLAN(t *testing.T) {
	// Build frame with 1 VLAN tag (4 extra bytes after ethernet)
	frame := buildTCPFrame(999, 888, 0x02, 0, nil) // SYN, no payload

	// Insert 4 bytes for VLAN tag — shift everything after ethernet header
	vlanFrame := make([]byte, len(frame)+4)
	copy(vlanFrame[:12], frame[:12])       // Ethernet dst+src
	vlanFrame[12] = 0x81                    // TPID
	vlanFrame[13] = 0x00
	vlanFrame[14] = 0x00                    // VLAN ID
	vlanFrame[15] = 0x01
	copy(vlanFrame[16:], frame[12:])        // rest of original (starting from EtherType)

	// Fix EtherType position: original EtherType (0x0800) is now at offset 16
	h := ExtractTCPHeader(vlanFrame, false, 1)
	if !h.Ok {
		t.Fatal("Ok = false for VLAN frame")
	}
	if h.Seq != 999 {
		t.Errorf("Seq = %d, want 999", h.Seq)
	}
	if h.Flags != 0x02 {
		t.Errorf("Flags = 0x%02x, want 0x02", h.Flags)
	}
}
