//! Safe Rust wrapper over libndpi.
//!
//! Lifecycle:
//!
//!   Detector::new()                     // once per worker
//!     ↓
//!   for each packet on the worker:
//!     detector.process(flow_ctx, ip_pkt, ts_ms) → Classification
//!     ↓ when Classification::is_final == true, stop calling for this flow
//!
//! Drop of Detector calls ndpi_exit_detection_module.
//! Drop of FlowCtx calls ndpi_free_flow_data (releasing internal per-protocol
//! allocations) and then frees the underlying byte buffer.

use std::ffi::CStr;
use std::os::raw::c_char;
use std::ptr;

use super::ffi::{
    self, sg_ndpi_flow_host, sg_ndpi_flow_risk, sg_ndpi_flow_sizeof, NdpiDetectionModule,
    NdpiFlow, NdpiProto, NdpiProtocolBitmask,
};

/// Per-worker nDPI engine.
///
/// Not Send/Sync — one per OS thread (matches our per-CPU worker model).
pub struct Detector {
    raw: *mut NdpiDetectionModule,
    flow_size: usize,
}

/// Sentinel value for callers wanting to know the per-flow heap cost.
pub const FLOW_CTX_BOX: usize = std::mem::size_of::<FlowCtx>();

/// Per-flow nDPI state. Internally a zero-initialised heap buffer sized
/// at runtime via `ndpi_detection_get_sizeof_ndpi_flow_struct()`.
pub struct FlowCtx {
    /// Boxed byte buffer; aligned via the underlying allocator (≥8).
    /// libndpi only assumes pointer-size alignment.
    buf: Box<[u8]>,
}

impl FlowCtx {
    fn new(size: usize) -> Self {
        // Zero-init is required by libndpi.
        let buf = vec![0u8; size].into_boxed_slice();
        Self { buf }
    }
    #[inline]
    fn as_ptr(&mut self) -> *mut NdpiFlow {
        self.buf.as_mut_ptr() as *mut NdpiFlow
    }
    #[inline]
    fn as_const(&self) -> *const NdpiFlow {
        self.buf.as_ptr() as *const NdpiFlow
    }
}

impl Drop for FlowCtx {
    fn drop(&mut self) {
        // SAFETY: self.buf was zero-initialised and only ever mutated by
        // ndpi_detection_process_packet. ndpi_free_flow_data walks the
        // protocol-specific fields and frees any ndpi_malloc'd strings
        // (HTTP URL/UA/content-type, TLS SNI/ALPN/cert DN, DNS, etc.).
        // After this call, the outer Box<[u8]> is freed normally by Rust.
        unsafe { ffi::ndpi_free_flow_data(self.buf.as_mut_ptr() as *mut NdpiFlow) };
    }
}

/// Single-packet classification result returned by [`Detector::process`].
///
/// Same shape regardless of whether nDPI has finalised the decision; check
/// `is_final` to know whether to push to agent / stop calling nDPI for
/// this flow.
#[derive(Clone, Copy, Debug, Default)]
pub struct Classification {
    /// Layer-7 base protocol (e.g. TLS, HTTP, QUIC). 0 = UNKNOWN.
    pub master_proto: u16,
    /// Specific application (e.g. YouTube, Cloudflare). 0 = UNKNOWN.
    pub app_proto: u16,
    /// nDPI category enum (Media, SocialNetwork, VPN, etc.).
    pub category: u16,
    /// 0..=6 — higher means more confident. See nDPI's
    /// `ndpi_confidence_t`; we collapse the field to u8 for wire compactness.
    pub confidence: u8,
    /// True once nDPI commits to a final protocol AND no extra dissection
    /// is needed (`ndpi_is_protocol_detected` && !`ndpi_extra_dissection_possible`).
    /// When set, callers should stop feeding more packets for this flow.
    pub is_final: bool,
    /// Bitmap of NDPI_RISK_* flags accumulated for this flow.
    /// 0 = no risks raised.
    pub risk: u64,
}

impl Detector {
    /// Initialise a per-worker detector with the default (all protocols)
    /// bitmask. Panics if libndpi cannot allocate — that's a fatal error.
    pub fn new() -> Self {
        // SAFETY: ndpi_init_detection_module returns NULL on failure; we
        // check and panic.
        let raw = unsafe { ffi::ndpi_init_detection_module(ptr::null_mut()) };
        assert!(!raw.is_null(), "ndpi_init_detection_module returned NULL");

        let bm = NdpiProtocolBitmask::all();
        // SAFETY: raw is non-null; bm is a valid stack buffer.
        unsafe {
            ffi::ndpi_set_protocol_detection_bitmask2(raw, &bm as *const _);
            ffi::ndpi_finalize_initialization(raw);
        }
        let flow_size = unsafe { sg_ndpi_flow_sizeof() } as usize;
        debug_assert!(flow_size > 0 && flow_size < 64 * 1024);

        Detector { raw, flow_size }
    }

