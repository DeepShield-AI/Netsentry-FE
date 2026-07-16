//! AF_XDP (XSK) zero-copy packet capture.
//!
//! Implements `PacketSource` using AF_XDP sockets with UMEM for true
//! zero-copy packet reception. Each worker creates one XSK bound to a
//! specific NIC RX queue, pinned to a CPU core.
//!
//! Architecture:
//! - UMEM: shared memory region between kernel and userspace, divided into
//!   fixed-size frames. Kernel DMA writes directly into UMEM frames.
//! - RX ring: kernel → userspace descriptor ring (kernel fills, user drains)
//! - FILL ring: userspace → kernel descriptor ring (user provides free frames)
//! - We use `XDP_USE_NEED_WAKEUP` + poll() for efficient blocking
//!
//! Fallback: if the NIC driver doesn't support XDP_REDIRECT or zero-copy
//! mode, we fall back to `XDP_ZEROCOPY` → `XDP_COPY` mode (still works,
//! just not zero-copy). If AF_XDP is entirely unavailable, the worker
//! should use AF_PACKET instead.
//!
//! References:
//! - https://docs.kernel.org/networking/af_xdp.html
//! - linux/samples/bpf/xdpsock_user.c
//! - Cilium's AF_XDP implementation

pub mod loader;

use std::ffi::CString;
use std::mem;
use std::os::fd::{AsRawFd, FromRawFd, OwnedFd, RawFd};
use std::sync::atomic::{AtomicU32, Ordering};

use crate::error::{Error, Result};
use crate::source::{PacketSource, RxFrame, SourceStats};

// ─── AF_XDP / XDP constants (not in libc crate) ─────────────────────────

const AF_XDP: libc::c_int = 44;

// Socket options for AF_XDP
const SOL_XDP: libc::c_int = 283;

// Ring types
const XDP_RX_RING: libc::c_int = 2;
const XDP_UMEM_REG: libc::c_int = 4;
const XDP_UMEM_FILL_RING: libc::c_int = 5;
const XDP_UMEM_COMPLETION_RING: libc::c_int = 6;

// Bind flags
const XDP_USE_NEED_WAKEUP: u32 = 1 << 3;
const XDP_ZEROCOPY: u32 = 1 << 1;
const XDP_COPY: u32 = 1 << 0;

// UMEM descriptor: just an offset into the UMEM region (u64).
// RX descriptor: struct xdp_desc { u64 addr; u32 len; u32 options; }
const XDP_DESC_SIZE: usize = 16;

/// Configuration for AF_XDP socket UMEM and ring sizes.
///
/// These parameters control the memory available for zero-copy packet
/// reception. Larger values reduce packet drops at the expense of memory.
#[derive(Debug, Clone)]
pub struct XdpConfig {
    /// UMEM chunk (frame) size in bytes. Must be a power of 2.
    /// 4096 recommended for page-aligned DMA with zero-copy drivers.
    pub frame_size: usize,
    /// Total number of UMEM frames. Must be >= ring_size.
    /// More frames = deeper buffer for burst absorption.
    pub frame_count: usize,
    /// Fill ring and RX ring size (number of descriptors). Must be power of 2.
    /// Should match or exceed the NIC hardware RX ring size (typically 8192).
    pub ring_size: usize,
}

impl Default for XdpConfig {
    fn default() -> Self {
        Self {
            frame_size: 4096,
            frame_count: 4096,
            ring_size: 2048,
        }
    }
}

/// AF_XDP socket with UMEM and RX/FILL rings.
pub struct XdpSocket {
    fd: OwnedFd,
    iface: String,
    queue_id: u32,

    // UMEM region
    umem: *mut u8,
    umem_len: usize,
    frame_size: usize,
    #[allow(dead_code)]
    frame_count: usize,

    // Free frame stack (LIFO) — frames returned to FILL ring
    free_frames: Vec<u64>,
    fill_prod: *mut AtomicU32,
    fill_cons: *const AtomicU32,
    fill_mask: u32,
    fill_descs: *mut u64,

