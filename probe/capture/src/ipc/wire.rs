//! IPC wire format。与 Go agent `probe/agent/internal/ipc/` 对齐。
//!
//! 字节序：native（同机 SHM 不跨主机）。
//! 对齐：`#[repr(C, packed)]`，确保 Go 端用 `encoding/binary` 能直接读。

pub const MAGIC: u32 = 0x5347_4346; // "SGCF"
/// Wire version. v2 added nDPI classification fields. v3 adds the
/// nDPI-extracted `host_server_name` (DNS query / HTTP Host / TLS SNI /
/// QUIC SNI) as a fixed 96-byte buffer at the tail of FlowSnapshotEntry.
/// v4 adds L2 link layer fields (src/dst MAC, EtherType, VLAN, ARP, L2Proto).
/// Go agent must accept v1, v2, v3 and v4.
/// v6 adds extended nDPI fields: confidence, JA4, SSH HASSH, TLS ALPN/DN,
/// HTTP URL/UA/CT/Server.
pub const VERSION: u16 = 6;

#[repr(u16)]
#[derive(Clone, Copy, Debug)]
pub enum FrameType {
    Packet = 1,
    FlowSnapshot = 2,
    Heartbeat = 3,
    /// Phase 5: Column-oriented batch frame. Contains N packets in columnar
    /// layout for SIMD-friendly processing. See ColumnBatchHeader.
    ColumnBatch = 4,
}

// ─── Phase 5: Column-Oriented Batch IPC ─────────────────────────────────────
//
// Wire format for batch of N packets in columnar layout:
//
//   [FrameHeader: 32 bytes]  (frame_type = ColumnBatch)
//   [ColumnBatchHeader: 8 bytes]
//     magic(2) | version(1) | reserved(1) | count(2) | payload_offset(2)
//   [Column: SrcIP]      → count × 16 bytes (contiguous, SIMD-friendly)
//   [Column: DstIP]      → count × 16 bytes
//   [Column: SrcPort]    → count × 2 bytes
//   [Column: DstPort]    → count × 2 bytes
//   [Column: Protocol]   → count × 1 byte
//   [Column: IsV6]       → count × 1 byte
//   [Column: TsNs]       → count × 8 bytes
//   [Column: PayloadLen] → count × 2 bytes
//   [Payload blob]       → concatenated payloads (offsets derived from PayloadLen)
//
// Benefits:
//   - 64× reduction in ring header overhead (1 header per batch vs per frame)
//   - Agent can use SIMD (AVX2) to filter 64 ports in 1 instruction
//   - ClickHouse write path: already columnar, zero-conversion flush

/// Header for a column-oriented batch frame (Phase 5).
#[repr(C, packed)]
#[derive(Clone, Copy)]
pub struct ColumnBatchHeader {
    pub magic: u16,         // 0x4342 ("CB")
    pub version: u8,        // 1
    pub _reserved: u8,
    pub count: u16,         // number of packets in this batch
    pub payload_offset: u16, // byte offset from start of batch to payload blob
}

pub const COLUMN_BATCH_MAGIC: u16 = 0x4342;
pub const COLUMN_BATCH_HEADER_SIZE: usize = std::mem::size_of::<ColumnBatchHeader>();

/// Per-packet fixed-size columns in a ColumnBatch.
/// Total per-packet overhead: 16+16+2+2+1+1+8+2 = 48 bytes (vs 96+ in per-frame mode).
pub const COLUMN_BYTES_PER_PACKET: usize = 16 + 16 + 2 + 2 + 1 + 1 + 8 + 2; // 48

/// 通用帧头，每个 ring slot 开头 32 字节。
#[repr(C, packed)]
#[derive(Clone, Copy)]
pub struct FrameHeader {
    pub magic: u32,
    pub version: u16,
    pub frame_type: u16,
    pub flags: u32,
    pub ts_ns: u64,
    pub payload_len: u32,
    pub flow_hash: u64,
}

pub const FRAME_HEADER_SIZE: usize = std::mem::size_of::<FrameHeader>();

/// Packet 帧的 payload 头（变长 cap_len 字节紧随其后）。
///
/// v2 新增 nDPI 字段：master_proto / app_proto / category / ndpi_flags /
/// ndpi_risk。
///   - master_proto: L7 base 协议（HTTP/TLS/QUIC/...），0 = unknown
///   - app_proto:    具体应用（YouTube/Cloudflare/...），0 = unknown
///   - category:     nDPI 协议分类枚举（Media/VPN/Malware/...）
///   - ndpi_flags:   bit 0 = is_final (nDPI 已定型，后续不再分析)
///                   bit 1 = first_packet_of_flow（capture 内部使用）
///   - ndpi_risk:    NDPI_RISK_* 风险位图（~50 种安全风险）
#[repr(C, packed)]
#[derive(Clone, Copy)]
pub struct PacketPayload {
    pub src_ip: [u8; 16],
    pub dst_ip: [u8; 16],
    pub src_port: u16,
    pub dst_port: u16,
    pub protocol: u8,
    pub is_v6: u8,
    pub _pad: [u8; 2],
    pub orig_len: u32,
    pub cap_len: u32,
    // ─── v2 additions ────────────────────────────────────────────────
    pub master_proto: u16,
    pub app_proto: u16,
    pub category: u16,
    pub ndpi_flags: u16,
    pub ndpi_risk: u64,
    // ─── v4 additions: L2 link layer ─────────────────────────────────
    pub src_mac: [u8; 6],
    pub dst_mac: [u8; 6],
    pub ether_type: u16,
    pub inner_ether_type: u16,
    pub l2_proto: u8,
    pub vlan_depth: u8,
    pub vlan_id: u16,
    pub l2_flags: u8,        // bit0=broadcast, bit1=multicast, bit2=has_l3
    pub arp_op: u8,
    pub l3_proto: u8,        // L3Proto enum value (TCP/UDP/ICMP/GRE/ESP/OSPF/VRRP...)
    pub icmpv6_type: u8,     // Icmpv6Type enum value (RA/RS/NS/NA/Echo...)
    pub arp_sender_ip: [u8; 4],
    pub arp_target_ip: [u8; 4],
    pub ipv6_ext_mask: u8,   // bitmask: bit0=HBH, bit1=Routing, bit2=Fragment, bit3=Dest, bit4=AH, bit5=ESP
    pub _pad3: [u8; 3],
    // followed by cap_len bytes of raw frame
}

