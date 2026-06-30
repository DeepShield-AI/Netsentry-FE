//! Abstract packet source trait — allows the worker hot loop to use either
//! AF_PACKET v3 or AF_XDP without knowing the underlying capture mechanism.

use crate::error::Result;

/// A received frame borrowed from the packet source's memory region.
/// The data slice is valid until the next call to `next_frame()` or the
/// source is dropped.
pub struct RxFrame<'a> {
    pub ts_ns: u64,
    pub orig_len: u32,
    pub data: &'a [u8],
}

/// Statistics from the packet source (kernel-reported).
#[derive(Debug, Default, Clone, Copy)]
pub struct SourceStats {
    pub packets: u64,
    pub drops: u64,
}

/// PacketSource abstracts the capture mechanism (AF_PACKET or AF_XDP).
/// Implementations must be `Send` because each worker owns one on its
/// dedicated OS thread.
pub trait PacketSource: Send {
    /// Wait until at least one frame is likely available, or timeout.
    /// Returns `Ok(true)` if data is ready, `Ok(false)` on timeout.
    fn poll(&mut self, timeout_ms: i32) -> Result<bool>;

    /// Return the next available frame, or `None` if the internal buffer
    /// is exhausted. The returned `RxFrame` borrows from `&mut self` —
    /// callers must drop it before calling `next_frame()` again.
    fn next_frame(&mut self) -> Option<RxFrame<'_>>;

    /// Read kernel-reported statistics since the last call.
    fn read_stats(&self) -> Result<SourceStats>;
}