    // RX ring
    rx_prod: *const AtomicU32,
    rx_cons: *mut AtomicU32,
    rx_mask: u32,
    rx_descs: *mut XdpDesc,

    // Cached frame for the current RxFrame borrow
    current_frame_idx: Option<u32>,
}

unsafe impl Send for XdpSocket {}

/// XDP RX descriptor (struct xdp_desc from kernel UAPI).
#[repr(C)]
#[derive(Clone, Copy)]
struct XdpDesc {
    addr: u64,
    len: u32,
    options: u32,
}

/// Ring offsets as returned by getsockopt(XDP_MMAP_OFFSETS).
/// Kernel 5.4+: struct xdp_ring_offset { __u64 producer, consumer, desc, flags; }
#[repr(C)]
#[derive(Default, Clone, Copy)]
struct RingOffset {
    producer: u64,
    consumer: u64,
    desc: u64,
    flags: u64,
}

/// struct xdp_mmap_offsets { xdp_ring_offset rx, tx, fr, cr; }
#[repr(C)]
#[derive(Default, Clone, Copy)]
struct MmapOffsets {
    rx: RingOffset,
    tx: RingOffset,
    fr: RingOffset, // fill ring
    cr: RingOffset, // completion ring
}

impl XdpSocket {
    /// Create an AF_XDP socket bound to `iface` on RX queue `queue_id`.
    ///
    /// If `zero_copy` is true, requests XDP_ZEROCOPY; otherwise uses
    /// XDP_COPY (fallback for drivers without zero-copy support).
    pub fn open(iface: &str, queue_id: u32, zero_copy: bool, umem: &XdpConfig) -> Result<Self> {
        let frame_size = umem.frame_size;
        let frame_count = umem.frame_count;
        let ring_size = umem.ring_size;

        // ─── 1. Create AF_XDP socket ────────────────────────────────────
        let raw = unsafe {
            libc::socket(AF_XDP, libc::SOCK_RAW | libc::SOCK_CLOEXEC, 0)
        };
        if raw < 0 {
            return Err(Error::Io(std::io::Error::last_os_error()));
        }
        let fd = unsafe { OwnedFd::from_raw_fd(raw) };

        // ─── 2. Allocate UMEM region ────────────────────────────────────
        let umem_len = frame_size * frame_count;
        // Use mmap for page-aligned, huge-page-friendly allocation.
        let umem = unsafe {
            libc::mmap(
                std::ptr::null_mut(),
                umem_len,
                libc::PROT_READ | libc::PROT_WRITE,
                libc::MAP_PRIVATE | libc::MAP_ANONYMOUS | libc::MAP_POPULATE,
                -1,
                0,
            )
        };
        if umem == libc::MAP_FAILED {
            return Err(Error::Io(std::io::Error::last_os_error()));
        }

        // ─── 3. Register UMEM with the socket ───────────────────────────
        // struct xdp_umem_reg {
        //     __u64 addr;      // start of UMEM region
        //     __u64 len;       // length of UMEM region
        //     __u32 chunk_size; // frame size
        //     __u32 headroom;   // headroom per frame (0 for us)
        //     __u32 flags;      // 0
        // }
        #[repr(C)]
        #[derive(Default)]
        struct UmemReg {
            addr: u64,
            len: u64,
            chunk_size: u32,
            headroom: u32,
            flags: u32,
        }

        let umem_reg = UmemReg {
            addr: umem as u64,
            len: umem_len as u64,
            chunk_size: frame_size as u32,
            headroom: 0,
            flags: 0,
        };

        xdp_setsockopt(
            fd.as_raw_fd(),
            XDP_UMEM_REG,
            &umem_reg,
            "XDP_UMEM_REG",
        )?;

        // ─── 4. Set ring sizes (must be set before getsockopt/mmap) ───────
        let ring_sz = ring_size as u32;
        xdp_setsockopt(fd.as_raw_fd(), XDP_UMEM_FILL_RING, &ring_sz, "XDP_UMEM_FILL_RING")?;
        xdp_setsockopt(fd.as_raw_fd(), XDP_UMEM_COMPLETION_RING, &ring_sz, "XDP_UMEM_COMPLETION_RING")?;
        xdp_setsockopt(fd.as_raw_fd(), XDP_RX_RING, &ring_sz, "XDP_RX_RING")?;
        xdp_setsockopt(fd.as_raw_fd(), 3, &ring_sz, "XDP_TX_RING")?; // XDP_TX_RING = 3

        // ─── 5. Get mmap offsets for all rings ──────────────────────────
        let mut offsets = MmapOffsets::default();
        let mut opt_len = mem::size_of::<MmapOffsets>() as libc::socklen_t;
        // XDP_MMAP_OFFSETS = 1 on kernel 5.4+
        let r = unsafe {
            libc::getsockopt(
                fd.as_raw_fd(),
                SOL_XDP,
                1, // XDP_MMAP_OFFSETS
                &mut offsets as *mut _ as *mut libc::c_void,
                &mut opt_len,
            )
        };
        if r < 0 {
            let e = std::io::Error::last_os_error();
            unsafe { libc::munmap(umem, umem_len); }
            return Err(Error::Io(e));
        }

        // ─── 6. mmap the FILL ring ──────────────────────────────────────
        // Kernel: XDP_UMEM_PGOFF_FILL_RING = 0x100000000
        const XDP_UMEM_PGOFF_FILL_RING: i64 = 0x1_0000_0000;
        let fill_map_len = (offsets.fr.desc as usize) + ring_size * 8; // u64 descs
        let fill_map = unsafe {
            libc::mmap(
                std::ptr::null_mut(),
                fill_map_len,
                libc::PROT_READ | libc::PROT_WRITE,
                libc::MAP_SHARED | libc::MAP_POPULATE,
                fd.as_raw_fd(),
                XDP_UMEM_PGOFF_FILL_RING,
            )
        };
        if fill_map == libc::MAP_FAILED {
            let e = std::io::Error::last_os_error();
            unsafe { libc::munmap(umem, umem_len); }
            return Err(Error::Io(e));
        }

        let fill_base = fill_map as *mut u8;
        let fill_prod = unsafe { fill_base.add(offsets.fr.producer as usize) as *mut AtomicU32 };
        let fill_cons = unsafe { fill_base.add(offsets.fr.consumer as usize) as *const AtomicU32 };
        let fill_desc_off = offsets.fr.desc as usize;
        let fill_descs = unsafe { fill_base.add(fill_desc_off) as *mut u64 };

        // ─── 7. mmap the RX ring ────────────────────────────────────────
        // Kernel: XDP_PGOFF_RX_RING = 0
        const XDP_PGOFF_RX_RING: i64 = 0;
        let rx_map_len = (offsets.rx.desc as usize) + ring_size * XDP_DESC_SIZE;
        let rx_map = unsafe {
            libc::mmap(
                std::ptr::null_mut(),
                rx_map_len,
                libc::PROT_READ | libc::PROT_WRITE,
                libc::MAP_SHARED | libc::MAP_POPULATE,
                fd.as_raw_fd(),
                XDP_PGOFF_RX_RING,
            )
        };
        if rx_map == libc::MAP_FAILED {
            let e = std::io::Error::last_os_error();
            unsafe {
                libc::munmap(fill_map, fill_map_len);
                libc::munmap(umem, umem_len);
            }
            return Err(Error::Io(e));
        }

        let rx_base = rx_map as *mut u8;
        let rx_prod = unsafe { rx_base.add(offsets.rx.producer as usize) as *const AtomicU32 };
        let rx_cons = unsafe { rx_base.add(offsets.rx.consumer as usize) as *mut AtomicU32 };
        let rx_desc_off = offsets.rx.desc as usize;
        let rx_descs = unsafe { rx_base.add(rx_desc_off) as *mut XdpDesc };

        // ─── 8. Populate FILL ring with all free frames ─────────────────
        let mut free_frames: Vec<u64> = Vec::with_capacity(frame_count);
        let fill_mask = (ring_size - 1) as u32;

        // Fill the FILL ring with available frame offsets.
        let prod_init = unsafe { (*fill_prod).load(Ordering::Relaxed) };
        for i in 0..frame_count.min(ring_size) {
            let idx = (prod_init as usize + i) & (ring_size - 1);
            let addr = (i * frame_size) as u64;
            unsafe {
                std::ptr::write_unaligned(fill_descs.add(idx), addr);
            }
            free_frames.push(((i + ring_size) % frame_count * frame_size) as u64);
        }
        unsafe {
            (*fill_prod).store((prod_init + frame_count.min(ring_size) as u32) & 0xFFFFFFFF, Ordering::Release);
        }

        // ─── 9. Bind socket to interface + queue ────────────────────────
        // struct sockaddr_xdp {
        //     __u16 sxdp_family;    // AF_XDP
        //     __u16 sxdp_flags;     // bind flags
        //     __u32 sxdp_ifindex;   // interface index
        //     __u32 sxdp_queue_id;  // RX queue index
        //     __u32 sxdp_shared_umem_fd; // 0 for no shared UMEM
        // }
        #[repr(C)]
        #[derive(Default)]
        struct SockaddrXdp {
            sxdp_family: u16,
            sxdp_flags: u16,
            sxdp_ifindex: u32,
            sxdp_queue_id: u32,
            sxdp_shared_umem_fd: u32,
        }

        let ifindex = iface_index(iface)?;

        // Try zero-copy first, fall back to copy mode if driver doesn't support it.
        let (_bind_flags, actual_zc) = {
            let try_flags = XDP_USE_NEED_WAKEUP | if zero_copy { XDP_ZEROCOPY } else { XDP_COPY };
            let mut addr = SockaddrXdp {
                sxdp_family: AF_XDP as u16,
                sxdp_flags: try_flags as u16,
                sxdp_ifindex: ifindex as u32,
                sxdp_queue_id: queue_id,
                sxdp_shared_umem_fd: 0,
            };

            let r = unsafe {
                libc::bind(
                    fd.as_raw_fd(),
                    &addr as *const _ as *const libc::sockaddr,
                    mem::size_of::<SockaddrXdp>() as libc::socklen_t,
                )
            };
            if r == 0 {
                (try_flags, zero_copy)
            } else if zero_copy {
                // Zero-copy failed — retry with XDP_COPY.
                tracing::debug!(
                    iface = iface,
                    queue_id = queue_id,
                    "XDP_ZEROCOPY bind failed, retrying with XDP_COPY"
                );
                let copy_flags = XDP_USE_NEED_WAKEUP | XDP_COPY;
                addr.sxdp_flags = copy_flags as u16;
                let r2 = unsafe {
                    libc::bind(
                        fd.as_raw_fd(),
                        &addr as *const _ as *const libc::sockaddr,
                        mem::size_of::<SockaddrXdp>() as libc::socklen_t,
                    )
                };
                if r2 < 0 {
                    let e = std::io::Error::last_os_error();
                    unsafe {
                        libc::munmap(rx_map, rx_map_len);
                        libc::munmap(fill_map, fill_map_len);
                        libc::munmap(umem, umem_len);
                    }
                    return Err(Error::Io(e));
                }
                (copy_flags, false)
            } else {
                let e = std::io::Error::last_os_error();
                unsafe {
                    libc::munmap(rx_map, rx_map_len);
                    libc::munmap(fill_map, fill_map_len);
                    libc::munmap(umem, umem_len);
                }
                return Err(Error::Io(e));
            }
        };

        let rx_mask = (ring_size - 1) as u32;

        tracing::info!(
            iface = iface,
            queue_id = queue_id,
            zero_copy = actual_zc,
            frame_size = frame_size,
            frame_count = frame_count,
            ring_size = ring_size,
            "AF_XDP socket opened",
        );

        Ok(XdpSocket {
            fd,
            iface: iface.to_string(),
            queue_id,
            umem: umem as *mut u8,
            umem_len,
            frame_size,
            frame_count,
            free_frames,
            fill_prod,
            fill_cons,
            fill_mask,
            fill_descs,
            rx_prod,
            rx_cons,
            rx_mask,
            rx_descs,
            current_frame_idx: None,
        })
    }

