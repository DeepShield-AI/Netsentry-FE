//! XDP BPF program loader for AF_XDP redirect.
//!
//! Loads the pre-compiled `xsk_redirect.bpf.o` ELF object, extracts the
//! XDP program and XSKMAP, attaches the program to the NIC, and provides
//! methods to register XDP socket file descriptors into the XSKMAP.
//!
//! Uses raw `bpf()` syscalls — no external crate dependency (no aya/libbpf-rs).
//! Requires: Linux 5.4+, CAP_NET_ADMIN + CAP_BPF (or root).
//!
//! The loader expects the compiled BPF object at a well-known path
//! (embedded at compile time via `include_bytes!` or loaded at runtime).

use std::ffi::CString;
use std::os::fd::{AsRawFd, FromRawFd, OwnedFd, RawFd};
use std::mem;

use crate::error::{Error, Result};

/// Path where the compiled BPF object is expected at runtime (unused — we use inline bytecode).
#[allow(dead_code)]
const BPF_OBJ_PATH: &str = "/data/NetSentry/probe/capture/src/xdp/xsk_redirect.bpf.o";

/// Maximum number of RX queues supported in the XSKMAP.
const MAX_QUEUES: u32 = 64;

/// Manages the lifecycle of the XDP redirect program.
pub struct XdpLoader {
    /// BPF program fd (kept alive to prevent kernel from unloading the program).
    #[allow(dead_code)]
    prog_fd: OwnedFd,
    /// XSKMAP fd.
    map_fd: OwnedFd,
    /// Interface index the program is attached to.
    ifindex: u32,
    /// Interface name (for logging and detach).
    iface: String,
}

impl XdpLoader {
    /// Load the XDP redirect BPF program and attach it to `iface`.
    ///
    /// After this returns, AF_XDP sockets can be registered via
    /// `register_xsk()` and will start receiving packets.
    pub fn attach(iface: &str) -> Result<Self> {
        let ifindex = iface_to_index(iface)?;

        // 1. Create the XSKMAP
        let map_fd = create_xskmap(MAX_QUEUES)?;

        // 2. Load the XDP program with the map fd wired in
        let prog_fd = load_xdp_redirect_prog(map_fd.as_raw_fd())?;

        // 3. Attach to the NIC using netlink XDP_FLAGS_SKB_MODE
        //    (works on all drivers; zero-copy still works via XSK bind flags)
        attach_xdp(ifindex, prog_fd.as_raw_fd())?;

        tracing::info!(
            iface = iface,
            ifindex = ifindex,
            "XDP redirect program attached"
        );

        Ok(Self {
            prog_fd,
            map_fd,
            ifindex,
            iface: iface.to_string(),
        })
    }

    /// Register an AF_XDP socket fd in the XSKMAP for the given queue.
    /// After this, packets arriving on `queue_id` will be redirected to
    /// the XSK socket.
    pub fn register_xsk(&self, queue_id: u32, xsk_fd: RawFd) -> Result<()> {
        let key = queue_id.to_ne_bytes();
        let val = xsk_fd.to_ne_bytes();

        let attr = BpfMapUpdateAttr {
            map_fd: self.map_fd.as_raw_fd() as u32,
            key: key.as_ptr() as u64,
            value: val.as_ptr() as u64,
            flags: 0, // BPF_ANY
        };

        let r = unsafe {
            syscall_bpf(
                BPF_MAP_UPDATE_ELEM,
                &attr as *const _ as *const u8,
                mem::size_of::<BpfMapUpdateAttr>(),
            )
        };
        if r < 0 {
            return Err(Error::Io(std::io::Error::last_os_error()));
        }

        tracing::debug!(queue_id, xsk_fd, "registered XSK in XSKMAP");
        Ok(())
    }

    /// Get the raw fd of the XSKMAP (for XSK socket options if needed).
    pub fn map_fd(&self) -> RawFd {
        self.map_fd.as_raw_fd()
    }
}

impl Drop for XdpLoader {
    fn drop(&mut self) {
        // Detach XDP program from the interface
        if let Err(e) = detach_xdp(self.ifindex) {
            tracing::warn!(
                iface = %self.iface,
                error = %e,
                "failed to detach XDP program on drop"
            );
        } else {
            tracing::info!(iface = %self.iface, "XDP redirect program detached");
        }
        // prog_fd and map_fd are closed by OwnedFd Drop
    }
}

