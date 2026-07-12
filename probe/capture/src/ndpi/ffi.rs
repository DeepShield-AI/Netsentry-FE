//! Minimal hand-written FFI to libndpi (>=4.10) + our small C shim.
//!
//! Only the symbols actually used by the hot path are exposed here. If
//! you need more, add the prototype rather than pulling in bindgen — it
//! keeps build time fast and binding surface auditable.

use std::os::raw::{c_char, c_int, c_uchar, c_void};

/// Opaque handle to `struct ndpi_detection_module_struct`.
#[repr(C)]
pub struct NdpiDetectionModule {
    _opaque: [u8; 0],
}

/// Opaque handle to `struct ndpi_flow_struct`. Allocated as a raw byte
/// buffer sized via `sg_ndpi_flow_sizeof` and zero-initialised — that's
/// what libndpi expects.
#[repr(C)]
pub struct NdpiFlow {
    _opaque: [u8; 0],
}

/// Mirror of nDPI's `ndpi_master_app_protocol` struct (size: 4 bytes).
#[repr(C)]
#[derive(Clone, Copy, Debug, Default)]
pub struct MasterAppProto {
    pub master_protocol: u16,
    pub app_protocol: u16,
}

/// Mirror of nDPI's returned `ndpi_protocol` struct.
///
/// As of 4.12 the layout is:
///   ndpi_master_app_protocol proto;   // 4 bytes
///   u_int16_t protocol_by_ip;         // 2 bytes
///   ndpi_protocol_category_t category; // enum -> int (4 bytes on x86-64)
///   void *custom_category_userdata;   // 8 bytes
/// → 20 bytes packed; 24 bytes with default 8-byte alignment.
///
/// We faithfully match the C layout so the SysV ABI returns it correctly.
#[repr(C)]
#[derive(Clone, Copy, Debug)]
pub struct NdpiProto {
    pub proto: MasterAppProto,
    pub protocol_by_ip: u16,
    pub category: c_int, // ndpi_protocol_category_t (enum -> int)
    pub custom_category_userdata: *mut c_void,
}

impl Default for NdpiProto {
    fn default() -> Self {
        Self {
            proto: MasterAppProto::default(),
            protocol_by_ip: 0,
            category: 0,
            custom_category_userdata: std::ptr::null_mut(),
        }
    }
}

/// Mirror of `NDPI_PROTOCOL_BITMASK` (an array of u32, length matches the
/// internal protocol count divided into 32-bit chunks). The actual length
/// is a libndpi internal constant; in 4.x it's well above 16 ints. We use
/// a safely-large buffer (1024 bits / 32 = 32 u32's; bumping to 64 for
/// safety against future protocol growth) — only the first N bits actually
/// addressed by libndpi are read, the rest are ignored.
#[repr(C)]
pub struct NdpiProtocolBitmask {
    pub fds_bits: [u32; 64],
}

impl NdpiProtocolBitmask {
    /// Set all bits — equivalent to NDPI_BITMASK_SET_ALL.
    pub fn all() -> Self {
        Self { fds_bits: [u32::MAX; 64] }
    }
}

// nDPI public API (subset).
extern "C" {
    pub fn ndpi_init_detection_module(g_ctx: *mut c_void) -> *mut NdpiDetectionModule;
    pub fn ndpi_exit_detection_module(ndpi: *mut NdpiDetectionModule);
    pub fn ndpi_finalize_initialization(ndpi: *mut NdpiDetectionModule) -> c_int;
    pub fn ndpi_set_protocol_detection_bitmask2(
        ndpi: *mut NdpiDetectionModule,
        bm: *const NdpiProtocolBitmask,
    ) -> c_int;

    pub fn ndpi_detection_process_packet(
        ndpi: *mut NdpiDetectionModule,
        flow: *mut NdpiFlow,
        packet: *const c_uchar,
        packet_len: u16,
        packet_time_ms: u64,
        input_info: *mut c_void, // ndpi_flow_input_info* — we always pass NULL
    ) -> NdpiProto;

    pub fn ndpi_is_protocol_detected(proto: NdpiProto) -> u8;
    pub fn ndpi_extra_dissection_possible(
        ndpi: *mut NdpiDetectionModule,
        flow: *mut NdpiFlow,
    ) -> u8;
    pub fn ndpi_get_proto_name(ndpi: *mut NdpiDetectionModule, proto_id: u16) -> *const c_char;
    pub fn ndpi_revision() -> *const c_char;

    /// Free all internally-allocated memory within an `ndpi_flow_struct`
    /// (HTTP URL/UA/content-type, TLS SNI/ALPN/cert DN, DNS strings, etc.)
    /// without freeing the flow struct itself. The caller still owns the
    /// outer buffer.
    pub fn ndpi_free_flow_data(flow: *mut NdpiFlow);
}

// Our shim helpers (see shim.c).
extern "C" {
    pub fn sg_ndpi_flow_sizeof() -> u32;
    pub fn sg_ndpi_flow_risk(flow: *const NdpiFlow) -> u64;
    pub fn sg_ndpi_flow_host(flow: *const NdpiFlow, dst: *mut c_char, dst_len: usize) -> usize;

    // ─── v5 security field extractors ────────────────────────────────
    pub fn sg_ndpi_flow_confidence(flow: *const NdpiFlow) -> u8;
    pub fn sg_ndpi_flow_ja3_client(flow: *const NdpiFlow, dst: *mut u8) -> c_int;
    pub fn sg_ndpi_flow_ja3_server(flow: *const NdpiFlow, dst: *mut u8) -> c_int;
    pub fn sg_ndpi_flow_tls_version(flow: *const NdpiFlow) -> u16;
    pub fn sg_ndpi_flow_tls_cert_sha1(flow: *const NdpiFlow, dst: *mut u8);
    pub fn sg_ndpi_flow_http_method(flow: *const NdpiFlow) -> u8;
    pub fn sg_ndpi_flow_http_status(flow: *const NdpiFlow) -> u16;
    pub fn sg_ndpi_flow_dns_answers(flow: *const NdpiFlow, dst: *mut u8) -> u8;

    // ─── v6 extended field extractors ────────────────────────────────
    pub fn sg_ndpi_flow_ja4_client(flow: *const NdpiFlow, dst: *mut c_char, dst_len: usize) -> usize;
    pub fn sg_ndpi_flow_ssh_hassh_client(flow: *const NdpiFlow, dst: *mut c_char, dst_len: usize) -> usize;
    pub fn sg_ndpi_flow_ssh_hassh_server(flow: *const NdpiFlow, dst: *mut c_char, dst_len: usize) -> usize;
    pub fn sg_ndpi_flow_tls_alpn(flow: *const NdpiFlow, dst: *mut c_char, dst_len: usize) -> usize;
    pub fn sg_ndpi_flow_tls_issuer_dn(flow: *const NdpiFlow, dst: *mut c_char, dst_len: usize) -> usize;
    pub fn sg_ndpi_flow_tls_subject_dn(flow: *const NdpiFlow, dst: *mut c_char, dst_len: usize) -> usize;
    pub fn sg_ndpi_flow_http_url(flow: *const NdpiFlow, dst: *mut c_char, dst_len: usize) -> usize;
    pub fn sg_ndpi_flow_http_user_agent(flow: *const NdpiFlow, dst: *mut c_char, dst_len: usize) -> usize;
    pub fn sg_ndpi_flow_http_content_type(flow: *const NdpiFlow, dst: *mut c_char, dst_len: usize) -> usize;
    pub fn sg_ndpi_flow_http_server(flow: *const NdpiFlow, dst: *mut c_char, dst_len: usize) -> usize;
}
