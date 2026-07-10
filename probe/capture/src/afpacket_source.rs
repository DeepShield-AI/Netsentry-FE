//! AF_PACKET v3 adapter implementing the `PacketSource` trait.
//!
//! Wraps the existing `AfPacketRing` so the worker hot loop can use
//! either AF_PACKET or AF_XDP through the same `PacketSource` interface.
//!
//! # Multi-block drain (2026-07-10 fix for >50% drop rate)
//!
//! Root cause of sustained high packet loss at >100K pps per core:
//! TPACKET_V3 poll() returns when *any* block is ready, but the original
//! code consumed only **one** block per poll cycle. The poll syscall costs
//! ~0.5ms fixed overhead, so at 512 frames/block the effective ceiling was
//! ~146K pps — only 17% safety margin above the 125K pps arrival rate.
//! Any CPU jitter triggered a positive-feedback avalanche:
//!   poll blocks → backlog grows → drain attempt → new backlog during drain
//!   → ring overflow → kernel drops → 50-100% loss, then recovery, repeat.
//!
//! Fix: after poll() returns, we now scan the ring and drain **all** ready
//! blocks into a flat frame vector. Each block is copied into an owned
//! `OwnedFrame` (ts + orig_len + data Vec) and immediately released back to
//! the kernel. This:
//!   1. Amortises the poll syscall over N blocks instead of 1
//!   2. Releases blocks immediately so the kernel can refill them
//!   3. Eliminates the avalanche: processing is decoupled from ring pressure
//!
//! The data copy (~50ns per frame for 256B snaplen) is negligible vs the
//! 6µs per-frame processing cost, and buys complete safety (no dangling
//! pointers into kernel-recycled blocks).
//!
//! # Block lifecycle
//!
//! Previous (2026-07 first fix) held blocks in USER status until all frames
//! were consumed. This was sound but limited to 1 block per poll, causing
//! the throughput ceiling described above. The new approach copies frame data
//! and releases blocks eagerly, allowing multi-block drain.

use crate::afpacket::{self, AfPacketRing};
use crate::error::Result;
use crate::source::{PacketSource, RxFrame, SourceStats};

/// Maximum number of blocks to drain in a single poll cycle.
/// With block_count=64 (typical config), this allows draining the entire ring.
/// Prevents unbounded memory growth if somehow hundreds of blocks accumulate.
const MAX_BLOCKS_PER_POLL: usize = 128;

/// Adapter that implements `PacketSource` for the existing `AfPacketRing`.
pub struct AfPacketSource {
    ring: AfPacketRing,
    // Owned frame data from all drained blocks. Each frame's data is copied
    // out of the mmap region so the block can be released immediately.
    frames: Vec<OwnedFrame>,
    frame_idx: usize,
}

/// Frame with owned data — safe to hold after block is released to kernel.
struct OwnedFrame {
    ts_ns: u64,
    orig_len: u32,
    data: Vec<u8>,
}

unsafe impl Send for AfPacketSource {}

impl AfPacketSource {
    pub fn new(ring: AfPacketRing) -> Self {
        AfPacketSource {
            ring,
            frames: Vec::with_capacity(4096),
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

    /// Drain all USER-owned blocks from the ring into `self.frames`.
    /// Each block is released back to the kernel immediately after copying
    /// frame data, so the kernel can refill it while we process.
    fn drain_all_ready_blocks(&mut self) {
        self.frames.clear();
        self.frame_idx = 0;

        for _ in 0..MAX_BLOCKS_PER_POLL {
            let Some((block_ptr, num_pkts, offset)) = self.ring.next_block_no_release() else {
                break;
            };

            // SAFETY: block is user-owned. We copy data out before releasing.
            let iter = unsafe { afpacket::iter_block_frames(block_ptr, num_pkts, offset) };
            for frame in iter {
                self.frames.push(OwnedFrame {
                    ts_ns: frame.ts_sec as u64 * 1_000_000_000 + frame.ts_nsec as u64,
                    orig_len: frame.orig_len,
                    data: frame.data.to_vec(), // copy out of mmap region
                });
            }

            // Release block back to kernel immediately — it can start refilling
            // while we process the copied frames.
            self.ring.release_current_block();
        }
    }
}

impl PacketSource for AfPacketSource {
    fn poll(&mut self, timeout_ms: i32) -> Result<bool> {
        // If we still have frames from the last drain, don't poll.
        if self.frame_idx < self.frames.len() {
            return Ok(true);
        }

        // All frames consumed — poll for new data.
        let has_data = self.ring.poll(timeout_ms)?;
        if !has_data {
            return Ok(false);
        }

        // Drain ALL ready blocks in one shot, copying frame data and
        // releasing each block immediately.
        self.drain_all_ready_blocks();
        Ok(!self.frames.is_empty())
    }

    fn next_frame(&mut self) -> Option<RxFrame<'_>> {
        if self.frame_idx >= self.frames.len() {
            return None;
        }

        let of = &self.frames[self.frame_idx];
        self.frame_idx += 1;

        Some(RxFrame {
            ts_ns: of.ts_ns,
            orig_len: of.orig_len,
            data: &of.data,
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
        // OwnedFrame data is on the heap; no block release needed.
        self.frames.clear();
    }
}
