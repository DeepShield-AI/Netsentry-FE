//! AF_PACKET v3 (TPACKET_V3) mmap ring buffer.
//!
//! 这是 M1 production path——稳定可靠 10Gbps 抓包的选择。
//!
//! 设计要点：
//! - PACKET_RX_RING + mmap：零拷贝读取，kernel DMA 直接写入 userspace 可见的环
//! - PACKET_FANOUT_CPU：多 worker 共享一个 fanout group，内核按 CPU 分流，
//!   保证同一流总是落到同一 worker（与 RSS 协同）
//! - 每个 worker 持有独立 socket + 独立 ring + 独立流表，**零跨线程同步**
//! - 阻塞模型：poll(timeout) → walk block → release block
//!
//! 参考：
//! - Linux: Documentation/networking/packet_mmap.rst
//! - Suricata af-packet runmode（同款方案，跑了十年）

use std::ffi::CString;
use std::mem;
use std::os::fd::{AsRawFd, FromRawFd, OwnedFd, RawFd};
use std::sync::atomic::{AtomicU32, Ordering};

use crate::error::{Error, Result};

// ===== AF_PACKET / TPACKET_V3 constants (not in libc crate) =====

const PACKET_VERSION: libc::c_int = 10;
const PACKET_RX_RING: libc::c_int = 5;
const PACKET_FANOUT: libc::c_int = 18;
const PACKET_STATISTICS: libc::c_int = 6;

const TPACKET_V3: libc::c_int = 2;

const PACKET_FANOUT_CPU: u32 = 1;
const PACKET_FANOUT_FLAG_DEFRAG: u32 = 0x8000;
const PACKET_FANOUT_FLAG_ROLLOVER: u32 = 0x1000;

const ETH_P_ALL: u16 = 0x0003;

/// `struct tpacket_req3` (kernel: include/uapi/linux/if_packet.h)
#[repr(C)]
#[derive(Default)]
struct TpacketReq3 {
    tp_block_size: u32,
    tp_block_nr: u32,
    tp_frame_size: u32,
    tp_frame_nr: u32,
    tp_retire_blk_tov: u32,
    tp_sizeof_priv: u32,
    tp_feature_req_word: u32,
}

/// V3 block descriptor — `struct tpacket_block_desc` from
/// `include/uapi/linux/if_packet.h`.
///
/// Layout:
///   u32 version           // = TPACKET_V3 (== 2)
///   u32 offset_to_priv
///   struct tpacket_hdr_v1 {
///       u32 block_status  // ← THIS is what we atomic-load (offset 8)
///       u32 num_pkts
///       u32 offset_to_first_pkt
///       ...
///   }
#[repr(C)]
#[allow(dead_code)]
struct TpacketBdHeader {
    version: u32,
    offset_to_priv: u32,
    block_status: u32,
    num_pkts: u32,
    offset_to_first_pkt: u32,
    blk_len: u32,
    seq_num: u64,
    ts_first_pkt_sec: u32,
    ts_first_pkt_nsec: u32,
    ts_last_pkt_sec: u32,
    ts_last_pkt_nsec: u32,
}

/// Byte offset of `block_status` inside the block descriptor (= 8).
pub const BLOCK_STATUS_OFFSET: usize = 8;

/// Test probe: return the actual runtime offset of `TpacketBdHeader::block_status`.
/// Used by integration tests to lock down the layout we depend on for atomic
/// status reads (see the 2026-06 bug where this was wrongly assumed to be 0).
#[doc(hidden)]
pub fn _runtime_block_status_offset() -> usize {
    // SAFETY: read-only address arithmetic on a zeroed local struct.
    let hdr: TpacketBdHeader = unsafe { std::mem::zeroed() };
    let base = &hdr as *const _ as usize;
    let field = std::ptr::addr_of!(hdr.block_status) as usize;
    field - base
}

/// V3 per-frame header: `struct tpacket3_hdr`.
#[repr(C)]
#[allow(dead_code)]
struct Tpacket3Hdr {
    tp_next_offset: u32,
    tp_sec: u32,
    tp_nsec: u32,
    tp_snaplen: u32,
    tp_len: u32,
    tp_status: u32,
    tp_mac: u16,
    tp_net: u16,
    // followed by hv1 (vlan info) — we don't read it
}