    /// Check if AF_XDP is available on this system by trying to create
    /// a socket. Returns the socket or an error.
    pub fn is_available() -> bool {
        let raw = unsafe { libc::socket(AF_XDP, libc::SOCK_RAW, 0) };
        if raw < 0 {
            return false;
        }
        unsafe { libc::close(raw); }
        true
    }

    /// Return the interface name.
    pub fn iface(&self) -> &str { &self.iface }

    /// Return the queue ID.
    pub fn queue_id(&self) -> u32 { self.queue_id }

    /// Return the raw socket fd (needed for XSKMAP registration).
    pub fn raw_fd(&self) -> RawFd { self.fd.as_raw_fd() }

    /// Recycle a frame back to the FILL ring so the kernel can reuse it.
    fn recycle_frame(&mut self, addr: u64) {
        self.free_frames.push(addr);
    }

    /// Batch-refill the FILL ring from the free_frames stack.
    ///
    /// Instead of recycling one frame at a time (with one atomic Release
    /// store each), we batch all available free frames into the FILL ring
    /// with a single Release store. This significantly reduces overhead
    /// under high PPS and keeps the FILL ring saturated so the kernel
    /// always has frames to DMA into — fewer rx_xdp_drop events.
    fn refill_fill_ring(&mut self) {
        if self.free_frames.is_empty() {
            return;
        }
        let prod = unsafe { (*self.fill_prod).load(Ordering::Relaxed) };
        let cons = unsafe { (*self.fill_cons).load(Ordering::Acquire) };
        let ring_size = self.fill_mask + 1;
        let used = prod.wrapping_sub(cons);
        let available = (ring_size - used) as usize;
        if available == 0 {
            return;
        }
        let n = available.min(self.free_frames.len());
        let start = self.free_frames.len() - n;
        for i in 0..n {
            let addr = self.free_frames[start + i];
            let idx = ((prod.wrapping_add(i as u32)) & self.fill_mask) as usize;
            unsafe {
                std::ptr::write_unaligned(self.fill_descs.add(idx), addr);
            }
        }
        self.free_frames.truncate(start);
        unsafe {
            (*self.fill_prod).store(prod.wrapping_add(n as u32), Ordering::Release);
        }
    }

