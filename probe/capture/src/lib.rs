//! NetSentry capture sidecar — library face.
//!
//! `main.rs` and the `tests/` integration tests both depend on these modules.
//! Keep this list in sync with `main.rs` if a new module is added.

pub mod afpacket;
pub mod afpacket_source;
pub mod config;
pub mod ebpf;
pub mod error;
pub mod flow;
pub mod index;
pub mod ipc;
pub mod metrics;
pub mod ndpi;
pub mod parser;
pub mod pcap;
pub mod source;
pub mod worker;
pub mod xdp;

/// Phase 6: C FFI exports for agent-embedded capture mode.
/// Only compiled with `--features embedded` (staticlib).
#[cfg(feature = "embedded")]
pub mod ffi;