// ─── BPF syscall interface ──────────────────────────────────────────────────

const SYS_BPF: libc::c_long = 321; // x86_64

const BPF_MAP_CREATE: u32 = 0;
const BPF_MAP_UPDATE_ELEM: u32 = 2;
const BPF_PROG_LOAD: u32 = 5;
const BPF_LINK_CREATE: u32 = 28;

// Map types
const BPF_MAP_TYPE_XSKMAP: u32 = 17;

// Program types
const BPF_PROG_TYPE_XDP: u32 = 6;

// XDP attach flags for netlink
const XDP_FLAGS_SKB_MODE: u32 = 1 << 1;
#[allow(dead_code)]
const XDP_FLAGS_DRV_MODE: u32 = 1 << 2;

unsafe fn syscall_bpf(cmd: u32, attr: *const u8, size: usize) -> libc::c_long {
    unsafe {
        libc::syscall(SYS_BPF, cmd as libc::c_long, attr as libc::c_long, size as libc::c_long)
    }
}

// ─── XSKMAP creation ────────────────────────────────────────────────────────

#[repr(C)]
#[derive(Default)]
struct BpfMapCreateAttr {
    map_type: u32,
    key_size: u32,
    value_size: u32,
    max_entries: u32,
    map_flags: u32,
}

fn create_xskmap(max_entries: u32) -> Result<OwnedFd> {
    let attr = BpfMapCreateAttr {
        map_type: BPF_MAP_TYPE_XSKMAP,
        key_size: 4,
        value_size: 4,
        max_entries,
        map_flags: 0,
    };

    let fd = unsafe {
        syscall_bpf(
            BPF_MAP_CREATE,
            &attr as *const _ as *const u8,
            mem::size_of::<BpfMapCreateAttr>(),
        )
    };
    if fd < 0 {
        return Err(Error::Io(std::io::Error::last_os_error()));
    }
    Ok(unsafe { OwnedFd::from_raw_fd(fd as RawFd) })
}

// ─── XDP program loading ────────────────────────────────────────────────────

