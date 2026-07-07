//! Out-of-band heartbeat shared memory.
//!
//! Each capture worker creates a small SHM file (`cap-w{N}.hb`) containing
//! cumulative counters updated atomically every heartbeat interval. The Go
//! agent polls these files on a timer — completely bypassing the data ring
//! so heartbeats are never blocked by packet backpressure.
//!
//! Layout (128 bytes, cache-line aligned):
//!   [magic:u32 | version:u32 | worker_id:u32 | _pad:u32 |
//!    rx_packets:u64 | rx_bytes:u64 | ipc_pushed:u64 | ipc_drops:u64 |
//!    flow_count:u64 | seq:u64 | _reserved:48B ]
//!
//! `seq` is a monotonically incrementing counter that the writer bumps on
//! every update so the reader can detect whether the values are fresh.

use std::fs::OpenOptions;
use std::os::fd::AsRawFd;
use std::os::unix::fs::OpenOptionsExt;
use std::path::{Path, PathBuf};
use std::sync::atomic::{AtomicU32, AtomicU64, Ordering};

use crate::error::{Error, Result};

pub const HB_SHM_MAGIC: u32 = 0x5347_4842; // "SGHB"
pub const HB_SHM_VERSION: u32 = 1;
const HB_SHM_SIZE: usize = 128; // one cache line pair

#[repr(C, align(64))]
struct HeartbeatShmLayout {
    magic: AtomicU32,
    version: AtomicU32,
    worker_id: AtomicU32,
    _pad: u32,

    rx_packets: AtomicU64,
    rx_bytes: AtomicU64,
    ipc_pushed: AtomicU64,
    ipc_drops: AtomicU64,
    flow_count: AtomicU64,
    /// Monotonic sequence — bumped on every write so the reader can detect
    /// freshness without comparing all fields.
    seq: AtomicU64,
}

pub struct HeartbeatShmWriter {
    ptr: *mut HeartbeatShmLayout,
    map: *mut u8,
    map_len: usize,
    path: PathBuf,
    _file: std::fs::File,
}

// Worker-exclusive, safe to send across threads.
unsafe impl Send for HeartbeatShmWriter {}

impl HeartbeatShmWriter {
    /// Create (or reopen) the heartbeat SHM file for `worker_id`.
    pub fn create(shm_dir: &Path, worker_id: u32) -> Result<Self> {
        let path = shm_dir.join(format!("cap-w{worker_id}.hb"));

        let file = OpenOptions::new()
            .read(true)
            .write(true)
            .create(true)
            .truncate(false)
            .mode(0o600)
            .open(&path)?;
        file.set_len(HB_SHM_SIZE as u64)?;

        let map = unsafe {
            libc::mmap(
                std::ptr::null_mut(),
                HB_SHM_SIZE,
                libc::PROT_READ | libc::PROT_WRITE,
                libc::MAP_SHARED,
                file.as_raw_fd(),
                0,
            )
        };
        if map == libc::MAP_FAILED {
            return Err(Error::Io(std::io::Error::last_os_error()));
        }

        let ptr = map as *mut HeartbeatShmLayout;
        unsafe {
            (*ptr).magic.store(HB_SHM_MAGIC, Ordering::Relaxed);
            (*ptr).version.store(HB_SHM_VERSION, Ordering::Relaxed);
            (*ptr).worker_id.store(worker_id, Ordering::Relaxed);
            (*ptr).rx_packets.store(0, Ordering::Relaxed);
            (*ptr).rx_bytes.store(0, Ordering::Relaxed);
            (*ptr).ipc_pushed.store(0, Ordering::Relaxed);
            (*ptr).ipc_drops.store(0, Ordering::Relaxed);
            (*ptr).flow_count.store(0, Ordering::Relaxed);
            (*ptr).seq.store(0, Ordering::Release);
        }

        Ok(Self {
            ptr,
            map: map as *mut u8,
            map_len: HB_SHM_SIZE,
            path,
            _file: file,
        })
    }

    /// Update all counters atomically (from the writer's perspective).
    /// The `seq` bump at the end with Release ordering ensures the reader
    /// sees consistent values when it observes the new seq.
    #[inline]
    pub fn update(
        &self,
        rx_packets: u64,
        rx_bytes: u64,
        ipc_pushed: u64,
        ipc_drops: u64,
        flow_count: u64,
    ) {
        unsafe {
            (*self.ptr).rx_packets.store(rx_packets, Ordering::Relaxed);
            (*self.ptr).rx_bytes.store(rx_bytes, Ordering::Relaxed);
            (*self.ptr).ipc_pushed.store(ipc_pushed, Ordering::Relaxed);
            (*self.ptr).ipc_drops.store(ipc_drops, Ordering::Relaxed);
            (*self.ptr).flow_count.store(flow_count, Ordering::Relaxed);
            // Release fence: all stores above are visible before seq update.
            (*self.ptr).seq.store(
                (*self.ptr).seq.load(Ordering::Relaxed) + 1,
                Ordering::Release,
            );
        }
    }

    pub fn path(&self) -> &Path {
        &self.path
    }
}

impl Drop for HeartbeatShmWriter {
    fn drop(&mut self) {
        unsafe {
            libc::munmap(self.map as *mut _, self.map_len);
        }
    }
}
