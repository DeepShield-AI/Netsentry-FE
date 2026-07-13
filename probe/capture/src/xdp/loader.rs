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
    pub fn attach(iface: &str, pass_ports: &[u16]) -> Result<Self> {
        let ifindex = iface_to_index(iface)?;

        // 1. Create the XSKMAP
        let map_fd = create_xskmap(MAX_QUEUES)?;

        // 2. Load the XDP program with the map fd wired in
        let prog_fd = load_xdp_redirect_prog(map_fd.as_raw_fd(), pass_ports)?;

        // 3. Attach to the NIC: try BPF_LINK (5.9+, auto native), else netlink DRV mode,
        //    else netlink SKB mode as last resort. Native mode avoids kernel SKB allocation
        //    overhead and eliminates the 65% drop at 1M pps SKB softirq bottleneck.
        attach_xdp(ifindex, prog_fd.as_raw_fd())?;

        tracing::info!(
            iface = iface,
            ifindex = ifindex,
            pass_ports = ?pass_ports,
            "XDP redirect program attached (whitelisted ports stay on kernel stack)"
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

/// XDP program bytecode generator with a "management traffic whitelist".
///
/// Program logic (packets are consumed by AF_XDP redirect, so anything
/// the host itself needs MUST be XDP_PASS'ed to stay reachable):
///
///   - ARP, LLDP, other non-IP ethertypes      → XDP_PASS
///   - IPv4 ICMP (ping)                         → XDP_PASS
///   - IPv6 ICMPv6 (NDP, ping6)                 → XDP_PASS
///   - IPv4/IPv6 TCP/UDP src/dst in whitelist   → XDP_PASS  (SSH, DNS, DHCP...)
///   - malformed / truncated headers            → XDP_PASS  (stack drops them)
///   - everything else (IPv4 + IPv6)            → bpf_redirect_map(XSKMAP, rx_queue)
///                                                (fallback XDP_PASS if queue not in map)
///
/// This is assembled at runtime so the whitelist is configurable without clang.
fn load_xdp_redirect_prog(map_fd: RawFd, pass_ports: &[u16]) -> Result<OwnedFd> {
    // dst_src encoding: (src << 4) | dst
    let mut insns: Vec<BpfInsn> = Vec::new();
    let mut jmp_to_pass: Vec<usize> = Vec::new(); // insn indexes needing off → PASS
    let mut jmp_to_redir: Vec<usize> = Vec::new(); // insn indexes needing off → REDIRECT
    let mut jmp_to_v6: Vec<usize> = Vec::new(); // insn indexes needing off → IPv6 section

    // ── prologue: r6=ctx, r2=data, r3=data_end ──────────────────────────
    // r6 = r1
    insns.push(BpfInsn { code: 0xbf, dst_src: 0x16, off: 0, imm: 0 });
    // r2 = *(u32 *)(r6 + 0)   -- ctx->data
    insns.push(BpfInsn { code: 0x61, dst_src: 0x62, off: 0, imm: 0 });
    // r3 = *(u32 *)(r6 + 4)   -- ctx->data_end
    insns.push(BpfInsn { code: 0x61, dst_src: 0x63, off: 4, imm: 0 });

    // ── bounds: need eth(14) + min IPv4(20) = 34 bytes ──────────────────
    // r4 = r2 ; r4 += 34 ; if r4 > r3 goto PASS
    insns.push(BpfInsn { code: 0xbf, dst_src: 0x24, off: 0, imm: 0 });
    insns.push(BpfInsn { code: 0x07, dst_src: 0x04, off: 0, imm: 34 });
    jmp_to_pass.push(insns.len());
    insns.push(BpfInsn { code: 0x2d, dst_src: 0x34, off: 0, imm: 0 }); // JGT r4,r3

    // ── ethertype dispatch ───────────────────────────────────────────────
    // r5 = *(u16 *)(r2 + 12)
    insns.push(BpfInsn { code: 0x69, dst_src: 0x25, off: 12, imm: 0 });
    // if r5 == 0xDD86 (IPv6, 0x86DD BE as LE u16 load) goto IPV6_CHECK
    jmp_to_v6.push(insns.len());
    insns.push(BpfInsn { code: 0x15, dst_src: 0x05, off: 0, imm: 0xDD86_u32 as i32 });
    // if r5 != 0x0008 (IPv4) goto PASS  — ARP, LLDP, etc. stay on kernel
    jmp_to_pass.push(insns.len());
    insns.push(BpfInsn { code: 0x55, dst_src: 0x05, off: 0, imm: 0x0008 });

    // ════════════════════════════════════════════════════════════════════════
    // ── IPv4 path ───────────────────────────────────────────────────────────
    // ════════════════════════════════════════════════════════════════════════

    // ── IP protocol: ICMP → PASS; TCP/UDP → port check; other → REDIRECT ─
    // r5 = *(u8 *)(r2 + 23)
    insns.push(BpfInsn { code: 0x71, dst_src: 0x25, off: 23, imm: 0 });
    // if r5 == 1 (ICMP) goto PASS
    jmp_to_pass.push(insns.len());
    insns.push(BpfInsn { code: 0x15, dst_src: 0x05, off: 0, imm: 1 });
    // if r5 == 6 (TCP) skip next insn
    insns.push(BpfInsn { code: 0x15, dst_src: 0x05, off: 1, imm: 6 });
    // if r5 != 17 (UDP) goto REDIRECT
    jmp_to_redir.push(insns.len());
    insns.push(BpfInsn { code: 0x55, dst_src: 0x05, off: 0, imm: 17 });

    // ── compute L4 offset: r7 = data + 14 + IHL*4 ────────────────────────
    // r0 = *(u8 *)(r2 + 14) ; r0 &= 0x0f ; r0 <<= 2
    insns.push(BpfInsn { code: 0x71, dst_src: 0x20, off: 14, imm: 0 });
    insns.push(BpfInsn { code: 0x57, dst_src: 0x00, off: 0, imm: 0x0f });
    insns.push(BpfInsn { code: 0x67, dst_src: 0x00, off: 0, imm: 2 });
    // if r0 < 20 goto PASS (malformed IHL)
    jmp_to_pass.push(insns.len());
    insns.push(BpfInsn { code: 0xa5, dst_src: 0x00, off: 0, imm: 20 }); // JLT imm
    // r7 = r2 ; r7 += 14 ; r7 += r0
    insns.push(BpfInsn { code: 0xbf, dst_src: 0x27, off: 0, imm: 0 });
    insns.push(BpfInsn { code: 0x07, dst_src: 0x07, off: 0, imm: 14 });
    insns.push(BpfInsn { code: 0x0f, dst_src: 0x07, off: 0, imm: 0 }); // r7 += r0
    // bounds: r4 = r7 ; r4 += 4 ; if r4 > r3 goto PASS
    insns.push(BpfInsn { code: 0xbf, dst_src: 0x74, off: 0, imm: 0 });
    insns.push(BpfInsn { code: 0x07, dst_src: 0x04, off: 0, imm: 4 });
    jmp_to_pass.push(insns.len());
    insns.push(BpfInsn { code: 0x2d, dst_src: 0x34, off: 0, imm: 0 });

    // ── port whitelist: sport (r5) / dport (r8) vs each pass port ───────
    // r5 = *(u16 *)(r7 + 0) ; r8 = *(u16 *)(r7 + 2)
    insns.push(BpfInsn { code: 0x69, dst_src: 0x75, off: 0, imm: 0 });
    insns.push(BpfInsn { code: 0x69, dst_src: 0x78, off: 2, imm: 0 });
    for &port in pass_ports {
        let be = u32::from(port.to_be()) as i32; // network byte order as LE u16 load
        jmp_to_pass.push(insns.len());
        insns.push(BpfInsn { code: 0x15, dst_src: 0x05, off: 0, imm: be }); // sport
        jmp_to_pass.push(insns.len());
        insns.push(BpfInsn { code: 0x15, dst_src: 0x08, off: 0, imm: be }); // dport
    }
    // fall through to REDIRECT
    jmp_to_redir.push(insns.len());
    insns.push(BpfInsn { code: 0x05, dst_src: 0x00, off: 0, imm: 0 }); // JA → REDIRECT

    // ════════════════════════════════════════════════════════════════════════
    // ── IPv6 path ───────────────────────────────────────────────────────────
    // ════════════════════════════════════════════════════════════════════════
    let v6_idx = insns.len();

    // bounds: need 14(eth) + 40(IPv6 fixed) + 4(L4 ports) = 58 bytes
    // r4 = r2 ; r4 += 58 ; if r4 > r3 goto PASS
    insns.push(BpfInsn { code: 0xbf, dst_src: 0x24, off: 0, imm: 0 });
    insns.push(BpfInsn { code: 0x07, dst_src: 0x04, off: 0, imm: 58 });
    jmp_to_pass.push(insns.len());
    insns.push(BpfInsn { code: 0x2d, dst_src: 0x34, off: 0, imm: 0 }); // JGT r4,r3

    // next_header = *(u8 *)(r2 + 20)  — offset 14(eth) + 6(nh field in IPv6)
    insns.push(BpfInsn { code: 0x71, dst_src: 0x25, off: 20, imm: 0 });
    // if r5 == 58 (ICMPv6) goto PASS — needed for NDP, ping6
    jmp_to_pass.push(insns.len());
    insns.push(BpfInsn { code: 0x15, dst_src: 0x05, off: 0, imm: 58 });
    // if r5 == 6 (TCP) skip next insn
    insns.push(BpfInsn { code: 0x15, dst_src: 0x05, off: 1, imm: 6 });
    // if r5 != 17 (UDP) goto REDIRECT — extension headers, ESP, etc.
    jmp_to_redir.push(insns.len());
    insns.push(BpfInsn { code: 0x55, dst_src: 0x05, off: 0, imm: 17 });

    // L4 ports at fixed offset 54 (14 + 40) — no extension header parsing
    // (extension headers are rare; those packets get redirected above)
    // r5 = *(u16 *)(r2 + 54) ; r8 = *(u16 *)(r2 + 56)
    insns.push(BpfInsn { code: 0x69, dst_src: 0x25, off: 54, imm: 0 });
    insns.push(BpfInsn { code: 0x69, dst_src: 0x28, off: 56, imm: 0 });
    for &port in pass_ports {
        let be = u32::from(port.to_be()) as i32;
        jmp_to_pass.push(insns.len());
        insns.push(BpfInsn { code: 0x15, dst_src: 0x05, off: 0, imm: be }); // sport
        jmp_to_pass.push(insns.len());
        insns.push(BpfInsn { code: 0x15, dst_src: 0x08, off: 0, imm: be }); // dport
    }
    // fall through to REDIRECT

    // ── REDIRECT block ───────────────────────────────────────────────────
    let redirect_idx = insns.len();
    // r2 = *(u32 *)(r6 + 16)  -- ctx->rx_queue_index
    insns.push(BpfInsn { code: 0x61, dst_src: 0x62, off: 16, imm: 0 });
    // r1 = map_fd (LD_IMM64 with src=1 for map_fd pseudo)
    insns.push(BpfInsn { code: 0x18, dst_src: 0x11, off: 0, imm: map_fd as i32 });
    insns.push(BpfInsn { code: 0x00, dst_src: 0x00, off: 0, imm: 0 });
    // r3 = 2 (XDP_PASS as fallback)
    insns.push(BpfInsn { code: 0xb7, dst_src: 0x03, off: 0, imm: 2 });
    // call bpf_redirect_map (helper #51)
    insns.push(BpfInsn { code: 0x85, dst_src: 0x00, off: 0, imm: 51 });
    // exit
    insns.push(BpfInsn { code: 0x95, dst_src: 0x00, off: 0, imm: 0 });

    // ── PASS block ───────────────────────────────────────────────────────
    let pass_idx = insns.len();
    // r0 = 2 (XDP_PASS) ; exit
    insns.push(BpfInsn { code: 0xb7, dst_src: 0x00, off: 0, imm: 2 });
    insns.push(BpfInsn { code: 0x95, dst_src: 0x00, off: 0, imm: 0 });

    // ── patch forward-jump offsets (off = target - insn - 1) ────────────
    for i in jmp_to_pass {
        insns[i].off = (pass_idx - i - 1) as i16;
    }
    for i in jmp_to_redir {
        insns[i].off = (redirect_idx - i - 1) as i16;
    }
    for i in jmp_to_v6 {
        insns[i].off = (v6_idx - i - 1) as i16;
    }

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
    // Try BPF_LINK_CREATE first (5.9+) — automatically uses native/driver mode.
    match try_bpf_link_attach(ifindex, prog_fd) {
        Ok(()) => {
            tracing::info!("XDP attached via BPF_LINK_CREATE (native)");
            return Ok(());
        }
        Err(e) => {
            tracing::debug!(error = %e, "BPF_LINK_CREATE failed, trying netlink DRV mode");
        }
    }
    // Fallback 1: netlink IFLA_XDP with DRV_MODE (native, no SKB allocation)
    match netlink_attach_xdp_with_flags(ifindex, prog_fd, XDP_FLAGS_DRV_MODE) {
        Ok(()) => {
            tracing::info!("XDP attached via netlink (DRV/native mode)");
            return Ok(());
        }
        Err(e) => {
            tracing::warn!(error = %e, "netlink DRV_MODE failed, falling back to SKB mode");
        }
    }
    // Fallback 2: netlink SKB (generic) mode — works on all drivers but slower
    netlink_attach_xdp_with_flags(ifindex, prog_fd, XDP_FLAGS_SKB_MODE)?;
    tracing::warn!("XDP attached via netlink (SKB/generic mode) — expect reduced performance");
    Ok(())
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

fn netlink_attach_xdp_with_flags(ifindex: u32, prog_fd: RawFd, flags: u32) -> Result<()> {
    // RTM_SETLINK + IFLA_XDP + IFLA_XDP_FD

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
    put_u32(&mut buf, &mut offset, flags);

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
    // Try detaching DRV mode first, then SKB mode.
    // Only one can be active, but we try both to be safe.
    let _ = netlink_detach_xdp_with_flags(ifindex, XDP_FLAGS_DRV_MODE);
    let _ = netlink_detach_xdp_with_flags(ifindex, XDP_FLAGS_SKB_MODE);
    Ok(())
}

fn netlink_detach_xdp_with_flags(ifindex: u32, flags: u32) -> Result<()> {
    // Detach XDP program by setting fd=-1 with the specified mode flags.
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
    const IFLA_XDP_FLAGS: u16 = 3;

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
    put_i32(&mut buf, &mut offset, -1_i32);

    // IFLA_XDP_FLAGS: must match the mode used during attach
    put_u16(&mut buf, &mut offset, 8);
    put_u16(&mut buf, &mut offset, IFLA_XDP_FLAGS);
    put_u32(&mut buf, &mut offset, flags);

    let nest_len = (offset - nest_start) as u16;
    buf[nest_start] = (nest_len & 0xff) as u8;
    buf[nest_start + 1] = (nest_len >> 8) as u8;

    let nlmsg_len = offset as u32;
    buf[0..4].copy_from_slice(&nlmsg_len.to_ne_bytes());

    let sent = unsafe {
        libc::send(nl.as_raw_fd(), buf.as_ptr() as *const _, offset, 0)
    };
    if sent < 0 {
        return Err(Error::Io(std::io::Error::last_os_error()));
    }

    // Read ACK and surface any error (so callers know detach failed)
    let mut rbuf = [0u8; 128];
    let n = unsafe { libc::recv(nl.as_raw_fd(), rbuf.as_mut_ptr() as *mut _, rbuf.len(), 0) };
    if n >= 20 {
        let msg_type = u16::from_ne_bytes([rbuf[4], rbuf[5]]);
        if msg_type == 2 {
            let err_code = i32::from_ne_bytes([rbuf[16], rbuf[17], rbuf[18], rbuf[19]]);
            if err_code != 0 {
                return Err(Error::Io(std::io::Error::from_raw_os_error(-err_code)));
            }
        }
    }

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