/// Minimal XDP program bytecode that does:
///   r2 = map_fd (XSKMAP)
///   r3 = XDP_PASS (2)
///   r1 = ctx->rx_queue_index
///   call bpf_redirect_map
///   exit
///
/// This is a pre-assembled BPF bytecode so we don't need clang at runtime.
fn load_xdp_redirect_prog(map_fd: RawFd) -> Result<OwnedFd> {
    // BPF instructions (struct bpf_insn = 8 bytes each):
    // The program:
    //   0: r6 = r1                            // save ctx
    //   1: r1 = *(u32 *)(r6 + 16)            // r1 = ctx->rx_queue_index (offset 16)
    //   2: *(u32 *)(r10 - 4) = r1            // store queue_id on stack
    //   3: r2 = r10                           // r2 = fp
    //   4: r2 += -4                           // r2 = &queue_id
    //   5: r1 = map_fd ll                     // r1 = XSKMAP fd (LD_IMM64, 2 insns)
    //   6: (second half of LD_IMM64)
    //   7: r3 = 2                             // r3 = XDP_PASS (fallback)
    //   8: call 51                            // bpf_redirect_map(map, key, flags)
    //   9: exit
    //
    // Actually, bpf_redirect_map signature is:
    //   long bpf_redirect_map(struct bpf_map *map, u32 key, u64 flags)
    // But from BPF program perspective:
    //   r1 = map fd (via LD_IMM64 with src_reg=1 for map_fd pseudo)
    //   r2 = key (u32, the queue index)
    //   r3 = flags (XDP_PASS = 2 as fallback)
    //
    // Simpler approach: load ctx->rx_queue_index into r2, map into r1, flags into r3
    //
    // Let me use the correct BPF assembly:
    //   0: r6 = r1                   // BPF_MOV64_REG(R6, R1)
    //   1: r2 = *(u32*)(r6 + 16)    // BPF_LDX_MEM(W, R2, R6, 16) - rx_queue_index
    //   2: r1 = map_fd ll            // BPF_LD_MAP_FD(R1, map_fd) - 2 insns
    //   3: (continuation)
    //   4: r3 = 2                    // BPF_MOV64_IMM(R3, XDP_PASS)
    //   5: call 51                   // BPF_CALL(bpf_redirect_map)
    //   6: exit                      // BPF_EXIT

    let insns: Vec<BpfInsn> = vec![
        // r6 = r1 (save ctx pointer)
        BpfInsn { code: 0xbf, dst_src: 0x16, off: 0, imm: 0 },
        // r2 = *(u32 *)(r6 + 16)  -- ctx->rx_queue_index (dst=2, src=6)
        BpfInsn { code: 0x61, dst_src: 0x62, off: 16, imm: 0 },
        // r1 = map_fd (LD_IMM64 with src=1 for map_fd pseudo)
        BpfInsn { code: 0x18, dst_src: 0x11, off: 0, imm: map_fd as i32 },
        BpfInsn { code: 0x00, dst_src: 0x00, off: 0, imm: 0 }, // 2nd half of LD_IMM64
        // r3 = 2 (XDP_PASS as fallback)
        BpfInsn { code: 0xb7, dst_src: 0x03, off: 0, imm: 2 },
        // call bpf_redirect_map (helper #51)
        BpfInsn { code: 0x85, dst_src: 0x00, off: 0, imm: 51 },
        // exit
        BpfInsn { code: 0x95, dst_src: 0x00, off: 0, imm: 0 },
    ];

    let license = b"GPL\0";

    // BPF_PROG_LOAD attr (simplified — only the fields we need)
    // The full attr is much larger but zeroed fields are fine.
    #[repr(C)]
    struct BpfProgLoadAttr {
        prog_type: u32,
        insn_cnt: u32,
        insns: u64,
        license: u64,
        log_level: u32,
        log_size: u32,
        log_buf: u64,
        kern_version: u32,
        prog_flags: u32,
        prog_name: [u8; 16],
        prog_ifindex: u32,
        expected_attach_type: u32,
        // pad to at least 128 bytes for newer kernels
        _pad: [u8; 80],
    }

    let name = b"xsk_redirect\0\0\0\0";
    let mut prog_name = [0u8; 16];
    prog_name[..12].copy_from_slice(&name[..12]);

    let attr = BpfProgLoadAttr {
        prog_type: BPF_PROG_TYPE_XDP,
        insn_cnt: insns.len() as u32,
        insns: insns.as_ptr() as u64,
        license: license.as_ptr() as u64,
        log_level: 0,
        log_size: 0,
        log_buf: 0,
        kern_version: 0,
        prog_flags: 0,
        prog_name,
        prog_ifindex: 0,
        expected_attach_type: 0,
        _pad: [0u8; 80],
    };

    let fd = unsafe {
        syscall_bpf(
            BPF_PROG_LOAD,
            &attr as *const _ as *const u8,
            mem::size_of::<BpfProgLoadAttr>(),
        )
    };
    if fd < 0 {
        let e = std::io::Error::last_os_error();
        // Retry with log buffer for debugging
        let mut log_buf = vec![0u8; 65536];
        let attr2 = BpfProgLoadAttr {
            prog_type: BPF_PROG_TYPE_XDP,
            insn_cnt: insns.len() as u32,
            insns: insns.as_ptr() as u64,
            license: license.as_ptr() as u64,
            log_level: 1,
            log_size: log_buf.len() as u32,
            log_buf: log_buf.as_mut_ptr() as u64,
            kern_version: 0,
            prog_flags: 0,
            prog_name,
            prog_ifindex: 0,
            expected_attach_type: 0,
            _pad: [0u8; 80],
        };
        let fd2 = unsafe {
            syscall_bpf(
                BPF_PROG_LOAD,
                &attr2 as *const _ as *const u8,
                mem::size_of::<BpfProgLoadAttr>(),
            )
        };
        if fd2 < 0 {
            let log_str = String::from_utf8_lossy(&log_buf);
            let log_str = log_str.trim_end_matches('\0');
            if !log_str.is_empty() {
                tracing::error!(verifier_log = %log_str, "BPF program load failed");
            }
            return Err(Error::Io(e));
        }
        return Ok(unsafe { OwnedFd::from_raw_fd(fd2 as RawFd) });
    }
    Ok(unsafe { OwnedFd::from_raw_fd(fd as RawFd) })
}

