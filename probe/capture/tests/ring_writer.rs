//! IpcWriter SPSC ring behavior tests.
//!
//! These tests open a temp ring file, push known payloads, and verify the
//! producer-side semantics by reading the SHM bytes directly via a second
//! mmap (simulating the consumer view).

use std::fs::OpenOptions;
use std::os::fd::AsRawFd;
use std::path::PathBuf;
use std::sync::atomic::{AtomicU64, Ordering};

use siteguard_capture::ipc::IpcWriter;

// Header layout — mirror of the (private) Header struct in ipc/ring.rs.
// Same values are duplicated in probe/agent/internal/ipc/wire.go.
const RING_HEADER_SIZE: usize = 256;
const OFF_MAGIC: usize = 0;
const OFF_VERSION: usize = 4;
const OFF_CAPACITY: usize = 8;
const OFF_SLOT_SIZE: usize = 12;
const OFF_WRITE_IDX: usize = 64;
const OFF_READ_IDX: usize = 128;
const OFF_DROP_COUNT: usize = 192;

const RING_MAGIC: u32 = 0x5347_5247; // "SGRG"

/// Helper: mmap a ring file as a read-only consumer view.
struct ConsumerView {
    map: *mut u8,
    len: usize,
}
impl ConsumerView {
    fn open(path: &PathBuf) -> Self {
        let f = OpenOptions::new().read(true).write(true).open(path).unwrap();
        let len = f.metadata().unwrap().len() as usize;
        let map = unsafe {
            libc::mmap(
                std::ptr::null_mut(),
                len,
                libc::PROT_READ | libc::PROT_WRITE,
                libc::MAP_SHARED,
                f.as_raw_fd(),
                0,
            )
        };
        assert!(map != libc::MAP_FAILED);
        Self { map: map as *mut u8, len }
    }
    fn u32_at(&self, off: usize) -> u32 {
        unsafe { std::ptr::read_unaligned(self.map.add(off) as *const u32) }
    }
    fn atomic_u64_at(&self, off: usize) -> u64 {
        unsafe { (*(self.map.add(off) as *const AtomicU64)).load(Ordering::Acquire) }
    }
    fn slot_bytes(&self, slot_idx: usize, slot_size: usize) -> &[u8] {
        let off = RING_HEADER_SIZE + slot_idx * slot_size;
        let len = unsafe { std::ptr::read_unaligned(self.map.add(off) as *const u32) } as usize;
        unsafe { std::slice::from_raw_parts(self.map.add(off + 4), len) }
    }
    /// Simulate consumer commit: bump read_idx so producer can write more.
    fn commit_n(&self, n: u64) {
        let cur = self.atomic_u64_at(OFF_READ_IDX);
        unsafe {
            (*(self.map.add(OFF_READ_IDX) as *const AtomicU64))
                .store(cur + n, Ordering::Release);
        }
    }
}
impl Drop for ConsumerView {
    fn drop(&mut self) {
        unsafe { libc::munmap(self.map as *mut _, self.len) };
    }
}

fn tmp_ring_path(name: &str) -> PathBuf {
    let mut p = std::env::temp_dir();
    p.push(format!("siteguard-ring-test-{}-{}.ring", name, std::process::id()));
    let _ = std::fs::remove_file(&p);
    p
}

// ─── Tests ──────────────────────────────────────────────────────────────

#[test]
fn create_initializes_header() {
    let path = tmp_ring_path("init");
    let w = IpcWriter::create(&path, 16, 128).unwrap();
    drop(w); // unmap, file persists

    let view = ConsumerView::open(&path);
    assert_eq!(view.u32_at(OFF_MAGIC), RING_MAGIC, "magic");
    assert_eq!(view.u32_at(OFF_VERSION), 1, "version");
    assert_eq!(view.u32_at(OFF_CAPACITY), 16, "capacity");
    assert_eq!(view.u32_at(OFF_SLOT_SIZE), 128, "slot_size");
    assert_eq!(view.atomic_u64_at(OFF_WRITE_IDX), 0);
    assert_eq!(view.atomic_u64_at(OFF_READ_IDX), 0);
    assert_eq!(view.atomic_u64_at(OFF_DROP_COUNT), 0);
    let _ = std::fs::remove_file(&path);
}

