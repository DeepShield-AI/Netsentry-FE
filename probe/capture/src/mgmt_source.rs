//! Management traffic capture source (AF_PACKET + cBPF filter).
//!
//! When AF_XDP is the primary capture mode, the BPF redirect program sends
//! management traffic (ICMP, ICMPv6, whitelisted ports) to the kernel via
//! XDP_PASS. This module provides a secondary AF_PACKET source that captures
//! only that management traffic, allowing the full pipeline (nDPI, flow table,
//! IPC, TAP mirror, PCAP) to process it.
//!
//! The cBPF filter is constructed to match EXACTLY the traffic that the XDP
//! program passes: ICMP, ICMPv6, and TCP/UDP packets on whitelisted ports.

use std::os::fd::{AsRawFd, FromRawFd, OwnedFd};
use std::mem;
use std::time::{SystemTime, UNIX_EPOCH};

use crate::error::{Error, Result};
use crate::source::{PacketSource, RxFrame, SourceStats};

/// Maximum number of frames to buffer per poll cycle.
const MAX_FRAMES_PER_POLL: usize = 256;

/// Management traffic capture source.
pub struct MgmtSource {
    fd: OwnedFd,
    /// Receive buffer (reused across polls).
    buf: Vec<u8>,
    /// Buffered frames from current poll: (offset, len, ts_ns, orig_len).
    frames: Vec<(usize, usize, u64, u32)>,
    frame_idx: usize,
}

unsafe impl Send for MgmtSource {}

impl MgmtSource {
    /// Create a new management capture source with a cBPF filter for ICMP,
    /// ICMPv6, and TCP/UDP on the specified ports.
    pub fn open(iface: &str, pass_ports: &[u16]) -> Result<Self> {
        // Open AF_PACKET SOCK_RAW socket (ETH_P_ALL)
        let fd = unsafe {
            libc::socket(
                libc::AF_PACKET,
                libc::SOCK_RAW | libc::SOCK_NONBLOCK | libc::SOCK_CLOEXEC,
                (libc::ETH_P_ALL as u16).to_be() as i32,
            )
        };
        if fd < 0 {
            return Err(Error::Io(std::io::Error::last_os_error()));
        }
        let fd = unsafe { OwnedFd::from_raw_fd(fd) };

        // Bind to interface
        let ifindex = iface_to_index(iface)?;
        let mut addr: libc::sockaddr_ll = unsafe { mem::zeroed() };
        addr.sll_family = libc::AF_PACKET as u16;
        addr.sll_protocol = (libc::ETH_P_ALL as u16).to_be();
        addr.sll_ifindex = ifindex as i32;

        let r = unsafe {
            libc::bind(
                fd.as_raw_fd(),
                &addr as *const _ as *const libc::sockaddr,
                mem::size_of::<libc::sockaddr_ll>() as libc::socklen_t,
            )
        };
        if r < 0 {
            return Err(Error::Io(std::io::Error::last_os_error()));
        }

        // Set receive buffer to 4MB
        let rcvbuf: i32 = 4 * 1024 * 1024;
        unsafe {
            libc::setsockopt(
                fd.as_raw_fd(),
                libc::SOL_SOCKET,
                libc::SO_RCVBUF,
                &rcvbuf as *const _ as *const libc::c_void,
                mem::size_of::<i32>() as libc::socklen_t,
            );
        }

        // Attach cBPF filter for management traffic
        let filter = build_mgmt_cbpf(pass_ports);
        let prog = libc::sock_fprog {
            len: filter.len() as u16,
            filter: filter.as_ptr() as *mut libc::sock_filter,
        };
        let r = unsafe {
            libc::setsockopt(
                fd.as_raw_fd(),
                libc::SOL_SOCKET,
                libc::SO_ATTACH_FILTER,
                &prog as *const _ as *const libc::c_void,
                mem::size_of::<libc::sock_fprog>() as libc::socklen_t,
            )
        };
        if r < 0 {
            return Err(Error::Io(std::io::Error::last_os_error()));
        }

        tracing::info!(
            iface = iface,
            pass_ports = ?pass_ports,
            filter_insns = filter.len(),
            "management capture source opened (ICMP + ICMPv6 + whitelisted ports)"
        );

        Ok(Self {
            fd,
            buf: vec![0u8; 65536],
            frames: Vec::with_capacity(MAX_FRAMES_PER_POLL),
            frame_idx: 0,
        })
    }
}