/// `struct tpacket_stats_v3`
#[repr(C)]
#[derive(Default, Debug, Clone, Copy)]
pub struct PacketStatsV3 {
    pub tp_packets: u32,
    pub tp_drops: u32,
    pub tp_freeze_q_cnt: u32,
}

const TP_STATUS_USER: u32 = 1;
const TP_STATUS_KERNEL: u32 = 0;

// ───────────────────────────────────────────────────────────────────────────
// Public ring abstraction
// ───────────────────────────────────────────────────────────────────────────

/// AF_PACKET v3 RX ring. One per worker.
pub struct AfPacketRing {
    fd: OwnedFd,
    map: *mut u8,
    map_len: usize,
    block_size: usize,
    block_count: usize,
    block_idx: usize,
}

// Each worker owns its ring; not shared across threads.
unsafe impl Send for AfPacketRing {}

impl AfPacketRing {
    /// Open + bind + setup ring on `iface`. Multiple workers should use the same
    /// `fanout_id` to share kernel-side load-balancing.
    pub fn open(
        iface: &str,
        block_size: usize,
        block_count: usize,
        frame_size: usize,
        block_timeout_ms: u32,
        fanout_id: u16,
    ) -> Result<Self> {
        // ─── 1. socket(PF_PACKET, SOCK_RAW | NONBLOCK | CLOEXEC, htons(ETH_P_ALL))
        // SAFETY: socket() is a safe syscall returning -1 or a valid fd.
        let raw = unsafe {
            libc::socket(
                libc::AF_PACKET,
                libc::SOCK_RAW | libc::SOCK_CLOEXEC | libc::SOCK_NONBLOCK,
                (ETH_P_ALL as u16).to_be() as libc::c_int,
            )
        };
        if raw < 0 {
            return Err(Error::Io(std::io::Error::last_os_error()));
        }
        // SAFETY: raw is a valid fd we just created and now own.
        let fd = unsafe { OwnedFd::from_raw_fd(raw) };

        // ─── 2. PACKET_VERSION = TPACKET_V3
        let ver: libc::c_int = TPACKET_V3;
        setsockopt(fd.as_raw_fd(), PACKET_VERSION, &ver, "PACKET_VERSION")?;

        // ─── 3. PACKET_RX_RING
        let req = TpacketReq3 {
            tp_block_size: block_size as u32,
            tp_block_nr: block_count as u32,
            tp_frame_size: frame_size as u32,
            tp_frame_nr: ((block_size * block_count) / frame_size) as u32,
            tp_retire_blk_tov: block_timeout_ms,
            tp_sizeof_priv: 0,
            tp_feature_req_word: 0,
        };
        setsockopt(fd.as_raw_fd(), PACKET_RX_RING, &req, "PACKET_RX_RING")?;

        // ─── 4. mmap the ring
        let map_len = block_size * block_count;
        // SAFETY: mmap with valid fd, len > 0, and standard flags.
        let map = unsafe {
            libc::mmap(
                std::ptr::null_mut(),
                map_len,
                libc::PROT_READ | libc::PROT_WRITE,
                libc::MAP_SHARED,
                fd.as_raw_fd(),
                0,
            )
        };
        if map == libc::MAP_FAILED {
            return Err(Error::Io(std::io::Error::last_os_error()));
        }

        // ─── 5. bind to interface
        let ifindex = iface_index(iface)?;
        // SAFETY: sockaddr_ll is plain old data; zero-initialization is valid.
        let mut sll: libc::sockaddr_ll = unsafe { mem::zeroed() };
        sll.sll_family = libc::AF_PACKET as u16;
        sll.sll_protocol = (ETH_P_ALL as u16).to_be();
        sll.sll_ifindex = ifindex;
        // SAFETY: bind() with valid fd and properly initialized sockaddr_ll.
        let r = unsafe {
            libc::bind(
                fd.as_raw_fd(),
                &sll as *const _ as *const libc::sockaddr,
                mem::size_of::<libc::sockaddr_ll>() as u32,
            )
        };
        if r < 0 {
            // mmap leak prevented by manual munmap before return
            unsafe { libc::munmap(map, map_len); }
            return Err(Error::Io(std::io::Error::last_os_error()));
        }

        // ─── 6. PACKET_FANOUT (must be AFTER bind)
        let mode = PACKET_FANOUT_CPU
            | PACKET_FANOUT_FLAG_DEFRAG
            | PACKET_FANOUT_FLAG_ROLLOVER;
        let fanout_arg: u32 = (fanout_id as u32) | (mode << 16);
        setsockopt(fd.as_raw_fd(), PACKET_FANOUT, &fanout_arg, "PACKET_FANOUT")?;

        Ok(AfPacketRing {
            fd,
            map: map as *mut u8,
            map_len,
            block_size,
            block_count,
            block_idx: 0,
        })
    }

