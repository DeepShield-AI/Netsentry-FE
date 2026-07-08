//! C FFI exports for Phase 6: Agent-Embedded Capture.
//!
//! When built with `crate-type = ["staticlib"]`, these functions are exported
//! as C symbols that the Go agent links against. The Go side registers
//! callback function pointers via `netsentry_capture_register_callbacks`,
//! then starts capture with `netsentry_capture_start`. Each worker thread
//! calls the registered callbacks directly — zero IPC.
//!
//! Build: `cargo build --release --features embedded` produces libcapture.a

#![allow(dead_code)]

use std::ffi::CStr;
use std::os::raw::c_char;
use std::sync::atomic::{AtomicBool, Ordering};
use std::sync::OnceLock;

/// Callback function pointer types matching the C header.
type OnPacketFn = unsafe extern "C" fn(
    *const u8, *const u8,       // src_ip, dst_ip
    u16, u16,                    // src_port, dst_port
    u8, u8,                      // protocol, is_v6
    u64, u32,                    // ts_ns, orig_len
    u16, u16,                    // master_proto, app_proto
    u16, u64,                    // category, ndpi_risk
    *const u8, u32,              // payload, payload_len
);

type OnFlowFn = unsafe extern "C" fn(
    *const u8, *const u8,       // src_ip, dst_ip
    u16, u16,                    // src_port, dst_port
    u8, u8,                      // protocol, is_v6
    u64, u64,                    // packets, bytes
    u64, u64,                    // first_seen_ns, last_seen_ns
    u16, u16,                    // master_proto, app_proto
    u16, u64,                    // category, ndpi_risk
    *const c_char, u32,          // host, host_len
);

type OnHeartbeatFn = unsafe extern "C" fn(
    u32,                         // worker_id
    u64, u64,                    // rx_packets, rx_bytes
    u64, u64,                    // ipc_pushed, ipc_drops
    u64,                         // flow_count
);

/// Registered callbacks (set once, read from worker threads).
struct Callbacks {
    on_packet: OnPacketFn,
    on_flow: OnFlowFn,
    on_heartbeat: OnHeartbeatFn,
}

// SAFETY: Callbacks contain function pointers that are Send+Sync by nature
// (they point to Go exported functions which are thread-safe).
unsafe impl Send for Callbacks {}
unsafe impl Sync for Callbacks {}

static CALLBACKS: OnceLock<Callbacks> = OnceLock::new();
static RUNNING: AtomicBool = AtomicBool::new(false);

/// Register Go callback functions. Must be called before start.
#[no_mangle]
pub extern "C" fn netsentry_capture_register_callbacks(
    on_packet: OnPacketFn,
    on_flow: OnFlowFn,
    on_heartbeat: OnHeartbeatFn,
) {
    let _ = CALLBACKS.set(Callbacks {
        on_packet,
        on_flow,
        on_heartbeat,
    });
}

/// Initialize the capture engine. Returns an opaque handle (or null on failure).
#[no_mangle]
pub extern "C" fn netsentry_capture_init(config_path: *const c_char) -> *mut () {
    if config_path.is_null() {
        return std::ptr::null_mut();
    }
    let _path = unsafe { CStr::from_ptr(config_path) };
    // TODO: parse config, create engine state, return boxed pointer.
    // For now, return a non-null sentinel to indicate success.
    Box::into_raw(Box::new(())) as *mut ()
}

/// Start capture (blocking). Returns 0 on success.
#[no_mangle]
pub extern "C" fn netsentry_capture_start(_handle: *mut ()) -> i32 {
    if CALLBACKS.get().is_none() {
        return -1; // Callbacks not registered.
    }
    RUNNING.store(true, Ordering::SeqCst);

    // TODO: spawn worker threads, open AF_PACKET sockets, run packet loop.
    // Workers call invoke_on_packet / invoke_on_flow / invoke_on_heartbeat.

    // Block until stop is called.
    while RUNNING.load(Ordering::SeqCst) {
        std::thread::sleep(std::time::Duration::from_millis(100));
    }
    0
}

/// Stop capture.
#[no_mangle]
pub extern "C" fn netsentry_capture_stop(_handle: *mut ()) {
    RUNNING.store(false, Ordering::SeqCst);
    // TODO: join worker threads, clean up.
}

// ─── Internal: invoke callbacks from worker threads ─────────────────────────

/// Called by worker threads for each captured packet.
#[inline]
pub fn invoke_on_packet(
    src_ip: &[u8; 16], dst_ip: &[u8; 16],
    src_port: u16, dst_port: u16,
    protocol: u8, is_v6: bool,
    ts_ns: u64, orig_len: u32,
    master_proto: u16, app_proto: u16,
    category: u16, ndpi_risk: u64,
    payload: &[u8],
) {
    if let Some(cb) = CALLBACKS.get() {
        unsafe {
            (cb.on_packet)(
                src_ip.as_ptr(), dst_ip.as_ptr(),
                src_port, dst_port,
                protocol, is_v6 as u8,
                ts_ns, orig_len,
                master_proto, app_proto,
                category, ndpi_risk,
                payload.as_ptr(), payload.len() as u32,
            );
        }
    }
}

/// Called by worker threads for each flow snapshot.
#[inline]
pub fn invoke_on_flow(
    src_ip: &[u8; 16], dst_ip: &[u8; 16],
    src_port: u16, dst_port: u16,
    protocol: u8, is_v6: bool,
    packets: u64, bytes: u64,
    first_seen_ns: u64, last_seen_ns: u64,
    master_proto: u16, app_proto: u16,
    category: u16, ndpi_risk: u64,
    host: &[u8],
) {
    if let Some(cb) = CALLBACKS.get() {
        unsafe {
            (cb.on_flow)(
                src_ip.as_ptr(), dst_ip.as_ptr(),
                src_port, dst_port,
                protocol, is_v6 as u8,
                packets, bytes,
                first_seen_ns, last_seen_ns,
                master_proto, app_proto,
                category, ndpi_risk,
                host.as_ptr() as *const c_char, host.len() as u32,
            );
        }
    }
}

/// Called once per second per worker.
#[inline]
pub fn invoke_on_heartbeat(
    worker_id: u32,
    rx_packets: u64, rx_bytes: u64,
    ipc_pushed: u64, ipc_drops: u64,
    flow_count: u64,
) {
    if let Some(cb) = CALLBACKS.get() {
        unsafe {
            (cb.on_heartbeat)(
                worker_id,
                rx_packets, rx_bytes,
                ipc_pushed, ipc_drops,
                flow_count,
            );
        }
    }
}
