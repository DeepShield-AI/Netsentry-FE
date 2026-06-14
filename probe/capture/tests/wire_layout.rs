//! Wire-format byte-level layout tests.
//!
//! These tests pin every byte of the IPC frame format. Any drift will break
//! the Go agent decoder (probe/agent/internal/ipc/wire.go) silently — same
//! bytes interpreted as different fields → corrupted metrics.
//!
//! Keep the constants here in sync with wire.go.

use siteguard_capture::ipc::wire::*;

// ───── Constants must match Go side ─────────────────────────────────────

#[test]
fn magic_constants_match_ascii() {
    // wire.go: WireMagic = 0x53474346
    assert_eq!(MAGIC, 0x5347_4346);
    // The 4 little-endian bytes of MAGIC spell "FCGS" on disk, which is
    // "SGCF" read big-endian. That's what the Go side parses via
    // binary.LittleEndian.Uint32 == 0x53474346.
    assert_eq!(MAGIC.to_le_bytes(), *b"FCGS");
    assert_eq!(VERSION, 4, "wire v4 includes L2 fields");
}

#[test]
fn frame_types_have_stable_discriminants() {
    // wire.go: FrameTypePacket=1, FlowSnapshot=2, Heartbeat=3
    assert_eq!(FrameType::Packet as u16, 1);
    assert_eq!(FrameType::FlowSnapshot as u16, 2);
    assert_eq!(FrameType::Heartbeat as u16, 3);
}

#[test]
fn struct_sizes_match_go_constants() {
    // These literals are duplicated in probe/agent/internal/ipc/wire.go as:
    //   FrameHeaderSize         = 32
    //   PacketPayloadHeaderSize = 100  (v4: +36 bytes for L2+L3 fields)
    //   FlowSnapshotEntrySize   = 210  (v4: v3=186, +24 bytes for L2+L3 fields)
    //   HeartbeatPayloadSize    = 48
    assert_eq!(FRAME_HEADER_SIZE, 32, "FrameHeader drift");
    assert_eq!(PACKET_PAYLOAD_HEADER_SIZE, 100, "PacketPayload v4 drift");
    assert_eq!(FLOW_SNAPSHOT_ENTRY_SIZE, 210, "FlowSnapshotEntry v4 drift");
    assert_eq!(HEARTBEAT_PAYLOAD_SIZE, 48, "HeartbeatPayload drift");
}

// ───── Byte-level encoding round-trip ───────────────────────────────────

#[test]
fn frame_header_byte_layout() {
    let hdr = FrameHeader {
        magic: MAGIC,
        version: VERSION,
        frame_type: FrameType::Packet as u16,
        flags: 0xCAFE_BABE,
        ts_ns: 0x0123_4567_89AB_CDEF,
        payload_len: 0xDEAD_BEEF,
        flow_hash: 0xFEED_FACE_DEAD_BEEF,
    };
    let mut buf = [0u8; FRAME_HEADER_SIZE];
    unsafe { std::ptr::write_unaligned(buf.as_mut_ptr() as *mut FrameHeader, hdr) };

    // Reconstruct what Go reads, field-by-field.
    let mut expected = [0u8; 32];
    expected[0..4].copy_from_slice(&MAGIC.to_le_bytes());
    expected[4..6].copy_from_slice(&VERSION.to_le_bytes()); // wire version (currently 2)
    expected[6..8].copy_from_slice(&1u16.to_le_bytes());
    expected[8..12].copy_from_slice(&0xCAFE_BABE_u32.to_le_bytes());
    expected[12..20].copy_from_slice(&0x0123_4567_89AB_CDEF_u64.to_le_bytes());
    expected[20..24].copy_from_slice(&0xDEAD_BEEF_u32.to_le_bytes());
    expected[24..32].copy_from_slice(&0xFEED_FACE_DEAD_BEEF_u64.to_le_bytes());

    assert_eq!(buf, expected, "FrameHeader byte layout drifted");
}