    /// Need wakeup check for FILL ring (XDP_USE_NEED_WAKEUP).
    #[allow(dead_code)]
    fn fill_needs_wakeup(&self) -> bool {
        // Check XDP_RING_NEED_WAKEUP via getsockopt — simplified: always
        // return false since we use poll() which handles wakeup.
        false
    }
}

impl PacketSource for XdpSocket {
    fn poll(&mut self, timeout_ms: i32) -> Result<bool> {
        self.refill_fill_ring();
        let mut pfd = libc::pollfd {
            fd: self.fd.as_raw_fd(),
            events: libc::POLLIN,
            revents: 0,
        };
        let r = unsafe { libc::poll(&mut pfd, 1, timeout_ms) };
        if r < 0 {
            let e = std::io::Error::last_os_error();
            if matches!(e.raw_os_error(), Some(libc::EINTR)) {
                return Ok(false);
            }
            return Err(Error::Io(e));
        }
        Ok(r > 0 && (pfd.revents & libc::POLLIN) != 0)
    }

    fn next_frame(&mut self) -> Option<RxFrame<'_>> {
        // Recycle previous frame if any.
        if let Some(idx) = self.current_frame_idx.take() {
            let addr = (idx as usize * self.frame_size) as u64;
            self.recycle_frame(addr);
        }
        // Periodically batch-refill fill ring during drain to keep it
        // saturated. Threshold of 32 amortises the atomic store cost.
        if self.free_frames.len() >= 32 {
            self.refill_fill_ring();
        }

