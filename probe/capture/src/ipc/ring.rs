//! Shared-memory SPSC ring buffer。
//!
//! 单生产者（capture worker）→ 单消费者（agent reader）。
//! Layout:
//!   [Header (cache-line aligned) | slot 0 | slot 1 | ... | slot N-1]
//!
//! 每个 slot：[u32 len | bytes...]，len ≤ slot_size - 4。
//!
//! 满则丢——hot path 绝不阻塞。drop_count 通过 Heartbeat 暴露。

use std::fs::OpenOptions;
use std::os::fd::AsRawFd;
use std::os::unix::fs::OpenOptionsExt;
use std::path::Path;
use std::sync::atomic::{AtomicU64, Ordering};

use crate::error::{Error, Result};

const RING_MAGIC: u32 = 0x5347_5247; // "SGRG"
const RING_VERSION: u32 = 1;

#[repr(C, align(64))]
struct Header {
    magic: u32,
    version: u32,
    capacity: u32,
    slot_size: u32,
    _pad0: [u8; 48],

    write_idx: AtomicU64,
    _pad1: [u8; 56],

    read_idx: AtomicU64,
    _pad2: [u8; 56],

    drop_count: AtomicU64,
    _pad3: [u8; 56],
}

pub struct IpcWriter {
    map: *mut u8,
    map_len: usize,
    capacity: u64,
    slot_size: u64,
    /// High-water mark: normal (packet) pushes are rejected when the ring
    /// occupancy reaches this threshold, reserving the remaining slots for
    /// priority control frames (heartbeats, flow snapshots). Set to 7/8 of
    /// capacity so ~12.5% of the ring is always available for control data.
    normal_limit: u64,
    header: *mut Header,
    slots_base: *mut u8,
    /// 保留 fd 让 mmap 持续可访问（mmap 不依赖 fd 但保留更稳妥）
    _file: std::fs::File,
}

// Worker 独占持有，跨线程安全
unsafe impl Send for IpcWriter {}

impl IpcWriter {
    pub fn create(path: &Path, capacity: usize, slot_size: usize) -> Result<Self> {
        if !capacity.is_power_of_two() {
            return Err(Error::Ipc("capacity must be power of two".into()));
        }
        if slot_size < 64 {
            return Err(Error::Ipc("slot_size too small (<64)".into()));
        }

        let header_size = std::mem::size_of::<Header>();
        let total = header_size + capacity * slot_size;

        let file = OpenOptions::new()
            .read(true)
            .write(true)
            .create(true)
            .truncate(false)
            .mode(0o600)
            .open(path)?;
        file.set_len(total as u64)?;

        // SAFETY: mmap with valid fd and length.
        let map = unsafe {
            libc::mmap(
                std::ptr::null_mut(),
                total,
                libc::PROT_READ | libc::PROT_WRITE,
                libc::MAP_SHARED,
                file.as_raw_fd(),
                0,
            )
        };
        if map == libc::MAP_FAILED {
            return Err(Error::Io(std::io::Error::last_os_error()));
        }

        let header_ptr = map as *mut Header;
        // SAFETY: header_ptr points to mapped memory ≥ size_of::<Header>().
        unsafe {
            // Volatile read magic to check if already initialized by previous run.
            let existing_magic = std::ptr::read_volatile(&(*header_ptr).magic);
            if existing_magic != RING_MAGIC {
                // First-time init.
                std::ptr::write(
                    &mut (*header_ptr).magic,
                    RING_MAGIC,
                );
                std::ptr::write(
                    &mut (*header_ptr).version,
                    RING_VERSION,
                );
                std::ptr::write(
                    &mut (*header_ptr).capacity,
                    capacity as u32,
                );
                std::ptr::write(
                    &mut (*header_ptr).slot_size,
                    slot_size as u32,
                );
                (*header_ptr).write_idx.store(0, Ordering::SeqCst);
                (*header_ptr).read_idx.store(0, Ordering::SeqCst);
                (*header_ptr).drop_count.store(0, Ordering::SeqCst);
            } else {
                // Crash recovery: reset write/read indices (no consumer should be
                // active at startup). drop_count preserved as cumulative gauge.
                (*header_ptr).write_idx.store(0, Ordering::SeqCst);
                (*header_ptr).read_idx.store(0, Ordering::SeqCst);
            }
        }

        // SAFETY: slots_base is within mapped region.
        let slots_base = unsafe { (map as *mut u8).add(header_size) };

        let cap64 = capacity as u64;
        Ok(Self {
            map: map as *mut u8,
            map_len: total,
            capacity: cap64,
            slot_size: slot_size as u64,
            // Reserve 5% of slots for control frames (flow snapshots use
            // try_push_priority which bypasses this limit).
            normal_limit: cap64 - (cap64 / 20),
            header: header_ptr,
            slots_base,
            _file: file,
        })
    }