#[test]
fn packet_payload_byte_layout() {
    let pp = PacketPayload {
        src_ip: [1, 2, 3, 4, 5, 6, 7, 8, 9, 10, 11, 12, 13, 14, 15, 16],
        dst_ip: [21, 22, 23, 24, 25, 26, 27, 28, 29, 30, 31, 32, 33, 34, 35, 36],
        src_port: 0xAABB,
        dst_port: 0xCCDD,
        protocol: 6,
        is_v6: 1,
        _pad: [0, 0],
        orig_len: 1500,
        cap_len: 96,
        master_proto: 0x1234,
        app_proto: 0x5678,
        category: 0x9ABC,
        ndpi_flags: 0x0003,
        ndpi_risk: 0xDEAD_BEEF_CAFE_BABE,
        // v4 L2 fields
        src_mac: [0xAA, 0xBB, 0xCC, 0xDD, 0xEE, 0x01],
        dst_mac: [0xFF, 0xFF, 0xFF, 0xFF, 0xFF, 0xFF],
        ether_type: 0x0800,
        inner_ether_type: 0x0800,
        l2_proto: 0, // EthernetII
        vlan_depth: 0,
        vlan_id: 0,
        l2_flags: 0x05, // broadcast + has_l3
        arp_op: 0,
        l3_proto: 1,  // TCP
        icmpv6_type: 0,
        arp_sender_ip: [0; 4],
        arp_target_ip: [0; 4],
        ipv6_ext_mask: 0,
        _pad3: [0; 3],
    };
    let mut buf = [0u8; PACKET_PAYLOAD_HEADER_SIZE];
    unsafe { std::ptr::write_unaligned(buf.as_mut_ptr() as *mut PacketPayload, pp) };

    // Offsets per wire.go DecodePacket:
    assert_eq!(&buf[0..16], &pp.src_ip);
    assert_eq!(&buf[16..32], &pp.dst_ip);
    assert_eq!(u16::from_le_bytes([buf[32], buf[33]]), 0xAABB);
    assert_eq!(u16::from_le_bytes([buf[34], buf[35]]), 0xCCDD);
    assert_eq!(buf[36], 6, "protocol byte");
    assert_eq!(buf[37], 1, "is_v6 byte");
    // buf[38..40] = padding
    assert_eq!(u32::from_le_bytes([buf[40], buf[41], buf[42], buf[43]]), 1500);
    assert_eq!(u32::from_le_bytes([buf[44], buf[45], buf[46], buf[47]]), 96);
    // v2: nDPI fields
    assert_eq!(u16::from_le_bytes([buf[48], buf[49]]), 0x1234, "master_proto");
    assert_eq!(u16::from_le_bytes([buf[50], buf[51]]), 0x5678, "app_proto");
    assert_eq!(u16::from_le_bytes([buf[52], buf[53]]), 0x9ABC, "category");
    assert_eq!(u16::from_le_bytes([buf[54], buf[55]]), 0x0003, "ndpi_flags");
    assert_eq!(u64::from_le_bytes(buf[56..64].try_into().unwrap()), 0xDEAD_BEEF_CAFE_BABE, "ndpi_risk");
    // v4: L2 fields start at offset 64
    assert_eq!(&buf[64..70], &[0xAA, 0xBB, 0xCC, 0xDD, 0xEE, 0x01], "src_mac");
    assert_eq!(&buf[70..76], &[0xFF; 6], "dst_mac");
    assert_eq!(u16::from_le_bytes([buf[76], buf[77]]), 0x0800, "ether_type");
    assert_eq!(u16::from_le_bytes([buf[78], buf[79]]), 0x0800, "inner_ether_type");
    assert_eq!(buf[80], 0, "l2_proto = EthernetII");
    assert_eq!(buf[81], 0, "vlan_depth");
    assert_eq!(u16::from_le_bytes([buf[82], buf[83]]), 0, "vlan_id");
    assert_eq!(buf[84], 0x05, "l2_flags: broadcast + has_l3");
    assert_eq!(buf[85], 0, "arp_op");
    assert_eq!(buf[86], 1, "l3_proto = TCP");
    assert_eq!(buf[87], 0, "icmpv6_type = Other");
    // buf[88..92] = arp_sender_ip, buf[92..96] = arp_target_ip
    assert_eq!(buf[96], 0, "ipv6_ext_mask");
    assert_eq!(PACKET_PAYLOAD_HEADER_SIZE, 100, "PacketPayload v4 must be 100 bytes");
}