        let cons = unsafe { (*self.rx_cons).load(Ordering::Acquire) };
        let prod = unsafe { (*self.rx_prod).load(Ordering::Acquire) };

        if cons == prod {
            return None; // RX ring empty
        }

        let idx = (cons & self.rx_mask) as usize;
        let desc = unsafe { std::ptr::read_unaligned(self.rx_descs.add(idx)) };

        // Advance consumer.
        unsafe {
            (*self.rx_cons).store(cons.wrapping_add(1), Ordering::Release);
        }

        // desc.addr is offset into UMEM; desc.len is packet length.
        let frame_idx = (desc.addr / self.frame_size as u64) as u32;
        let data_ptr = unsafe { self.umem.add(desc.addr as usize) };
        let data = unsafe { std::slice::from_raw_parts(data_ptr, desc.len as usize) };

        // Timestamp: use current time (AF_XDP doesn't provide per-packet
        // timestamps from the kernel in all versions; a future enhancement
        // can use SO_TIMESTAMPNS or hardware timestamps).
        let ts_ns = std::time::SystemTime::now()
            .duration_since(std::time::SystemTime::UNIX_EPOCH)
            .map(|d| d.as_nanos() as u64)
            .unwrap_or(0);

        self.current_frame_idx = Some(frame_idx);

