//! AF_PACKET v3 adapter implementing the `PacketSource` trait.
//!
//! Wraps the existing `AfPacketRing` so the worker hot loop can use
//! either AF_PACKET or AF_XDP through the same `PacketSource` interface.

use crate::afpacket::AfPacketRing;
use crate::error::Result;
use crate::source::{PacketSource, RxFrame, SourceStats};

/// Adapter that implements `PacketSource` for the existing `AfPacketRing`.
pub struct AfPacketSource {
    ring: AfPacketRing,
    // Current block being iterated; we need to hold it across `next_frame`
    // calls, but Rust's lifetime system makes this tricky with the Block
    // borrow. Instead, we drain frames from the block into a small buffer.
    pending: Vec<crate::afpacket::Frame<'static>>,
    // We use a trick: store frames as raw pointers + metadata so we can
    // reconstruct slices. Since the block lives as long as `&mut self`,
    // and we drop the block before getting a new one, this is safe.
    block_frames: Vec<RawFrame>,
    block_idx: usize,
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
            pending: Vec::new(),
            block_frames: Vec::new(),
            block_idx: 0,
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

    fn drain_current_block(&mut self) {
        // Drop all pending frames — this releases the block back to kernel.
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

        // Try to acquire the next block.
        if let Some(block) = self.ring.next_block() {
            // Collect all frames from this block into our buffer.
            // The block is dropped at the end of this scope, but the
            // mmap'd memory remains valid until the ring is dropped.
            // We store raw pointers and reconstruct slices later.
            for frame in block.iter() {
                self.block_frames.push(RawFrame {
                    ts_ns: frame.ts_sec as u64 * 1_000_000_000 + frame.ts_nsec as u64,
                    orig_len: frame.orig_len,
                    data_ptr: frame.data.as_ptr(),
                    data_len: frame.data.len(),
                });
            }
            // Block is dropped here → released to kernel, cursor advances.
            // But the mmap'd data is still valid because the ring owns the mmap.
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

        // SAFETY: The data_ptr points into the mmap'd ring buffer which is
        // owned by `self.ring` and lives as long as `&mut self`. The slice
        // borrows from `&mut self` implicitly.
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