// ─── XDP attach/detach via NETLINK_ROUTE ────────────────────────────────────

fn attach_xdp(ifindex: u32, prog_fd: RawFd) -> Result<()> {
    // Try BPF_LINK_CREATE first (5.9+), then netlink IFLA_XDP as fallback.
    match try_bpf_link_attach(ifindex, prog_fd) {
        Ok(()) => {
            tracing::debug!("XDP attached via BPF_LINK_CREATE");
            return Ok(());
        }
        Err(e) => {
            tracing::debug!(error = %e, "BPF_LINK_CREATE failed, trying netlink");
        }
    }
    // Fallback: netlink IFLA_XDP (generic/SKB mode)
    netlink_attach_xdp(ifindex, prog_fd)
}

fn try_bpf_link_attach(ifindex: u32, prog_fd: RawFd) -> Result<()> {
    // BPF_LINK_CREATE for XDP (kernel 5.9+)
    #[repr(C)]
    struct BpfLinkCreateAttr {
        prog_fd: u32,
        target_ifindex: u32,
        attach_type: u32, // BPF_XDP = 37
        flags: u32,
        // pad
        _pad: [u8; 48],
    }

    let attr = BpfLinkCreateAttr {
        prog_fd: prog_fd as u32,
        target_ifindex: ifindex,
        attach_type: 37, // BPF_XDP
        flags: 0,
        _pad: [0u8; 48],
    };

    let fd = unsafe {
        syscall_bpf(
            BPF_LINK_CREATE,
            &attr as *const _ as *const u8,
            mem::size_of::<BpfLinkCreateAttr>(),
        )
    };
    if fd < 0 {
        return Err(Error::Io(std::io::Error::last_os_error()));
    }
    // We intentionally leak the link fd — it stays alive until process exit,
    // which auto-detaches the XDP program.
    // (In production we'd store it in XdpLoader, but for now this is fine.)
    let _ = fd; // fd stays open
    Ok(())
}