#[test]
fn try_push_writes_slot_bytes() {
    let path = tmp_ring_path("push");
    let w = IpcWriter::create(&path, 8, 64).unwrap();

    let payload = b"hello-siteguard";
    w.try_push(payload).expect("push should succeed");

    let view = ConsumerView::open(&path);
    assert_eq!(view.atomic_u64_at(OFF_WRITE_IDX), 1, "write_idx advanced");
    assert_eq!(view.slot_bytes(0, 64), payload);
    drop(w);
    let _ = std::fs::remove_file(&path);
}

#[test]
fn ring_full_drops_and_counts() {
    let path = tmp_ring_path("full");
    let cap = 4;
    let w = IpcWriter::create(&path, cap, 64).unwrap();

    // Fill the ring (no consumer reading)
    for i in 0..cap {
        w.try_push(format!("p{}", i).as_bytes()).unwrap();
    }
    assert_eq!(w.drop_count(), 0, "no drops yet");

    // Next 3 pushes must drop (ring full, read_idx never advanced)
    for _ in 0..3 {
        assert!(w.try_push(b"overflow").is_err());
    }
    assert_eq!(w.drop_count(), 3, "should have dropped 3");

    let _ = std::fs::remove_file(&path);
}

#[test]
fn oversized_payload_dropped() {
    let path = tmp_ring_path("oversize");
    let w = IpcWriter::create(&path, 8, 64).unwrap();

    // slot_size=64 → max payload = 60 (4 bytes len prefix)
    let too_big = vec![0u8; 61];
    assert!(w.try_push(&too_big).is_err());
    assert_eq!(w.drop_count(), 1);

    // Exactly the max payload size should succeed
    let just_right = vec![0u8; 60];
    assert!(w.try_push(&just_right).is_ok());
    assert_eq!(w.drop_count(), 1, "drop count unchanged on success");

    let _ = std::fs::remove_file(&path);
}

#[test]
fn rejects_non_power_of_two_capacity() {
    let path = tmp_ring_path("non-pow2");
    let err = IpcWriter::create(&path, 7, 64);
    assert!(err.is_err(), "capacity=7 should be rejected");
    let _ = std::fs::remove_file(&path);
}

#[test]
fn rejects_tiny_slot_size() {
    let path = tmp_ring_path("tiny");
    let err = IpcWriter::create(&path, 8, 32);
    assert!(err.is_err(), "slot_size=32 (<64) should be rejected");
    let _ = std::fs::remove_file(&path);
}

#[test]
fn after_consumer_commit_producer_can_push_more() {
    let path = tmp_ring_path("backpressure");
    let cap = 4;
    let w = IpcWriter::create(&path, cap, 64).unwrap();

    // Fill ring
    for i in 0..cap {
        w.try_push(format!("p{}", i).as_bytes()).unwrap();
    }
    assert!(w.try_push(b"x").is_err());

    // Simulate consumer committing 2 slots
    let view = ConsumerView::open(&path);
    view.commit_n(2);

    // Now 2 more pushes should succeed without dropping
    let dc_before = w.drop_count();
    assert!(w.try_push(b"a").is_ok());
    assert!(w.try_push(b"b").is_ok());
    assert_eq!(w.drop_count(), dc_before, "no new drops after consumer freed slots");

    // Ring full again
    assert!(w.try_push(b"c").is_err());
    assert_eq!(w.drop_count(), dc_before + 1);

    let _ = std::fs::remove_file(&path);
}

#[test]
fn crash_recovery_preserves_drop_count_resets_indices() {
    let path = tmp_ring_path("recovery");

    // First incarnation: push some, trigger drops, then leak the writer.
    {
        let w = IpcWriter::create(&path, 4, 64).unwrap();
        for _ in 0..4 { w.try_push(b"x").unwrap(); }
        // Two drops while consumer is stuck
        assert!(w.try_push(b"y").is_err());
        assert!(w.try_push(b"z").is_err());
        assert_eq!(w.drop_count(), 2);
        // simulate crash: drop writer without informing consumer
    }

    // Second incarnation: reopen
    let w2 = IpcWriter::create(&path, 4, 64).unwrap();
    assert_eq!(w2.drop_count(), 2, "drop_count must survive crash");

    let view = ConsumerView::open(&path);
    assert_eq!(view.atomic_u64_at(OFF_WRITE_IDX), 0, "write_idx reset");
    assert_eq!(view.atomic_u64_at(OFF_READ_IDX), 0, "read_idx reset");
    assert_eq!(view.atomic_u64_at(OFF_DROP_COUNT), 2, "drop_count preserved");

    let _ = std::fs::remove_file(&path);
}