impl PacketSource for MgmtSource {
    fn poll(&mut self, timeout_ms: i32) -> Result<bool> {
        // Return buffered frames if available
        if self.frame_idx < self.frames.len() {
            return Ok(true);
        }

        // Reset frame buffer
        self.frames.clear();
        self.frame_idx = 0;

        // Use poll syscall to wait for data
        let mut pfd = libc::pollfd {
            fd: self.fd.as_raw_fd(),
            events: libc::POLLIN,
            revents: 0,
        };
        let r = unsafe { libc::poll(&mut pfd, 1, timeout_ms) };
        if r <= 0 {
            return Ok(false);
        }

        // Read available frames (non-blocking) into buffer
        // We store each frame contiguously in self.buf at different offsets
        // For simplicity, we read one frame at a time (mgmt traffic is low-rate)
        let mut total_offset = 0usize;
        for _ in 0..MAX_FRAMES_PER_POLL {
            let remaining = self.buf.len() - total_offset;
            if remaining < 128 {
                break; // Not enough space for another frame
            }
            let n = unsafe {
                libc::recv(
                    self.fd.as_raw_fd(),
                    self.buf.as_mut_ptr().add(total_offset) as *mut libc::c_void,
                    remaining,
                    libc::MSG_DONTWAIT,
                )
            };
            if n <= 0 {
                break;
            }
            let ts_ns = SystemTime::now()
                .duration_since(UNIX_EPOCH)
                .map(|d| d.as_nanos() as u64)
                .unwrap_or(0);
            self.frames.push((total_offset, n as usize, ts_ns, n as u32));
            total_offset += n as usize;
        }

        Ok(!self.frames.is_empty())
    }

    fn next_frame(&mut self) -> Option<RxFrame<'_>> {
        if self.frame_idx >= self.frames.len() {
            return None;
        }
        let (offset, len, ts_ns, orig_len) = self.frames[self.frame_idx];
        self.frame_idx += 1;
        Some(RxFrame {
            ts_ns,
            orig_len,
            data: &self.buf[offset..offset + len],
        })
    }

    fn read_stats(&self) -> Result<SourceStats> {
        // No kernel stats for plain recv() socket
        Ok(SourceStats::default())
    }
}

// ─── cBPF filter construction ─────────────────────────────────────────────────