    /// Wait until kernel has at least one user-owned block, or until timeout.
    /// Returns `Ok(true)` if at least one block is likely ready.
    pub fn poll(&self, timeout_ms: i32) -> Result<bool> {
        let mut pfd = libc::pollfd {
            fd: self.fd.as_raw_fd(),
            events: libc::POLLIN | libc::POLLERR,
            revents: 0,
        };
        // SAFETY: pfd is properly initialized.
        let r = unsafe { libc::poll(&mut pfd, 1, timeout_ms) };
        if r < 0 {
            let e = std::io::Error::last_os_error();
            if matches!(e.raw_os_error(), Some(libc::EINTR)) {
                return Ok(false);
            }
            return Err(Error::Io(e));
        }
        // Only signal "data ready" on POLLIN. POLLERR alone (e.g. drops on
        // PACKET_LOSING) shouldn't cause busy-spin via the worker loop.
        Ok(r > 0 && (pfd.revents & libc::POLLIN) != 0)
    }

    /// DEBUG: return block_status of every block. Used to diagnose stalls.
    pub fn debug_block_statuses(&self) -> Vec<u32> {
        let mut v = Vec::with_capacity(self.block_count);
        for i in 0..self.block_count {
            // SAFETY: i < block_count, layout matches mmap, status is at +8.
            let ptr = unsafe { self.map.add(i * self.block_size + BLOCK_STATUS_OFFSET) };
            let s = unsafe { (*(ptr as *const AtomicU32)).load(Ordering::Acquire) };
            v.push(s);
        }
        v
    }

    /// Read kernel-reported drop counter for this socket since last call.
    pub fn read_stats(&self) -> Result<PacketStatsV3> {
        let mut stats = PacketStatsV3::default();
        let mut len = mem::size_of::<PacketStatsV3>() as libc::socklen_t;
        // SAFETY: getsockopt with matching buffer size.
        let r = unsafe {
            libc::getsockopt(
                self.fd.as_raw_fd(),
                libc::SOL_PACKET,
                PACKET_STATISTICS,
                &mut stats as *mut _ as *mut libc::c_void,
                &mut len,
            )
        };
        if r < 0 {
            return Err(Error::Io(std::io::Error::last_os_error()));
        }
        Ok(stats)
    }

    /// Try to acquire the next user-owned block. Returns `None` if the
    /// current block at `block_idx` is still kernel-owned.
    ///
    /// Caller must `drop` the returned `Block` to release it back to kernel
    /// and advance the cursor.
    pub fn next_block(&mut self) -> Option<Block<'_>> {
        // SAFETY: block_idx < block_count, block_size matches mmap layout.
        let block_ptr = unsafe { self.map.add(self.block_idx * self.block_size) };

        // Atomic load of block_status at offset 8 inside tpacket_block_desc.
        // SAFETY: block_ptr + 8 is within the kernel-allocated block header.
        let status_ptr = unsafe { block_ptr.add(BLOCK_STATUS_OFFSET) };
        let status = unsafe {
            (*(status_ptr as *const AtomicU32)).load(Ordering::Acquire)
        };
        if status & TP_STATUS_USER == 0 {
            return None;
        }