        Some(RxFrame {
            ts_ns,
            orig_len: desc.len,
            data,
        })
    }

    fn read_stats(&self) -> Result<SourceStats> {
        // AF_XDP statistics via getsockopt(SOL_XDP, XDP_STATISTICS).
        // struct xdp_statistics {
        //     __u64 rx_dropped;
        //     __u64 rx_invalid_descs;
        //     __u64 tx_invalid_descs;
        //     __u64 rx_ring_full;
        //     __u64 rx_fill_ring_empty_descs;
        //     __u64 tx_ring_empty_descs;
        // }
        #[repr(C)]
        #[derive(Default, Debug, Clone, Copy)]
        struct XdpStatistics {
            rx_dropped: u64,
            rx_invalid_descs: u64,
            tx_invalid_descs: u64,
            rx_ring_full: u64,
            rx_fill_ring_empty_descs: u64,
            tx_ring_empty_descs: u64,
        }

        let mut stats = XdpStatistics::default();
        let mut len = mem::size_of::<XdpStatistics>() as libc::socklen_t;
        let r = unsafe {
            libc::getsockopt(
                self.fd.as_raw_fd(),
                SOL_XDP,
                7, // XDP_STATISTICS = 7
                &mut stats as *mut _ as *mut libc::c_void,
                &mut len,
            )
        };
        if r < 0 {
            // Statistics not available — return zeros.
            return Ok(SourceStats::default());
        }
        Ok(SourceStats {
            packets: 0, // AF_XDP doesn't report total packets; tracked by caller
            drops: stats.rx_dropped,
        })
    }
}

impl Drop for XdpSocket {
    fn drop(&mut self) {
        // Recycle any held frame.
        if let Some(idx) = self.current_frame_idx.take() {
            let _ = idx; // UMEM will be unmapped anyway
        }
        unsafe {
            // Unmap rings and UMEM. The OwnedFd will close the socket.
            // We don't track ring mmap pointers separately for unmap
            // because they're derived from the fd which is about to close.
            // The kernel cleans up mappings when the fd is closed.
            libc::munmap(self.umem as *mut _, self.umem_len);
        }
    }
}

// ─── Helpers ─────────────────────────────────────────────────────────────

fn iface_index(iface: &str) -> Result<libc::c_int> {
    let c = CString::new(iface)
        .map_err(|_| Error::IfaceNotFound(iface.into()))?;
    let idx = unsafe { libc::if_nametoindex(c.as_ptr()) };
    if idx == 0 {
        return Err(Error::IfaceNotFound(iface.into()));
    }
    Ok(idx as libc::c_int)
}

fn xdp_setsockopt<T>(
    fd: RawFd,
    name: libc::c_int,
    val: &T,
    what: &'static str,
) -> Result<()> {
    let r = unsafe {
        libc::setsockopt(
            fd,
            SOL_XDP,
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