    /// Normal-priority push (packet data). Rejected when ring occupancy
    /// reaches the high-water mark (~87.5%), preserving headroom for control
    /// frames. This is the hot-path call.
    #[inline]
    pub fn try_push(&self, payload: &[u8]) -> std::result::Result<(), ()> {
        self.push_inner(payload, self.normal_limit)
    }

    /// Priority push for control frames (heartbeats, flow snapshots). Uses
    /// the full ring capacity so these critical frames are only dropped when
    /// the ring is truly 100% full.
    #[inline]
    pub fn try_push_priority(&self, payload: &[u8]) -> std::result::Result<(), ()> {
        self.push_inner(payload, self.capacity)
    }

    /// Internal push with configurable occupancy limit.
    #[inline(always)]
    fn push_inner(&self, payload: &[u8], limit: u64) -> std::result::Result<(), ()> {
        let max_payload = self.slot_size as usize - 4;
        if payload.len() > max_payload {
            // SAFETY: header is a valid pointer to live Header.
            unsafe { (*self.header).drop_count.fetch_add(1, Ordering::Relaxed); }
            return Err(());
        }

        // SAFETY: header is valid; SPSC semantics — we are sole writer.
        let (w, r) = unsafe {
            let w = (*self.header).write_idx.load(Ordering::Relaxed);
            let r = (*self.header).read_idx.load(Ordering::Acquire);
            (w, r)
        };

        if w.wrapping_sub(r) >= limit {
            unsafe { (*self.header).drop_count.fetch_add(1, Ordering::Relaxed); }
            return Err(());
        }

        let mask = self.capacity - 1;
        let slot_idx = (w & mask) as usize;
        // SAFETY: slot_idx < capacity, slot_size bytes are within mapped region.
        unsafe {
            let slot_ptr = self.slots_base.add(slot_idx * self.slot_size as usize);
            std::ptr::write_unaligned(slot_ptr as *mut u32, payload.len() as u32);
            std::ptr::copy_nonoverlapping(payload.as_ptr(), slot_ptr.add(4), payload.len());

            // Release: ensures the consumer sees the slot bytes before the new write_idx.
            (*self.header).write_idx.store(w + 1, Ordering::Release);
        }
        Ok(())
    }