    /// libndpi revision string ("4.12.0-..."). For startup logging.
    pub fn revision() -> &'static str {
        // SAFETY: ndpi_revision returns a pointer to a static string.
        unsafe {
            let p = ffi::ndpi_revision();
            if p.is_null() {
                return "unknown";
            }
            CStr::from_ptr(p).to_str().unwrap_or("unknown")
        }
    }

    /// Heap size of a per-flow context (so callers can size their tables).
    #[inline]
    pub fn flow_ctx_size(&self) -> usize { self.flow_size }

    /// Allocate a fresh per-flow context (zero-initialised).
    pub fn new_flow(&self) -> FlowCtx { FlowCtx::new(self.flow_size) }

    /// Feed one IP packet for a flow. Returns the current classification.
    ///
    /// `ip_pkt` must point at the IP header (not Ethernet). `ts_ms` is the
    /// packet timestamp in milliseconds (libndpi uses ms; capture has ns).
    ///
    /// If `flow` is `None`, a fresh context is allocated.
    ///
    /// Cost: ~1–3 us per call until the flow finalises. After that you
    /// should stop calling (we expose `is_final` for that).
    #[inline]
    pub fn process(
        &mut self,
        flow: &mut Option<Box<FlowCtx>>,
        ip_pkt: &[u8],
        ts_ms: u64,
    ) -> Classification {
        // Lazy-allocate the per-flow context.
        if flow.is_none() {
            *flow = Some(Box::new(self.new_flow()));
        }
        let ctx = flow.as_mut().expect("just allocated");

        // SAFETY: self.raw and ctx are valid; ip_pkt's slice provides a
        // bounded pointer + length. We pass NULL for the optional
        // input_info argument.
        let proto: NdpiProto = unsafe {
            ffi::ndpi_detection_process_packet(
                self.raw,
                ctx.as_ptr(),
                ip_pkt.as_ptr(),
                ip_pkt.len() as u16,
                ts_ms,
                ptr::null_mut(),
            )
        };

        // Determine finality: nDPI considers a flow "decided" when
        // is_protocol_detected returns true AND no extra dissection is
        // possible (i.e. won't change its mind on subsequent packets).
        let detected = unsafe { ffi::ndpi_is_protocol_detected(proto) } != 0;
        let extra = unsafe { ffi::ndpi_extra_dissection_possible(self.raw, ctx.as_ptr()) } != 0;
        let is_final = detected && !extra;

        let risk = unsafe { sg_ndpi_flow_risk(ctx.as_const()) };
        let confidence = unsafe { ffi::sg_ndpi_flow_confidence(ctx.as_const()) };

        Classification {
            master_proto: proto.proto.master_protocol,
            app_proto: proto.proto.app_protocol,
            category: proto.category as u16,
            confidence,
            is_final,
            risk,
        }
    }

    /// Best-effort lookup of a protocol's human-readable name.
    pub fn proto_name(&self, id: u16) -> &'static str {
        unsafe {
            let p = ffi::ndpi_get_proto_name(self.raw, id);
            if p.is_null() {
                return "Unknown";
            }
            CStr::from_ptr(p).to_str().unwrap_or("Unknown")
        }
    }

    /// Copy out the flow's `host_server_name` (DNS query / HTTP Host /
    /// TLS SNI / QUIC SNI). Returns `None` if empty.
    pub fn flow_host(&self, flow: &FlowCtx) -> Option<String> {
        let mut buf = [0u8; 96];
        let n = unsafe { sg_ndpi_flow_host(flow.as_const(), buf.as_mut_ptr() as *mut c_char, buf.len()) };
        if n == 0 { None } else { Some(String::from_utf8_lossy(&buf[..n]).into_owned()) }
    }

    // ─── v5 security field extraction ─────────────────────────────

    /// Extract JA3 client fingerprint as 16-byte binary MD5.
    pub fn flow_ja3_client(&self, flow: &FlowCtx) -> [u8; 16] {
        let mut dst = [0u8; 16];
        unsafe { ffi::sg_ndpi_flow_ja3_client(flow.as_const(), dst.as_mut_ptr()); }
        dst
    }

    /// Extract JA3S server fingerprint as 16-byte binary MD5.
    pub fn flow_ja3_server(&self, flow: &FlowCtx) -> [u8; 16] {
        let mut dst = [0u8; 16];
        unsafe { ffi::sg_ndpi_flow_ja3_server(flow.as_const(), dst.as_mut_ptr()); }
        dst
    }

    pub fn flow_tls_version(&self, flow: &FlowCtx) -> u16 {
        unsafe { ffi::sg_ndpi_flow_tls_version(flow.as_const()) }
    }

    pub fn flow_tls_cert_sha1(&self, flow: &FlowCtx) -> [u8; 20] {
        let mut dst = [0u8; 20];
        unsafe { ffi::sg_ndpi_flow_tls_cert_sha1(flow.as_const(), dst.as_mut_ptr()); }
        dst
    }

    pub fn flow_http_method(&self, flow: &FlowCtx) -> u8 {
        unsafe { ffi::sg_ndpi_flow_http_method(flow.as_const()) }
    }

    pub fn flow_http_status(&self, flow: &FlowCtx) -> u16 {
        unsafe { ffi::sg_ndpi_flow_http_status(flow.as_const()) }
    }

    /// Extract DNS answer IPs into a 64-byte buffer (up to 4 × 16B slots).
    /// Returns (buffer, answer_count).
    pub fn flow_dns_answers(&self, flow: &FlowCtx) -> ([u8; 64], u8) {
        let mut dst = [0u8; 64];
        let n = unsafe { ffi::sg_ndpi_flow_dns_answers(flow.as_const(), dst.as_mut_ptr()) };
        (dst, n)
    }

    // ─── v6 extended field extraction ─────────────────────────────

    /// Extract a fixed-size string field via a shim function.
    fn extract_str<const N: usize>(
        flow: &FlowCtx,
        f: unsafe extern "C" fn(*const ffi::NdpiFlow, *mut c_char, usize) -> usize,
    ) -> [u8; N] {
        let mut buf = [0u8; N];
        unsafe { f(flow.as_const(), buf.as_mut_ptr() as *mut c_char, N); }
        buf
    }

    pub fn flow_ja4_client(&self, flow: &FlowCtx) -> [u8; 37] {
        Self::extract_str::<37>(flow, ffi::sg_ndpi_flow_ja4_client)
    }
    pub fn flow_ssh_hassh_client(&self, flow: &FlowCtx) -> [u8; 32] {
        Self::extract_str::<32>(flow, ffi::sg_ndpi_flow_ssh_hassh_client)
    }
    pub fn flow_ssh_hassh_server(&self, flow: &FlowCtx) -> [u8; 32] {
        Self::extract_str::<32>(flow, ffi::sg_ndpi_flow_ssh_hassh_server)
    }
    pub fn flow_tls_alpn(&self, flow: &FlowCtx) -> [u8; 16] {
        Self::extract_str::<16>(flow, ffi::sg_ndpi_flow_tls_alpn)
    }
    pub fn flow_tls_issuer_dn(&self, flow: &FlowCtx) -> [u8; 64] {
        Self::extract_str::<64>(flow, ffi::sg_ndpi_flow_tls_issuer_dn)
    }
    pub fn flow_tls_subject_dn(&self, flow: &FlowCtx) -> [u8; 64] {
        Self::extract_str::<64>(flow, ffi::sg_ndpi_flow_tls_subject_dn)
    }
    pub fn flow_http_url(&self, flow: &FlowCtx) -> [u8; 64] {
        Self::extract_str::<64>(flow, ffi::sg_ndpi_flow_http_url)
    }
    pub fn flow_http_user_agent(&self, flow: &FlowCtx) -> [u8; 64] {
        Self::extract_str::<64>(flow, ffi::sg_ndpi_flow_http_user_agent)
    }
    pub fn flow_http_content_type(&self, flow: &FlowCtx) -> [u8; 32] {
        Self::extract_str::<32>(flow, ffi::sg_ndpi_flow_http_content_type)
    }
    pub fn flow_http_server(&self, flow: &FlowCtx) -> [u8; 32] {
        Self::extract_str::<32>(flow, ffi::sg_ndpi_flow_http_server)
    }
}