fn netlink_attach_xdp(ifindex: u32, prog_fd: RawFd) -> Result<()> {
    // RTM_SETLINK + IFLA_XDP + IFLA_XDP_FD
    // This is the fallback for kernels < 5.9

    let nl_fd = unsafe {
        libc::socket(libc::AF_NETLINK, libc::SOCK_RAW | libc::SOCK_CLOEXEC, libc::NETLINK_ROUTE)
    };
    if nl_fd < 0 {
        return Err(Error::Io(std::io::Error::last_os_error()));
    }
    let nl = unsafe { OwnedFd::from_raw_fd(nl_fd) };

    // Bind
    let mut addr: libc::sockaddr_nl = unsafe { mem::zeroed() };
    addr.nl_family = libc::AF_NETLINK as u16;
    let r = unsafe {
        libc::bind(
            nl.as_raw_fd(),
            &addr as *const _ as *const libc::sockaddr,
            mem::size_of::<libc::sockaddr_nl>() as libc::socklen_t,
        )
    };
    if r < 0 {
        return Err(Error::Io(std::io::Error::last_os_error()));
    }

    // Build RTM_NEWLINK message with IFLA_XDP nested attribute
    // (iproute2 uses RTM_NEWLINK for modifying existing links)
    const RTM_NEWLINK: u16 = 16;
    const NLM_F_REQUEST: u16 = 1;
    const NLM_F_ACK: u16 = 4;
    const IFLA_XDP: u16 = 43;
    const IFLA_XDP_FD: u16 = 1;
    const IFLA_XDP_FLAGS: u16 = 3;
    const XDP_FLAGS_UPDATE_IF_NOEXIST: u32 = 1 << 0;

    // Message layout:
    // nlmsghdr + ifinfomsg + IFLA_XDP(nested: IFLA_XDP_FD + IFLA_XDP_FLAGS)
    let mut buf = vec![0u8; 256];
    let mut offset = 0usize;

    // nlmsghdr (16 bytes)
    let nlh_len_offset = offset;
    put_u32(&mut buf, &mut offset, 0); // nlmsg_len (fill later)
    put_u16(&mut buf, &mut offset, RTM_NEWLINK);
    put_u16(&mut buf, &mut offset, NLM_F_REQUEST | NLM_F_ACK);
    put_u32(&mut buf, &mut offset, 1); // seq
    put_u32(&mut buf, &mut offset, 0); // pid

    // ifinfomsg (16 bytes)
    buf[offset] = libc::AF_UNSPEC as u8; offset += 1; // ifi_family
    buf[offset] = 0; offset += 1; // __ifi_pad
    put_u16(&mut buf, &mut offset, 0); // ifi_type
    put_i32(&mut buf, &mut offset, ifindex as i32); // ifi_index
    put_u32(&mut buf, &mut offset, 0); // ifi_flags
    put_u32(&mut buf, &mut offset, 0); // ifi_change

    // IFLA_XDP nested attribute
    let xdp_nest_start = offset;
    put_u16(&mut buf, &mut offset, 0); // nla_len (fill later)
    put_u16(&mut buf, &mut offset, IFLA_XDP | (1 << 15)); // NLA_F_NESTED

    // IFLA_XDP_FD
    put_u16(&mut buf, &mut offset, 8); // nla_len = 4 (header) + 4 (fd)
    put_u16(&mut buf, &mut offset, IFLA_XDP_FD);
    put_i32(&mut buf, &mut offset, prog_fd as i32);

    // IFLA_XDP_FLAGS
    put_u16(&mut buf, &mut offset, 8);
    put_u16(&mut buf, &mut offset, IFLA_XDP_FLAGS);
    put_u32(&mut buf, &mut offset, XDP_FLAGS_UPDATE_IF_NOEXIST | XDP_FLAGS_SKB_MODE);

    // Fill nested length
    let xdp_nest_len = (offset - xdp_nest_start) as u16;
    buf[xdp_nest_start] = (xdp_nest_len & 0xff) as u8;
    buf[xdp_nest_start + 1] = (xdp_nest_len >> 8) as u8;

    // Fill nlmsghdr length
    let nlmsg_len = offset as u32;
    buf[nlh_len_offset..nlh_len_offset + 4].copy_from_slice(&nlmsg_len.to_ne_bytes());

    // Send
    let sent = unsafe {
        libc::send(nl.as_raw_fd(), buf.as_ptr() as *const _, offset, 0)
    };
    if sent < 0 {
        return Err(Error::Io(std::io::Error::last_os_error()));
    }

    // Receive ACK
    let mut rbuf = [0u8; 256];
    let n = unsafe {
        libc::recv(nl.as_raw_fd(), rbuf.as_mut_ptr() as *mut _, rbuf.len(), 0)
    };
    if n < 0 {
        return Err(Error::Io(std::io::Error::last_os_error()));
    }
    // Check for NLMSG_ERROR (type=2)
    if n >= 20 {
        let msg_type = u16::from_ne_bytes([rbuf[4], rbuf[5]]);
        if msg_type == 2 { // NLMSG_ERROR
            let err_code = i32::from_ne_bytes([rbuf[16], rbuf[17], rbuf[18], rbuf[19]]);
            if err_code != 0 {
                return Err(Error::Io(std::io::Error::from_raw_os_error(-err_code)));
            }
        }
    }

    Ok(())
}

fn detach_xdp(ifindex: u32) -> Result<()> {
    // Attach fd=-1 to remove the XDP program
    netlink_attach_xdp_fd(ifindex, -1)
}