    /// Batch push: write multiple payloads with a single `write_idx` store.
    /// Returns the number of frames successfully pushed (may be < payloads.len()
    /// if the ring fills up mid-batch).
    ///
    /// When the initial `avail` is insufficient, re-reads `read_idx` once to
    /// reclaim slots freed by the consumer since the first check. This
    /// eliminates drops caused by stale read_idx in the hot path.
    #[inline]
    pub fn try_push_batch(&self, payloads: &[&[u8]]) -> usize {
        if payloads.is_empty() {
            return 0;
        }

        let max_payload = self.slot_size as usize - 4;
        let mask = self.capacity - 1;

        // SAFETY: header is valid; SPSC — sole writer.
        let w = unsafe { (*self.header).write_idx.load(Ordering::Relaxed) };
        let r = unsafe { (*self.header).read_idx.load(Ordering::Acquire) };
        let mut avail = self.normal_limit.saturating_sub(w.wrapping_sub(r)) as usize;

        // If no space, re-read read_idx — consumer may have drained slots.
        if avail == 0 {
            std::hint::spin_loop();
            let r2 = unsafe { (*self.header).read_idx.load(Ordering::Acquire) };
            avail = self.normal_limit.saturating_sub(w.wrapping_sub(r2)) as usize;
            if avail == 0 {
                unsafe { (*self.header).drop_count.fetch_add(payloads.len() as u64, Ordering::Relaxed); }
                return 0;
            }
        }

        let mut pushed = 0usize;
        let mut oversize = 0usize;
        let mut idx = 0usize;
        while idx < payloads.len() && pushed < avail {
            let payload = payloads[idx];
            idx += 1;
            if payload.len() > max_payload {
                oversize += 1;
                continue;
            }
            let slot_idx = ((w + pushed as u64) & mask) as usize;
            unsafe {
                let slot_ptr = self.slots_base.add(slot_idx * self.slot_size as usize);
                std::ptr::write_unaligned(slot_ptr as *mut u32, payload.len() as u32);
                std::ptr::copy_nonoverlapping(payload.as_ptr(), slot_ptr.add(4), payload.len());
            }
            pushed += 1;
        }

        if pushed > 0 {
            unsafe {
                (*self.header).write_idx.store(w + pushed as u64, Ordering::Release);
            }
        }

        // Remaining frames that couldn't fit: re-read read_idx to
        // reclaim slots freed by the consumer during the first pass.
        let remaining = &payloads[idx..];
        if !remaining.is_empty() {
            let r3 = unsafe { (*self.header).read_idx.load(Ordering::Acquire) };
            let w2 = w + pushed as u64;
            let avail2 = self.normal_limit.saturating_sub(w2.wrapping_sub(r3)) as usize;
            let mut pushed2 = 0usize;
            for payload in remaining.iter() {
                if payload.len() > max_payload {
                    oversize += 1;
                    continue;
                }
                if pushed2 >= avail2 {
                    break;
                }
                let slot_idx = ((w2 + pushed2 as u64) & mask) as usize;
                unsafe {
                    let slot_ptr = self.slots_base.add(slot_idx * self.slot_size as usize);
                    std::ptr::write_unaligned(slot_ptr as *mut u32, payload.len() as u32);
                    std::ptr::copy_nonoverlapping(payload.as_ptr(), slot_ptr.add(4), payload.len());
                }
                pushed2 += 1;
            }
            if pushed2 > 0 {
                unsafe {
                    (*self.header).write_idx.store(w2 + pushed2 as u64, Ordering::Release);
                }
                pushed += pushed2;
            }
        }

        // Count drops: oversize + ring-full (no double counting).
        let ring_full_drops = payloads.len() - pushed - oversize;
        let total_drops = ring_full_drops + oversize;
        if total_drops > 0 {
            unsafe { (*self.header).drop_count.fetch_add(total_drops as u64, Ordering::Relaxed); }
        }

        pushed
    }

    pub fn drop_count(&self) -> u64 {
        // SAFETY: header is valid.
        unsafe { (*self.header).drop_count.load(Ordering::Relaxed) }
    }

    /// Returns ring occupancy as a fraction 0..256 (fixed-point ×256).
    /// 0 = empty, 256 = full.  Used by adaptive sampling to throttle
    /// IPC push rate before the ring fills and drops start.
    #[inline]
    pub fn occupancy_frac256(&self) -> u32 {
        let (w, r) = unsafe {
            let w = (*self.header).write_idx.load(Ordering::Relaxed);
            let r = (*self.header).read_idx.load(Ordering::Relaxed);
            (w, r)
        };
        let used = w.wrapping_sub(r);
        // Avoid division: capacity is power-of-2, use shift.
        // frac256 = used * 256 / capacity
        ((used << 8) / self.capacity) as u32
    }
}

impl Drop for IpcWriter {
    fn drop(&mut self) {
        // SAFETY: we own the mapping.
        unsafe {
            libc::munmap(self.map as *mut _, self.map_len);
        }
    }
}