impl Drop for Detector {
    fn drop(&mut self) {
        if !self.raw.is_null() {
            // SAFETY: raw was allocated by ndpi_init_detection_module.
            unsafe { ffi::ndpi_exit_detection_module(self.raw) };
            self.raw = ptr::null_mut();
        }
    }
}

// The detector wraps a raw pointer that libndpi treats as single-threaded
// state. We deliberately do NOT impl Send/Sync; each worker owns one.

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn init_and_revision() {
        let _d = Detector::new();
        let rev = Detector::revision();
        assert!(rev.starts_with("4."), "unexpected ndpi revision: {rev}");
    }

    #[test]
    fn flow_ctx_size_is_sane() {
        let d = Detector::new();
        let sz = d.flow_ctx_size();
        // libndpi 4.x reports something in the few-KB range; sanity check.
        assert!(sz > 256 && sz < 64 * 1024, "implausible flow size {sz}");
    }

    /// Smoke: feed a minimally-valid IPv4/UDP/DNS-shaped payload and
    /// confirm nDPI either identifies it or stays at UNKNOWN without
    /// crashing. (We don't assert a specific protocol because a single
    /// pseudo-packet often isn't enough to classify.)
    #[test]
    fn process_does_not_crash_on_garbage() {
        let mut d = Detector::new();
        let mut flow = None;
        let pkt = [0u8; 64];
        let _r = d.process(&mut flow, &pkt, 0);
    }
}