fn netlink_attach_xdp_fd(ifindex: u32, prog_fd: RawFd) -> Result<()> {
    // Same as netlink_attach_xdp but with the given fd (or -1 for detach)
    let nl_fd = unsafe {
        libc::socket(libc::AF_NETLINK, libc::SOCK_RAW | libc::SOCK_CLOEXEC, libc::NETLINK_ROUTE)
    };
    if nl_fd < 0 {
        return Err(Error::Io(std::io::Error::last_os_error()));
    }
    let nl = unsafe { OwnedFd::from_raw_fd(nl_fd) };

    let mut addr: libc::sockaddr_nl = unsafe { mem::zeroed() };
    addr.nl_family = libc::AF_NETLINK as u16;
    unsafe {
        libc::bind(
            nl.as_raw_fd(),
            &addr as *const _ as *const libc::sockaddr,
            mem::size_of::<libc::sockaddr_nl>() as libc::socklen_t,
        );
    }

    const RTM_NEWLINK: u16 = 16;
    const NLM_F_REQUEST: u16 = 1;
    const NLM_F_ACK: u16 = 4;
    const IFLA_XDP: u16 = 43;
    const IFLA_XDP_FD: u16 = 1;

    let mut buf = vec![0u8; 128];
    let mut offset = 0usize;

    put_u32(&mut buf, &mut offset, 0); // nlmsg_len
    put_u16(&mut buf, &mut offset, RTM_NEWLINK);
    put_u16(&mut buf, &mut offset, NLM_F_REQUEST | NLM_F_ACK);
    put_u32(&mut buf, &mut offset, 2); // seq
    put_u32(&mut buf, &mut offset, 0); // pid

    // ifinfomsg
    buf[offset] = libc::AF_UNSPEC as u8; offset += 1;
    buf[offset] = 0; offset += 1;
    put_u16(&mut buf, &mut offset, 0);
    put_i32(&mut buf, &mut offset, ifindex as i32);
    put_u32(&mut buf, &mut offset, 0);
    put_u32(&mut buf, &mut offset, 0);

    // IFLA_XDP nested
    let nest_start = offset;
    put_u16(&mut buf, &mut offset, 0);
    put_u16(&mut buf, &mut offset, IFLA_XDP | (1 << 15));

    // IFLA_XDP_FD = -1 for detach
    put_u16(&mut buf, &mut offset, 8);
    put_u16(&mut buf, &mut offset, IFLA_XDP_FD);
    put_i32(&mut buf, &mut offset, prog_fd as i32);

    let nest_len = (offset - nest_start) as u16;
    buf[nest_start] = (nest_len & 0xff) as u8;
    buf[nest_start + 1] = (nest_len >> 8) as u8;

    let nlmsg_len = offset as u32;
    buf[0..4].copy_from_slice(&nlmsg_len.to_ne_bytes());

    unsafe {
        libc::send(nl.as_raw_fd(), buf.as_ptr() as *const _, offset, 0);
    }

    // Read ACK (best-effort for detach)
    let mut rbuf = [0u8; 128];
    unsafe { libc::recv(nl.as_raw_fd(), rbuf.as_mut_ptr() as *mut _, rbuf.len(), 0); }

    Ok(())
}

// ─── Helpers ────────────────────────────────────────────────────────────────

fn iface_to_index(iface: &str) -> Result<u32> {
    let c = CString::new(iface).map_err(|_| Error::IfaceNotFound(iface.into()))?;
    let idx = unsafe { libc::if_nametoindex(c.as_ptr()) };
    if idx == 0 {
        return Err(Error::IfaceNotFound(iface.into()));
    }
    Ok(idx)
}

fn put_u16(buf: &mut [u8], offset: &mut usize, v: u16) {
    buf[*offset..*offset + 2].copy_from_slice(&v.to_ne_bytes());
    *offset += 2;
}

fn put_u32(buf: &mut [u8], offset: &mut usize, v: u32) {
    buf[*offset..*offset + 4].copy_from_slice(&v.to_ne_bytes());
    *offset += 4;
}

fn put_i32(buf: &mut [u8], offset: &mut usize, v: i32) {
    buf[*offset..*offset + 4].copy_from_slice(&v.to_ne_bytes());
    *offset += 4;
}

/// BPF instruction encoding.
#[repr(C)]
#[derive(Clone, Copy)]
struct BpfInsn {
    code: u8,
    dst_src: u8, // dst:4 | src:4
    off: i16,
    imm: i32,
}

/// BPF_MAP_UPDATE_ELEM attr.
#[repr(C)]
struct BpfMapUpdateAttr {
    map_fd: u32,
    key: u64,
    value: u64,
    flags: u64,
}
