// NetSentry Capture — C FFI Header (Phase 6: Agent Embedded Capture)
//
// This header defines the public API for embedding the Rust capture engine
// into the Go agent process via cgo. The Go agent links against
// libcapture.a (staticlib) and registers callback functions that receive
// packets and flow snapshots directly — zero IPC overhead.
//
// Thread safety:
//   - netsentry_capture_init / start / stop: NOT thread-safe (call from main)
//   - Callbacks are called from capture worker threads (one per CPU core)
//   - Callback implementations MUST be thread-safe

#ifndef NETSENTRY_CAPTURE_H
#define NETSENTRY_CAPTURE_H

#include <stdint.h>
#include <stddef.h>

#ifdef __cplusplus
extern "C" {
#endif

// Opaque handle to the capture engine instance.
typedef void* NetsentriCaptureHandle;

// Callback: invoked for every packet captured.
// src_ip/dst_ip: 16-byte IP (IPv4 uses first 4 bytes, rest zero).
// payload: raw packet bytes from L3 onwards. Valid only during callback.
typedef void (*netsentry_on_packet_fn)(
    const uint8_t* src_ip, const uint8_t* dst_ip,
    uint16_t src_port, uint16_t dst_port,
    uint8_t protocol, uint8_t is_v6,
    uint64_t ts_ns, uint32_t orig_len,
    uint16_t master_proto, uint16_t app_proto,
    uint16_t category, uint64_t ndpi_risk,
    const uint8_t* payload, uint32_t payload_len
);

// Callback: invoked for every flow snapshot (periodic + on flow expiry).
// host: NUL-terminated hostname (DNS/SNI/HTTP Host). May be NULL.
typedef void (*netsentry_on_flow_fn)(
    const uint8_t* src_ip, const uint8_t* dst_ip,
    uint16_t src_port, uint16_t dst_port,
    uint8_t protocol, uint8_t is_v6,
    uint64_t packets, uint64_t bytes,
    uint64_t first_seen_ns, uint64_t last_seen_ns,
    uint16_t master_proto, uint16_t app_proto,
    uint16_t category, uint64_t ndpi_risk,
    const char* host, uint32_t host_len
);

// Callback: invoked once per second per worker (health/stats).
typedef void (*netsentry_on_heartbeat_fn)(
    uint32_t worker_id,
    uint64_t rx_packets, uint64_t rx_bytes,
    uint64_t ipc_pushed, uint64_t ipc_drops,
    uint64_t flow_count
);

// Initialize the capture engine. Returns NULL on failure.
// config_path: path to capture TOML config file.
NetsentriCaptureHandle netsentry_capture_init(const char* config_path);

// Register callback functions. Must be called before start().
void netsentry_capture_register_callbacks(
    netsentry_on_packet_fn on_packet,
    netsentry_on_flow_fn on_flow,
    netsentry_on_heartbeat_fn on_heartbeat
);

// Start capture. Blocks until stop() is called. Returns 0 on success.
int netsentry_capture_start(NetsentriCaptureHandle handle);

// Stop capture. Safe to call from any thread (signal handler safe).
void netsentry_capture_stop(NetsentriCaptureHandle handle);

#ifdef __cplusplus
}
#endif

#endif // NETSENTRY_CAPTURE_H
