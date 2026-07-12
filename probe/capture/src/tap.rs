//! TAP device writer — mirrors received packets to a TAP interface for Suricata.
//!
//! Architecture:
//!   netsentry-capture (AF_XDP) → write raw Ethernet frames → TAP fd
//!   Suricata AF_PACKET workers → monitor TAP interface → full multi-threaded IDS
//!
//! The TAP device is created at startup (if enabled) and brought UP.
//! Each worker writes frames via a cloned fd (O_NONBLOCK to avoid stalling
//! the hot path if the consumer is slow).

use std::io;
use std::os::fd::{AsRawFd, FromRawFd, OwnedFd, RawFd};

/// IFF_TAP | IFF_NO_PI: raw Ethernet frames, no extra 4-byte header.
const IFF_TAP: libc::c_short = 0x0002;
const IFF_NO_PI: libc::c_short = 0x1000;

/// ioctl request codes (Linux).
const TUNSETIFF: libc::c_ulong = 0x400454ca;

/// A non-blocking TAP writer. Clone-safe: each worker gets its own fd via dup().
#[derive(Debug)]
pub struct TapWriter {
    fd: OwnedFd,
    name: String,
}

impl TapWriter {
    /// Create (or open) a TAP device with the given name.
    /// The device is set to O_NONBLOCK and brought UP with MTU 9000.
    pub fn create(name: &str) -> io::Result<Self> {
        // Open /dev/net/tun
        let fd = unsafe {
            let raw = libc::open(
                b"/dev/net/tun\0".as_ptr() as *const libc::c_char,
                libc::O_RDWR | libc::O_NONBLOCK,
            );
            if raw < 0 {
                return Err(io::Error::last_os_error());
            }
            OwnedFd::from_raw_fd(raw)
        };

        // Prepare ifreq
        let mut ifr = IfReq::zeroed();
        let name_bytes = name.as_bytes();
        let n = name_bytes.len().min(libc::IFNAMSIZ - 1);
        ifr.ifr_name[..n].copy_from_slice(&name_bytes[..n]);
        ifr.set_flags(IFF_TAP | IFF_NO_PI);

        // TUNSETIFF ioctl
        let ret = unsafe { libc::ioctl(fd.as_raw_fd(), TUNSETIFF as _, &mut ifr as *mut IfReq) };
        if ret < 0 {
            return Err(io::Error::last_os_error());
        }

        // Bring the interface UP with large MTU
        Self::bring_up(name)?;

        Ok(Self {
            fd,
            name: name.to_string(),
        })
    }

    /// Duplicate the fd for use in another thread (each worker gets its own).
    pub fn try_clone(&self) -> io::Result<Self> {
        let new_fd = unsafe {
            let raw = libc::dup(self.fd.as_raw_fd());
            if raw < 0 {
                return Err(io::Error::last_os_error());
            }
            // Set non-blocking on the dup'd fd too
            libc::fcntl(raw, libc::F_SETFL, libc::O_NONBLOCK);
            OwnedFd::from_raw_fd(raw)
        };
        Ok(Self {
            fd: new_fd,
            name: self.name.clone(),
        })
    }

    /// Write a raw Ethernet frame. Returns bytes written or EAGAIN (silently dropped).
    #[inline]
    pub fn write_frame(&self, data: &[u8]) -> usize {
        if data.is_empty() {
            return 0;
        }
        let ret = unsafe {
            libc::write(self.fd.as_raw_fd(), data.as_ptr() as *const _, data.len())
        };
        if ret < 0 {
            // EAGAIN/EWOULDBLOCK is expected under load — just drop silently.
            0
        } else {
            ret as usize
        }
    }

    /// Get the raw fd (for metrics/diagnostics).
    pub fn raw_fd(&self) -> RawFd {
        self.fd.as_raw_fd()
    }

    /// Device name.
    pub fn name(&self) -> &str {
        &self.name
    }

    /// Bring interface UP with MTU 9000 using socket ioctls.
    fn bring_up(name: &str) -> io::Result<()> {
        let sock = unsafe { libc::socket(libc::AF_INET, libc::SOCK_DGRAM, 0) };
        if sock < 0 {
            return Err(io::Error::last_os_error());
        }

        let mut ifr = IfReq::zeroed();
        let n = name.as_bytes().len().min(libc::IFNAMSIZ - 1);
        ifr.ifr_name[..n].copy_from_slice(&name.as_bytes()[..n]);

        // Set MTU to 9000 (jumbo frames)
        ifr.set_mtu(9000);
        unsafe {
            if libc::ioctl(sock, libc::SIOCSIFMTU as _, &mut ifr as *mut IfReq) < 0 {
                let e = io::Error::last_os_error();
                libc::close(sock);
                return Err(e);
            }
        }

        // Get current flags (zero union first since MTU was written there)
        ifr.ifr_union = [0u8; 24];
        unsafe {
            if libc::ioctl(sock, libc::SIOCGIFFLAGS as _, &mut ifr as *mut IfReq) < 0 {
                let e = io::Error::last_os_error();
                libc::close(sock);
                return Err(e);
            }
        }

        // Set IFF_UP | IFF_RUNNING
        let flags = ifr.get_flags() | (libc::IFF_UP | libc::IFF_RUNNING) as libc::c_short;
        ifr.set_flags(flags);
        unsafe {
            if libc::ioctl(sock, libc::SIOCSIFFLAGS as _, &mut ifr as *mut IfReq) < 0 {
                let e = io::Error::last_os_error();
                libc::close(sock);
                return Err(e);
            }
            libc::close(sock);
        }

        Ok(())
    }
}

/// Minimal ifreq representation for ioctl calls.
/// The real `struct ifreq` is { char[IFNAMSIZ]; union[24 bytes] }.
/// We represent the union as raw bytes and write fields manually.
#[repr(C)]
struct IfReq {
    ifr_name: [u8; libc::IFNAMSIZ],
    ifr_union: [u8; 24],
}

impl IfReq {
    fn zeroed() -> Self {
        unsafe { std::mem::zeroed() }
    }

    /// Set ifr_flags (c_short at union offset 0).
    #[allow(dead_code)]
    fn set_flags(&mut self, flags: libc::c_short) {
        self.ifr_union[..2].copy_from_slice(&flags.to_ne_bytes());
    }

    /// Get ifr_flags (c_short at union offset 0).
    fn get_flags(&self) -> libc::c_short {
        libc::c_short::from_ne_bytes([self.ifr_union[0], self.ifr_union[1]])
    }

    /// Set ifr_mtu (c_int at union offset 0).
    fn set_mtu(&mut self, mtu: libc::c_int) {
        self.ifr_union[..4].copy_from_slice(&mtu.to_ne_bytes());
    }
}