/// Build a classic BPF filter program that matches management traffic:
/// - IPv4 ICMP (proto 1)
/// - IPv6 ICMPv6 (next header 58)
/// - IPv4/IPv6 TCP/UDP with src or dst port in `pass_ports`
///
/// Filter logic:
///   ldh [12]                     ; ethertype
///   jeq #0x0800 jt ipv4_check   ; IPv4
///   jeq #0x86dd jt ipv6_check   ; IPv6
///   ret #0                       ; drop other
///
///   ipv4_check:
///     ldb [23]                   ; IP protocol
///     jeq #1 jt accept           ; ICMP → accept
///     jeq #6 jt ipv4_ports       ; TCP → port check
///     jeq #17 jt ipv4_ports      ; UDP → port check
///     ret #0                     ; other → drop
///
///   ipv4_ports:
///     ldh [20]                   ; IP flags+frag_offset
///     jset #0x1fff jt accept     ; fragment → accept (can't check ports)
///     ldxb 4*([14]&0xf)          ; IHL * 4
///     ldh [x+14]                 ; sport
///     jeq #port jt accept        ; for each port...
///     ldh [x+16]                 ; dport
///     jeq #port jt accept
///     ...
///     ret #0
///
///   ipv6_check:
///     ldb [20]                   ; next header
///     jeq #58 jt accept          ; ICMPv6 → accept
///     jeq #6 jt ipv6_ports       ; TCP
///     jeq #17 jt ipv6_ports      ; UDP
///     ret #0
///
///   ipv6_ports:
///     ldh [54]                   ; sport (14+40)
///     jeq #port jt accept
///     ldh [56]                   ; dport
///     jeq #port jt accept
///     ...
///     ret #0
///
///   accept: ret #65535
fn build_mgmt_cbpf(pass_ports: &[u16]) -> Vec<libc::sock_filter> {
    let mut f: Vec<libc::sock_filter> = Vec::new();

    // Helper to construct sock_filter instruction
    macro_rules! bpf_stmt {
        ($code:expr, $k:expr) => {
            libc::sock_filter {
                code: $code,
                jt: 0,
                jf: 0,
                k: $k as u32,
            }
        };
    }
    macro_rules! bpf_jump {
        ($code:expr, $k:expr, $jt:expr, $jf:expr) => {
            libc::sock_filter {
                code: $code,
                jt: $jt,
                jf: $jf,
                k: $k as u32,
            }
        };
    }

    // BPF instruction constants
    const BPF_LD: u16 = 0x00;
    const BPF_LDX: u16 = 0x01;
    const BPF_H: u16 = 0x08;  // half-word
    const BPF_B: u16 = 0x10;  // byte
    const BPF_ABS: u16 = 0x20;
    const BPF_IND: u16 = 0x40;
    const BPF_MSH: u16 = 0xa0;
    const BPF_JMP: u16 = 0x05;
    const BPF_JEQ: u16 = 0x10;
    const BPF_JSET: u16 = 0x40;
    const BPF_RET: u16 = 0x06;
    const BPF_K: u16 = 0x00;
    #[allow(dead_code)]
    const BPF_MEM: u16 = 0x60;

    // We'll construct the filter in phases and compute jump offsets.
    // For simplicity, build a flat vector and compute offsets.

    // The structure:
    // [0] ldh [12]  - ethertype
    // [1] jeq 0x0800 -> ipv4_start, else next
    // [2] jeq 0x86dd -> ipv6_start, else drop
    // [3] ret 0   (drop non-IP)
    //
    // ipv4_start:
    // [4] ldb [23]  - IP protocol
    // [5] jeq 1 -> accept (ICMP)
    // [6] jeq 6 -> ipv4_ports
    // [7] jeq 17 -> ipv4_ports
    // [8] ret 0
    //
    // ipv4_ports:
    // [9] ldh [20]  - frag offset
    // [10] jset 0x1fff -> accept (fragment)
    // [11] ldxb 4*([14]&0xf)  - IHL
    // [12..] for each port: ldh [x+14], jeq port -> accept, ldh [x+16], jeq port -> accept
    // [..] ret 0
    //
    // ipv6_start:
    // [...] ldb [20] - next header
    // [...] jeq 58 -> accept (ICMPv6)
    // [...] jeq 6 -> ipv6_ports
    // [...] jeq 17 -> ipv6_ports
    // [...] ret 0
    //
    // ipv6_ports:
    // [...] for each port: ldh [54], jeq port -> accept, ldh [56], jeq port -> accept
    // [...] ret 0
    //
    // accept: ret 65535

    // Calculate sizes for jump offset computation
    let n_ports = pass_ports.len();
    // IPv4 port section: 3 fixed (ldh frag, jset, ldxb) + n_ports * 4 (ldh sport, jeq, ldh dport, jeq) + 1 (ret 0)
    let ipv4_ports_insns = 3 + n_ports * 4 + 1;
    // IPv6 port section: n_ports * 4 + 1 (ret 0)
    let ipv6_ports_insns = n_ports * 4 + 1;

    // Fixed section sizes
    let header_size = 4; // [0..3]
    let ipv4_proto_size = 5; // [4..8]
    let ipv6_proto_size = 5; // jeq ICMPv6, TCP, UDP, ret 0, + ldb

    let ipv4_start = header_size;
    let ipv4_ports_start = ipv4_start + ipv4_proto_size;
    let ipv6_start = ipv4_ports_start + ipv4_ports_insns;
    let ipv6_ports_start = ipv6_start + ipv6_proto_size;
    let accept_idx = ipv6_ports_start + ipv6_ports_insns;
    let _total = accept_idx + 1;

    // [0] ldh [12] - ethertype
    f.push(bpf_stmt!(BPF_LD | BPF_H | BPF_ABS, 12));
    // [1] jeq 0x0800 -> ipv4_start
    let jt = (ipv4_start - 2) as u8;
    let jf = 0;
    f.push(bpf_jump!(BPF_JMP | BPF_JEQ | BPF_K, 0x0800u32, jt, jf));
    // [2] jeq 0x86dd -> ipv6_start
    let jt = (ipv6_start - 3) as u8;
    let jf = 0;
    f.push(bpf_jump!(BPF_JMP | BPF_JEQ | BPF_K, 0x86ddu32, jt, jf));
    // [3] ret 0 (drop)
    f.push(bpf_stmt!(BPF_RET | BPF_K, 0));

    // --- IPv4 section ---
    // [ipv4_start] ldb [23] - IP protocol
    f.push(bpf_stmt!(BPF_LD | BPF_B | BPF_ABS, 23));
    // [ipv4_start+1] jeq 1 -> accept (ICMP)
    let jt = (accept_idx - (ipv4_start + 1) - 1) as u8;
    f.push(bpf_jump!(BPF_JMP | BPF_JEQ | BPF_K, 1u32, jt, 0));
    // [ipv4_start+2] jeq 6 -> ipv4_ports (TCP)
    let jt = (ipv4_ports_start - (ipv4_start + 2) - 1) as u8;
    f.push(bpf_jump!(BPF_JMP | BPF_JEQ | BPF_K, 6u32, jt, 0));
    // [ipv4_start+3] jeq 17 -> ipv4_ports (UDP)
    let jt = (ipv4_ports_start - (ipv4_start + 3) - 1) as u8;
    f.push(bpf_jump!(BPF_JMP | BPF_JEQ | BPF_K, 17u32, jt, 0));
    // [ipv4_start+4] ret 0 (other IP protos like GRE/ESP → drop, they go to XDP)
    f.push(bpf_stmt!(BPF_RET | BPF_K, 0));

    // --- IPv4 port check ---
    // [ipv4_ports_start] ldh [20] - flags+frag_offset
    f.push(bpf_stmt!(BPF_LD | BPF_H | BPF_ABS, 20));
    // [+1] jset 0x1fff -> accept (is a fragment, can't read ports)
    let cur = ipv4_ports_start + 1;
    let jt = (accept_idx - cur - 1) as u8;
    f.push(bpf_jump!(BPF_JMP | BPF_JSET | BPF_K, 0x1fffu32, jt, 0));
    // [+2] ldxb 4*([14]&0xf) - load IHL into X
    f.push(bpf_stmt!(BPF_LDX | BPF_B | BPF_MSH, 14));

    // For each port: ldh [x+14] (sport), jeq port -> accept, ldh [x+16] (dport), jeq port -> accept
    for (i, &port) in pass_ports.iter().enumerate() {
        let base_idx = ipv4_ports_start + 3 + i * 4;
        // ldh [x+14] - sport
        f.push(bpf_stmt!(BPF_LD | BPF_H | BPF_IND, 14));
        // jeq port -> accept
        let cur = base_idx + 1;
        let jt = (accept_idx - cur - 1) as u8;
        f.push(bpf_jump!(BPF_JMP | BPF_JEQ | BPF_K, port as u32, jt, 0));
        // ldh [x+16] - dport
        f.push(bpf_stmt!(BPF_LD | BPF_H | BPF_IND, 16));
        // jeq port -> accept
        let cur = base_idx + 3;
        let jt = (accept_idx - cur - 1) as u8;
        f.push(bpf_jump!(BPF_JMP | BPF_JEQ | BPF_K, port as u32, jt, 0));
    }
    // ret 0 - no port matched
    f.push(bpf_stmt!(BPF_RET | BPF_K, 0));

    // --- IPv6 section ---
    // [ipv6_start] ldb [20] - next header (offset 14+6=20)
    f.push(bpf_stmt!(BPF_LD | BPF_B | BPF_ABS, 20));
    // [+1] jeq 58 -> accept (ICMPv6)
    let cur = ipv6_start + 1;
    let jt = (accept_idx - cur - 1) as u8;
    f.push(bpf_jump!(BPF_JMP | BPF_JEQ | BPF_K, 58u32, jt, 0));
    // [+2] jeq 6 -> ipv6_ports (TCP)
    let cur = ipv6_start + 2;
    let jt = (ipv6_ports_start - cur - 1) as u8;
    f.push(bpf_jump!(BPF_JMP | BPF_JEQ | BPF_K, 6u32, jt, 0));
    // [+3] jeq 17 -> ipv6_ports (UDP)
    let cur = ipv6_start + 3;
    let jt = (ipv6_ports_start - cur - 1) as u8;
    f.push(bpf_jump!(BPF_JMP | BPF_JEQ | BPF_K, 17u32, jt, 0));
    // [+4] ret 0
    f.push(bpf_stmt!(BPF_RET | BPF_K, 0));

    // --- IPv6 port check ---
    // For each port: ldh [54] (sport), jeq port -> accept, ldh [56] (dport), jeq port -> accept
    for (i, &port) in pass_ports.iter().enumerate() {
        let base_idx = ipv6_ports_start + i * 4;
        // ldh [54] - sport (14 eth + 40 IPv6 fixed header)
        f.push(bpf_stmt!(BPF_LD | BPF_H | BPF_ABS, 54));
        // jeq port -> accept
        let cur = base_idx + 1;
        let jt = (accept_idx - cur - 1) as u8;
        f.push(bpf_jump!(BPF_JMP | BPF_JEQ | BPF_K, port as u32, jt, 0));
        // ldh [56] - dport
        f.push(bpf_stmt!(BPF_LD | BPF_H | BPF_ABS, 56));
        // jeq port -> accept
        let cur = base_idx + 3;
        let jt = (accept_idx - cur - 1) as u8;
        f.push(bpf_jump!(BPF_JMP | BPF_JEQ | BPF_K, port as u32, jt, 0));
    }
    // ret 0
    f.push(bpf_stmt!(BPF_RET | BPF_K, 0));

    // --- accept ---
    f.push(bpf_stmt!(BPF_RET | BPF_K, 65535));

    assert_eq!(f.len(), _total, "cBPF filter size mismatch");
    f
}

fn iface_to_index(iface: &str) -> Result<u32> {
    let c = std::ffi::CString::new(iface).map_err(|_| Error::IfaceNotFound(iface.into()))?;
    let idx = unsafe { libc::if_nametoindex(c.as_ptr()) };
    if idx == 0 {
        return Err(Error::IfaceNotFound(iface.into()));
    }
    Ok(idx)
}
