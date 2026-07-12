//! AF_PACKET v3 adapter implementing the `PacketSource` trait.
//!
//! Wraps the existing `AfPacketRing` so the worker hot loop can use
//! either AF_PACKET or AF_XDP through the same `PacketSource` interface.
//!
//! # Arena + bounded drain (2026-07-10 v3)
//!
//! ## History
//!
//! v1 (original): 1 block per poll → poll syscall bottleneck → 50%+ drops.
//! v2 (first fix): drain ALL blocks per poll → eliminated syscall bottleneck.
//!   But: 65K individual `Vec<u8>` allocations per cycle caused allocator
//!   contention across 16 workers, and draining 65K frames into one batch
//!   meant 6-second processing stalls during latency spikes → ring overflow
//!   → kernel drops resumed at 50-100%.
//!
//! ## v3 design (this version)
//!
//! Two changes fix both failure modes:
//!
//! 1. **Arena buffer**: Frame data is appended contiguously to a single
//!    `Vec<u8>` (cleared but not freed between cycles). Eliminates 65K
//!    malloc/free per cycle → zero allocator contention.
//!
//! 2. **Bounded drain** (`MAX_BLOCKS_PER_DRAIN=8`): Each poll cycle drains
//!    at most 8 blocks (~8K frames). This bounds processing time to ~6ms
//!    at 1µs/frame. Even during 50µs/frame latency spikes, one batch takes
//!    ~400ms while the remaining 56 blocks (of 64 total) absorb ~25K
//!    incoming packets — preventing ring overflow.
//!
//! 3. **Non-blocking re-check**: After processing a batch, `poll()` tries
//!    to grab more blocks by checking block status atomics directly,
//!    skipping the poll syscall entirely. The syscall only fires when NO
//!    blocks are ready. Under sustained load, this means zero syscall
//!    overhead between batches.
//!
//! ## Throughput math
//!
//! With 8 blocks × ~1024 frames/block:
//!   - Poll syscall cost: ~0.5ms (only when ring is empty)
//!   - Batch drain (memcpy to arena): ~50µs
//!   - Batch processing: ~6ms at 1µs/frame
//!   - Cycle time: ~6ms → 1.3M fps per worker (vs 62.5K pps arrival)
//!   - Safety margin: 20x
//!
//! During 50µs/frame spike:
//!   - Batch processing: 8K × 50µs = 400ms
//!   - Packets arriving during stall: 400ms × 62.5K = 25K
//!   - Ring buffer remaining: 56 blocks × 1024 = 57K frame capacity
//!   - Margin: 57K / 25K = 2.3x → NO drops

use crate::afpacket::{self, AfPacketRing};
use crate::error::Result;
use crate::source::{PacketSource, RxFrame, SourceStats};

/// Maximum blocks to drain per poll call. Limits per-cycle processing time
/// to ~6ms at 1µs/frame with ~1024 frames/block, while still amortising
/// the ~0.5ms poll syscall cost to near zero (non-blocking re-check).
///
/// Even during latency spikes (50µs/frame), 8 blocks × 1024 frames = 8192
/// frames × 50µs = 410ms processing, while the remaining 56 blocks buffer
/// ~25K incoming packets — preventing the avalanche that occurred when all
/// 64 blocks were drained and processed as a single 6-second batch.
const MAX_BLOCKS_PER_DRAIN: usize = 8;

/// Adapter that implements `PacketSource` for the existing `AfPacketRing`.
pub struct AfPacketSource {
    ring: AfPacketRing,
    /// Single contiguous buffer holding all frame data from the current batch.
    /// Cleared (length reset) between batches without deallocating — the
    /// underlying allocation is reused across cycles, so after the first
    /// high-traffic burst there are zero allocator calls on the hot path.
    arena: Vec<u8>,
    /// Frame metadata with (offset, len) into arena. One entry per captured
    /// frame. 20 bytes per entry vs 72 bytes for the old `Vec<u8>`-based
    /// `OwnedFrame`.
    frames: Vec<FrameMeta>,
    frame_idx: usize,
}

/// Lightweight frame descriptor — indexes into the arena buffer.
struct FrameMeta {
    ts_ns: u64,
    orig_len: u32,
    data_offset: u32,
    data_len: u32,
}

unsafe impl Send for AfPacketSource {}

impl AfPacketSource {
    pub fn new(ring: AfPacketRing) -> Self {
        AfPacketSource {
            ring,
            // Pre-allocate for 8 blocks × ~1024 frames × ~1KB avg ≈ 8MB.
            // Grows once on first burst and stays allocated.
            arena: Vec::with_capacity(8 * 1024 * 1024),
            frames: Vec::with_capacity(8192),
            frame_idx: 0,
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

    /// Drain up to `max_blocks` USER-owned blocks from the ring.
    /// Frame data is appended contiguously to `self.arena` (single buffer,
    /// one `extend_from_slice` per frame, no individual heap allocs), and
    /// each block is released back to the kernel immediately after copying.
    fn drain_ready_blocks(&mut self, max_blocks: usize) {
        self.arena.clear();
        self.frames.clear();
        self.frame_idx = 0;

        for _ in 0..max_blocks {
            let Some((block_ptr, num_pkts, offset)) = self.ring.next_block_no_release() else {
                break;
            };

            // SAFETY: block is user-owned. We copy data into arena before releasing.
            let iter = unsafe { afpacket::iter_block_frames(block_ptr, num_pkts, offset) };
            for frame in iter {
                let data_offset = self.arena.len() as u32;
                self.arena.extend_from_slice(frame.data);
                self.frames.push(FrameMeta {
                    ts_ns: frame.ts_sec as u64 * 1_000_000_000 + frame.ts_nsec as u64,
                    orig_len: frame.orig_len,
                    data_offset,
                    data_len: frame.data.len() as u32,
                });
            }

            // Release block immediately — kernel can start refilling while
            // we process the copied frames from the arena.
            self.ring.release_current_block();
        }
    }
}

impl PacketSource for AfPacketSource {
    fn poll(&mut self, timeout_ms: i32) -> Result<bool> {
        // If we still have frames from the last drain, keep processing.
        if self.frame_idx < self.frames.len() {
            return Ok(true);
        }

        // Try to drain more blocks WITHOUT a syscall. When processing the
        // previous batch took time, new blocks may have accumulated in the
        // ring. Checking block status is just an atomic load on the mmap'd
        // descriptor — no kernel transition.
        self.drain_ready_blocks(MAX_BLOCKS_PER_DRAIN);
        if !self.frames.is_empty() {
            return Ok(true);
        }

        // No blocks ready — blocking poll syscall. Only reached when we've
        // caught up with the kernel (all blocks in KERNEL status).
        let has_data = self.ring.poll(timeout_ms)?;
        if !has_data {
            return Ok(false);
        }

        self.drain_ready_blocks(MAX_BLOCKS_PER_DRAIN);
        Ok(!self.frames.is_empty())
    }

    fn next_frame(&mut self) -> Option<RxFrame<'_>> {
        if self.frame_idx >= self.frames.len() {
            return None;
        }

        let fm = &self.frames[self.frame_idx];
        self.frame_idx += 1;

        let start = fm.data_offset as usize;
        let end = start + fm.data_len as usize;

        Some(RxFrame {
            ts_ns: fm.ts_ns,
            orig_len: fm.orig_len,
            data: &self.arena[start..end],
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
        // Arena and frames are heap-allocated Vec's; drop is automatic.
        // No block release needed — all blocks were released during drain.
    }
}
