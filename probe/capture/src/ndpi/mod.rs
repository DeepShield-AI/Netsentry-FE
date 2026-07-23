//! nDPI integration module.
//!
//! All FFI lives behind the `ndpi` cargo feature. When disabled, this
//! module compiles to a no-op stub so the rest of the capture path keeps
//! building without libndpi installed (CI / dev machines without the lib).
//!
//! Design (NetVisor lessons learned):
//!
//!   - One `Detector` per worker (per-CPU). nDPI is not thread-safe at
//!     the detection-module level for concurrent packet processing on the
//!     same instance.
//!
//!   - One `FlowCtx` per 5-tuple, allocated lazily by `Detector::process`.
//!     The struct is opaque to Rust (a raw byte buffer sized via the C
//!     shim) — we don't mirror the ~5 KB ndpi_flow_struct in Rust.
//!
//!   - Hot path: ~2 us/packet for protocols that finalize quickly (DNS,
//!     HTTP, TLS). Once a flow's protocol is decided, we stop calling
//!     into nDPI (Detector::is_done) so the cost goes to zero.
//!
//!   - Memory: 1.5 KB / FlowCtx. Capture FlowTable already caps the
//!     concurrent flow count per worker; we just hang a FlowCtx off
//!     each entry.

#[cfg(feature = "ndpi")]
mod ffi;

#[cfg(feature = "ndpi")]
mod detector;

#[cfg(feature = "ndpi")]
pub use detector::{Classification, Detector, FlowCtx, FLOW_CTX_BOX};

// ───── Stub types when the feature is disabled ─────────────────────────

#[cfg(not(feature = "ndpi"))]
mod stub {
    use std::marker::PhantomData;

    /// Disabled stub of [`Classification`].
    #[derive(Clone, Copy, Default, Debug)]
    pub struct Classification {
        pub master_proto: u16,
        pub app_proto: u16,
        pub category: u16,
        pub confidence: u8,
        pub is_final: bool,
        pub risk: u64,
    }

    pub struct Detector(PhantomData<()>);
    pub struct FlowCtx;

    impl Detector {
        pub fn new() -> Self { Self(PhantomData) }
        pub fn revision() -> &'static str { "stub" }
        pub fn flow_ctx_size(&self) -> usize { 0 }
        pub fn flow_host(&self, _flow: &FlowCtx) -> Option<String> { None }
        pub fn process(
            &mut self, _flow: &mut Option<Box<FlowCtx>>, _pkt: &[u8], _ts_ms: u64,
        ) -> Classification {
            Classification::default()
        }
        pub fn flow_ja3_client(&self, _flow: &FlowCtx) -> [u8; 16] { [0; 16] }
        pub fn flow_ja3_server(&self, _flow: &FlowCtx) -> [u8; 16] { [0; 16] }
        pub fn flow_tls_version(&self, _flow: &FlowCtx) -> u16 { 0 }
        pub fn flow_tls_cert_sha1(&self, _flow: &FlowCtx) -> [u8; 20] { [0; 20] }
        pub fn flow_ja4_client(&self, _flow: &FlowCtx) -> [u8; 37] { [0; 37] }
        pub fn flow_ssh_hassh_client(&self, _flow: &FlowCtx) -> [u8; 32] { [0; 32] }
        pub fn flow_ssh_hassh_server(&self, _flow: &FlowCtx) -> [u8; 32] { [0; 32] }
        pub fn flow_tls_alpn(&self, _flow: &FlowCtx) -> [u8; 16] { [0; 16] }
        pub fn flow_tls_issuer_dn(&self, _flow: &FlowCtx) -> [u8; 64] { [0; 64] }
        pub fn flow_tls_subject_dn(&self, _flow: &FlowCtx) -> [u8; 64] { [0; 64] }
        pub fn flow_http_url(&self, _flow: &FlowCtx) -> [u8; 64] { [0; 64] }
        pub fn flow_http_method(&self, _flow: &FlowCtx) -> u8 { 0 }
        pub fn flow_http_status(&self, _flow: &FlowCtx) -> u16 { 0 }
        pub fn flow_http_user_agent(&self, _flow: &FlowCtx) -> [u8; 64] { [0; 64] }
        pub fn flow_http_content_type(&self, _flow: &FlowCtx) -> [u8; 32] { [0; 32] }
        pub fn flow_http_server(&self, _flow: &FlowCtx) -> [u8; 32] { [0; 32] }
        pub fn flow_dns_answers(&self, _flow: &FlowCtx) -> ([u8; 64], u8) { ([0; 64], 0) }
    }
    pub const FLOW_CTX_BOX: usize = 0;
}

#[cfg(not(feature = "ndpi"))]
pub use stub::*;