pub const PACKET_PAYLOAD_HEADER_SIZE: usize = std::mem::size_of::<PacketPayload>();

/// FlowSnapshot 帧的单条记录（一帧可包含多条）。
#[repr(C, packed)]
#[derive(Clone, Copy)]
pub struct FlowSnapshotEntry {
    pub src_ip: [u8; 16],
    pub dst_ip: [u8; 16],
    pub src_port: u16,
    pub dst_port: u16,
    pub protocol: u8,
    pub is_v6: u8,
    pub _pad: [u8; 4],
    pub packets: u64,
    pub bytes: u64,
    pub first_seen_ns: u64,
    pub last_seen_ns: u64,
    // ─── v2 additions: cached nDPI classification at snapshot time ───
    pub master_proto: u16,
    pub app_proto: u16,
    pub category: u16,
    pub ndpi_flags: u16,
    pub ndpi_risk: u64,
    // ─── v3 additions ───────────────────────────────────────────────
    /// `host_server_name` extracted by nDPI: DNS query / HTTP Host /
    /// TLS SNI / QUIC SNI — universal hostname dimension. NUL-padded
    /// fixed 96-byte buffer; empty when nDPI hasn't seen one yet.
    pub host: [u8; 96],
    // ─── v4 additions: L2 link layer info ────────────────────────────
    pub src_mac: [u8; 6],
    pub dst_mac: [u8; 6],
    pub ether_type: u16,
    pub inner_ether_type: u16,
    pub l2_proto: u8,
    pub vlan_depth: u8,
    pub vlan_id: u16,
    pub l2_flags: u8,
    pub l3_proto: u8,        // L3Proto enum
    pub icmpv6_type: u8,     // Icmpv6Type enum
    pub ipv6_ext_mask: u8,   // IPv6 extension header bitmask
    // ─── v5 additions: security extraction ──────────────────────────
    pub ja3_hash: [u8; 16],          // JA3 client fingerprint (MD5)
    pub ja3s_hash: [u8; 16],         // JA3S server fingerprint (MD5)
    pub dns_answers: [u8; 64],       // up to 4 IPv4/IPv6 answer IPs
    pub dns_answer_count: u8,        // number of answers stored
    pub http_method: u8,             // 0=unknown, 1=GET, 2=POST, ...
    pub http_status: u16,            // HTTP response status code
    pub tls_cert_sha1: [u8; 20],     // first cert SHA1 (TLS 1.2 only)
    pub tls_version: u16,            // 0x0303=TLS1.2, 0x0304=TLS1.3
    pub _pad_v5: [u8; 2],           // alignment padding
    // ─── v6 additions: extended nDPI fields ────────────────────────
    pub confidence: u8,              // ndpi_confidence_t as u8
    pub _pad_v6: [u8; 3],           // alignment padding
    pub ja4_client: [u8; 37],        // JA4 fingerprint string
    pub _pad_v6b: [u8; 3],          // alignment padding
    pub ssh_hassh_client: [u8; 32],  // SSH HASSH client hex
    pub ssh_hassh_server: [u8; 32],  // SSH HASSH server hex
    pub tls_alpn: [u8; 16],          // negotiated ALPN
    pub tls_issuer_dn: [u8; 64],     // TLS cert issuer DN
    pub tls_subject_dn: [u8; 64],    // TLS cert subject DN
    pub http_url: [u8; 64],          // HTTP request URL
    pub http_user_agent: [u8; 64],   // HTTP User-Agent
    pub http_content_type: [u8; 32], // HTTP response Content-Type
    pub http_server: [u8; 32],       // HTTP response Server header
}

pub const FLOW_SNAPSHOT_ENTRY_SIZE: usize = std::mem::size_of::<FlowSnapshotEntry>();
pub const HOST_FIELD_LEN: usize = 96;

/// Heartbeat 帧 payload。worker 每秒推一次给 agent。
#[repr(C, packed)]
#[derive(Clone, Copy, Default)]
pub struct HeartbeatPayload {
    pub worker_id: u32,
    pub _pad: u32,
    pub rx_packets: u64,
    pub rx_bytes: u64,
    pub ipc_pushed: u64,
    pub ipc_drops: u64,
    pub flow_count: u64,
}

pub const HEARTBEAT_PAYLOAD_SIZE: usize = std::mem::size_of::<HeartbeatPayload>();
