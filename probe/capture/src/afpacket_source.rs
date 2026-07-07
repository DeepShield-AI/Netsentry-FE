//! AF_PACKET v3 adapter implementing the `PacketSource` trait.
//!
//! Wraps the existing `AfPacketRing` so the worker hot loop can use
//! either AF_PACKET or AF_XDP through the same `PacketSource` interface.
//!
//! # Block lifecycle (2026-07 fix)
//!
//! Previous implementation released the block back to the kernel immediately
//! after extracting frame pointers, then read those pointers later in
//! `next_frame()`. This was unsound: the kernel is free to overwrite block
//! memory as soon as `block_status = TP_STATUS_KERNEL`. Under high traffic
//! (especially with multiple FANOUT workers), the kernel recycled blocks fast
//! enough that `next_frame()` read corrupt/overwritten data → parse failures
//! ("no packets captured") or SIGSEGV in downstream processing.
//!
//! Fix: we now hold the block kernel-locked (USER status) until ALL frames
//! are consumed, then release it in `drain_current_block()`.

use crate::afpacket::{self, AfPacketRing};
use crate::error::Result;
use crate::source::{PacketSource, RxFrame, SourceStats};

/// Adapter that implements `PacketSource` for the existing `AfPacketRing`.
pub struct AfPacketSource {
    ring: AfPacketRing,
    // Frame pointers from the currently held block. Valid only while
    // `has_block == true` (block is still kernel-locked / USER-owned).
    block_frames: Vec<RawFrame>,
    block_idx: usize,
    // Whether we currently hold a block that needs releasing.
    has_block: bool,
}

struct RawFrame {
    ts_ns: u64,
    orig_len: u32,
    data_ptr: *const u8,
    data_len: usize,
}

unsafe impl Send for AfPacketSource {}

impl AfPacketSource {
    pub fn new(ring: AfPacketRing) -> Self {
        AfPacketSource {
            ring,
            block_frames: Vec::new(),
            block_idx: 0,
            has_block: false,
        }
    }

    /// Open an AF_PACKET ring with the same parameters as before.
    pub fn open(
        iface: &str,
        block_size: usize,
        block_count: usize,
        frame_size: usize,
        block_timeout_ms: u32,
        fanout_id: u16,
    ) -> Result<Self> {
        let ring = AfPacketRing::open(
            iface,
            block_size,
            block_count,
            frame_size,
            block_timeout_ms,
            fanout_id,
        )?;
        Ok(Self::new(ring))
    }

    /// Release the currently held block back to the kernel and clear frame
    /// pointers. No-op if no block is held.
    fn drain_current_block(&mut self) {
        if self.has_block {
            self.ring.release_current_block();
            self.has_block = false;
        }
        self.block_frames.clear();
        self.block_idx = 0;
    }
}

impl PacketSource for AfPacketSource {
    fn poll(&mut self, timeout_ms: i32) -> Result<bool> {
        // If we still have frames from the current block, don't poll.
        if self.block_idx < self.block_frames.len() {
            return Ok(true);
        }

        // Previous block exhausted — release it and try to get a new one.
        self.drain_current_block();

        let has_data = self.ring.poll(timeout_ms)?;
        if !has_data {
            return Ok(false);
        }

        // Acquire the next block WITHOUT releasing it. The block stays in
        // USER status (kernel cannot overwrite) until we call
        // drain_current_block() after all frames are consumed.
        if let Some((block_ptr, num_pkts, offset)) = self.ring.next_block_no_release() {
            self.has_block = true;

            // SAFETY: block is user-owned and will remain so until
            // drain_current_block() is called. The mmap region is valid for
            // the lifetime of self.ring.
            let iter = unsafe { afpacket::iter_block_frames(block_ptr, num_pkts, offset) };
            for frame in iter {
                self.block_frames.push(RawFrame {
                    ts_ns: frame.ts_sec as u64 * 1_000_000_000 + frame.ts_nsec as u64,
                    orig_len: frame.orig_len,
                    data_ptr: frame.data.as_ptr(),
                    data_len: frame.data.len(),
                });
            }
            Ok(!self.block_frames.is_empty())
        } else {
            Ok(false)
        }
    }

    fn next_frame(&mut self) -> Option<RxFrame<'_>> {
        if self.block_idx >= self.block_frames.len() {
            return None;
        }

        let rf = &self.block_frames[self.block_idx];
        self.block_idx += 1;

        // SAFETY: data_ptr points into the mmap'd ring buffer. The block is
        // still in USER status (has_block == true) so the kernel cannot
        // overwrite it. The slice borrows from &mut self.
        let data = unsafe {
            std::slice::from_raw_parts(rf.data_ptr, rf.data_len)
        };

        Some(RxFrame {
            ts_ns: rf.ts_ns,
            orig_len: rf.orig_len,
            data,
        })
    }

    fn read_stats(&self) -> Result<SourceStats> {
        match self.ring.read_stats() {
            Ok(s) => Ok(SourceStats {
                packets: s.tp_packets as u64,
                drops: s.tp_drops as u64,
            }),
            Err(_) => Ok(SourceStats::default()),
        }
    }
}

impl Drop for AfPacketSource {
    fn drop(&mut self) {
        // Release any held block before the ring is dropped.
        self.drain_current_block();
    }
}