#[test]
fn flow_snapshot_byte_layout() {
    let entry = FlowSnapshotEntry {
        src_ip: [0xAA; 16],
        dst_ip: [0xBB; 16],
        src_port: 1234,
        dst_port: 5678,
        protocol: 17, // UDP
        is_v6: 0,
        _pad: [0; 4],
        packets: 42,
        bytes: 84_000,
        first_seen_ns: 1_700_000_000_000_000_000,
        last_seen_ns: 1_700_000_001_000_000_000,
        master_proto: 0x0091, // TLS
        app_proto: 0x007C,    // YouTube
        category: 1,           // MEDIA
        ndpi_flags: 1,         // final
        ndpi_risk: 0x0000_0000_0000_0001,
        host: [0; 96],
        // v4 L2 fields
        src_mac: [0x11; 6],
        dst_mac: [0x22; 6],
        ether_type: 0x8100,
        inner_ether_type: 0x0800,
        l2_proto: 5, // Vlan
        vlan_depth: 1,
        vlan_id: 100,
        l2_flags: 0x04, // has_l3
        l3_proto: 2,    // UDP
        icmpv6_type: 0,
        ipv6_ext_mask: 0,
    };
    let mut buf = [0u8; FLOW_SNAPSHOT_ENTRY_SIZE];
    unsafe { std::ptr::write_unaligned(buf.as_mut_ptr() as *mut FlowSnapshotEntry, entry) };

    // Offsets per wire.go DecodeFlowSnapshot:
    assert_eq!(&buf[0..16], &[0xAA; 16]);
    assert_eq!(&buf[16..32], &[0xBB; 16]);
    assert_eq!(u16::from_le_bytes([buf[32], buf[33]]), 1234);
    assert_eq!(u16::from_le_bytes([buf[34], buf[35]]), 5678);
    assert_eq!(buf[36], 17);
    assert_eq!(buf[37], 0);
    // buf[38..42] = 4-byte padding
    assert_eq!(u64::from_le_bytes(buf[42..50].try_into().unwrap()), 42);
    assert_eq!(u64::from_le_bytes(buf[50..58].try_into().unwrap()), 84_000);
    assert_eq!(
        u64::from_le_bytes(buf[58..66].try_into().unwrap()),
        1_700_000_000_000_000_000
    );
    assert_eq!(
        u64::from_le_bytes(buf[66..74].try_into().unwrap()),
        1_700_000_001_000_000_000
    );
}

#[test]
fn heartbeat_payload_byte_layout() {
    let hb = HeartbeatPayload {
        worker_id: 7,
        _pad: 0,
        rx_packets: 1_000_000,
        rx_bytes: 1_500_000_000,
        ipc_pushed: 999_999,
        ipc_drops: 12,
        flow_count: 3_141,
    };
    let mut buf = [0u8; HEARTBEAT_PAYLOAD_SIZE];
    unsafe { std::ptr::write_unaligned(buf.as_mut_ptr() as *mut HeartbeatPayload, hb) };

    // Offsets per wire.go DecodeHeartbeat:
    assert_eq!(u32::from_le_bytes(buf[0..4].try_into().unwrap()), 7);
    // buf[4..8] = padding
    assert_eq!(u64::from_le_bytes(buf[8..16].try_into().unwrap()), 1_000_000);
    assert_eq!(u64::from_le_bytes(buf[16..24].try_into().unwrap()), 1_500_000_000);
    assert_eq!(u64::from_le_bytes(buf[24..32].try_into().unwrap()), 999_999);
    assert_eq!(u64::from_le_bytes(buf[32..40].try_into().unwrap()), 12);
    assert_eq!(u64::from_le_bytes(buf[40..48].try_into().unwrap()), 3_141);
}