        // SAFETY: kernel marked block USER → entire block header is initialized.
        let hdr = block_ptr as *const TpacketBdHeader;
        let (num, offset) = unsafe {
            (
                std::ptr::read_unaligned(&(*hdr).num_pkts),
                std::ptr::read_unaligned(&(*hdr).offset_to_first_pkt) as usize,
            )
        };

        // Capture block_idx pointer + block_count for Drop side-effect.
        let block_idx_ptr: *mut usize = &mut self.block_idx;
        let block_count = self.block_count;

        Some(Block {
            block_ptr,
            num,
            offset,
            block_idx_ptr,
            block_count,
            _marker: std::marker::PhantomData,
        })
    }

    /// Acquire the next user-owned block without RAII release. The caller is
    /// responsible for calling `release_current_block()` when done reading.
    ///
    /// Returns `(block_ptr, num_pkts, offset_to_first_pkt)` or `None`.
    ///
    /// This is the safe API for code that stores raw frame pointers and must
    /// keep the block kernel-locked until all frames are consumed.
    pub fn next_block_no_release(&mut self) -> Option<(*mut u8, u32, usize)> {
        let block_ptr = unsafe { self.map.add(self.block_idx * self.block_size) };
        let status_ptr = unsafe { block_ptr.add(BLOCK_STATUS_OFFSET) };
        let status = unsafe {
            (*(status_ptr as *const AtomicU32)).load(Ordering::Acquire)
        };
        if status & TP_STATUS_USER == 0 {
            return None;
        }
        let hdr = block_ptr as *const TpacketBdHeader;
        let (num, offset) = unsafe {
            (
                std::ptr::read_unaligned(&(*hdr).num_pkts),
                std::ptr::read_unaligned(&(*hdr).offset_to_first_pkt) as usize,
            )
        };
        Some((block_ptr, num, offset))
    }

    /// Release the current block back to the kernel and advance the cursor.
    ///
    /// Must be called exactly once per successful `next_block_no_release()`
    /// call, after all frame data has been fully consumed.
    pub fn release_current_block(&mut self) {
        let block_ptr = unsafe { self.map.add(self.block_idx * self.block_size) };
        unsafe {
            let status_ptr = block_ptr.add(BLOCK_STATUS_OFFSET);
            (*(status_ptr as *const AtomicU32))
                .store(TP_STATUS_KERNEL, Ordering::Release);
        }
        self.block_idx = (self.block_idx + 1) % self.block_count;
    }
}

impl Drop for AfPacketRing {
    fn drop(&mut self) {
        // SAFETY: we own the mapping.
        unsafe { libc::munmap(self.map as *mut _, self.map_len); }
        // OwnedFd closes on drop.
    }
}

// ───────────────────────────────────────────────────────────────────────────
// Block (user-owned slice of mmap ring, RAII)
// ───────────────────────────────────────────────────────────────────────────

/// One user-owned block. Frames inside are accessible via `iter()`.
/// On drop, marks block kernel-owned again and advances the ring cursor.
pub struct Block<'a> {
    block_ptr: *mut u8,
    num: u32,
    offset: usize,
    block_idx_ptr: *mut usize,
    block_count: usize,
    _marker: std::marker::PhantomData<&'a mut AfPacketRing>,
}

impl<'a> Block<'a> {
    pub fn iter(&self) -> FrameIter<'_> {
        // SAFETY: offset is within block, block is user-owned.
        let cursor = unsafe { self.block_ptr.add(self.offset) };
        FrameIter {
            cursor,
            remaining: self.num,
            _marker: std::marker::PhantomData,
        }
    }
}

impl<'a> Drop for Block<'a> {
    fn drop(&mut self) {
        // Release to kernel: write 0 to block_status at offset 8.
        // SAFETY: block_ptr + 8 is the block_status u32 in tpacket_hdr_v1.
        unsafe {
            let status_ptr = self.block_ptr.add(BLOCK_STATUS_OFFSET);
            (*(status_ptr as *const AtomicU32))
                .store(TP_STATUS_KERNEL, Ordering::Release);
        }
        // Advance ring cursor.
        // SAFETY: block_idx_ptr came from &mut self.ring.block_idx; ring is
        // borrowed mutably through the lifetime 'a so no aliasing.
        unsafe {
            let cur = *self.block_idx_ptr;
            *self.block_idx_ptr = (cur + 1) % self.block_count;
        }
    }
}

// ───────────────────────────────────────────────────────────────────────────
// Frame iterator
// ───────────────────────────────────────────────────────────────────────────

/// Create a frame iterator from a raw block pointer + metadata.
/// Used by `AfPacketSource` with manual block lifecycle management.
///
/// # Safety
/// `block_ptr` must point to a valid user-owned TPACKET_V3 block, and remain
/// valid (not released to kernel) for the lifetime `'a` of the returned iterator.
pub unsafe fn iter_block_frames(block_ptr: *const u8, num_pkts: u32, offset: usize) -> FrameIter<'static> {
    let cursor = unsafe { block_ptr.add(offset) };
    FrameIter {
        cursor,
        remaining: num_pkts,
        _marker: std::marker::PhantomData,
    }
}

pub struct FrameIter<'a> {
    cursor: *const u8,
    remaining: u32,
    _marker: std::marker::PhantomData<&'a [u8]>,
}

/// One frame inside a block. `data` slice points into mmap memory, so its
/// lifetime is tied to the parent Block.
pub struct Frame<'a> {
    pub ts_sec: u32,
    pub ts_nsec: u32,
    pub orig_len: u32,
    pub data: &'a [u8],
}

impl<'a> Iterator for FrameIter<'a> {
    type Item = Frame<'a>;

    fn next(&mut self) -> Option<Frame<'a>> {
        if self.remaining == 0 {
            return None;
        }

        // SAFETY: cursor points to a valid Tpacket3Hdr inside a user-owned block.
        let (next_off, ts_sec, ts_nsec, snaplen, orig_len, mac_off) = unsafe {
            let h = self.cursor as *const Tpacket3Hdr;
            (
                std::ptr::read_unaligned(&(*h).tp_next_offset) as usize,
                std::ptr::read_unaligned(&(*h).tp_sec),
                std::ptr::read_unaligned(&(*h).tp_nsec),
                std::ptr::read_unaligned(&(*h).tp_snaplen) as usize,
                std::ptr::read_unaligned(&(*h).tp_len),
                std::ptr::read_unaligned(&(*h).tp_mac) as usize,
            )
        };

        // SAFETY: snaplen ≤ kernel-enforced frame_size; mac offset within frame.
        let data = unsafe {
            std::slice::from_raw_parts(self.cursor.add(mac_off), snaplen)
        };

        let frame = Frame {
            ts_sec,
            ts_nsec,
            orig_len,
            data,
        };

        self.remaining -= 1;
        if self.remaining > 0 && next_off > 0 {
            // SAFETY: next_off is kernel-provided offset to next frame.
            self.cursor = unsafe { self.cursor.add(next_off) };
        }
        Some(frame)
    }
}

// ───────────────────────────────────────────────────────────────────────────
// Helpers
// ───────────────────────────────────────────────────────────────────────────

fn iface_index(iface: &str) -> Result<libc::c_int> {
    let c = CString::new(iface)
        .map_err(|_| Error::IfaceNotFound(iface.into()))?;
    // SAFETY: if_nametoindex takes a valid C string.
    let idx = unsafe { libc::if_nametoindex(c.as_ptr()) };
    if idx == 0 {
        return Err(Error::IfaceNotFound(iface.into()));
    }
    Ok(idx as libc::c_int)
}

fn setsockopt<T>(
    fd: RawFd,
    name: libc::c_int,
    val: &T,
    what: &'static str,
) -> Result<()> {
    // SAFETY: val is a valid reference; size_of::<T>() matches its layout.
    let r = unsafe {
        libc::setsockopt(
            fd,
            libc::SOL_PACKET,
            name,
            val as *const _ as *const libc::c_void,
            mem::size_of::<T>() as libc::socklen_t,
        )
    };
    if r < 0 {
        return Err(Error::SetSockOpt {
            what,
            source: std::io::Error::last_os_error(),
        });
    }
    Ok(())
}
