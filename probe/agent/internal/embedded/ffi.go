// Package embedded implements Phase 6: Agent-Embedded Capture via cgo + Rust FFI.
//
// Architecture:
//   Go agent ← cgo → Rust capture (same process, zero IPC)
//
// Instead of SHM ring IPC (30ns/pkt overhead), the Rust capture library
// calls directly into Go callbacks via C function pointers registered at
// init time. This eliminates:
//   - Ring buffer allocation + mmap setup
//   - Frame encode/decode (zero serialization)
//   - Cache-line ping-pong between producer/consumer
//   - Eventfd/epoll overhead
//
// Trade-offs:
//   - Loss of process isolation (crash in either = whole process dies)
//   - Go GC STW can pause Rust capture threads
//   - Complex build: requires cgo + Rust staticlib linking
//   - Only worthwhile at 40G+ where IPC becomes the bottleneck
//
// Build:
//   CGO_ENABLED=1 go build -tags embedded_capture ./cmd/agent
//
// The Rust capture is compiled as a C static library (staticlib) and linked
// via #cgo LDFLAGS. The Rust side exposes:
//   - netsentry_capture_init(config_path) → handle
//   - netsentry_capture_start(handle) → error
//   - netsentry_capture_stop(handle)
//   - netsentry_capture_register_callbacks(on_packet, on_flow, on_heartbeat)

//go:build embedded_capture

package embedded

/*
#cgo LDFLAGS: -L${SRCDIR}/../../../../capture/target/release -lnetsentry_capture -ldl -lpthread -lm
#cgo CFLAGS: -I${SRCDIR}/../../../../capture/include

#include <stdint.h>
#include <stddef.h>
#include <stdlib.h>

// Opaque handle returned by netsentry_capture_init.
typedef void* CaptureHandle;

// Callback signatures matching Rust extern "C" fn definitions.
typedef void (*OnPacketFn)(
    const uint8_t* src_ip, const uint8_t* dst_ip,
    uint16_t src_port, uint16_t dst_port,
    uint8_t protocol, uint8_t is_v6,
    uint64_t ts_ns, uint32_t orig_len,
    uint16_t master_proto, uint16_t app_proto,
    uint16_t category, uint64_t ndpi_risk,
    const uint8_t* payload, uint32_t payload_len
);

typedef void (*OnFlowFn)(
    const uint8_t* src_ip, const uint8_t* dst_ip,
    uint16_t src_port, uint16_t dst_port,
    uint8_t protocol, uint8_t is_v6,
    uint64_t packets, uint64_t bytes,
    uint64_t first_seen_ns, uint64_t last_seen_ns,
    uint16_t master_proto, uint16_t app_proto,
    uint16_t category, uint64_t ndpi_risk,
    const char* host, uint32_t host_len
);

typedef void (*OnHeartbeatFn)(
    uint32_t worker_id,
    uint64_t rx_packets, uint64_t rx_bytes,
    uint64_t ipc_pushed, uint64_t ipc_drops,
    uint64_t flow_count
);

// Rust FFI functions (linked from libcapture.a).
extern CaptureHandle netsentry_capture_init(const char* config_path);
extern int netsentry_capture_start(CaptureHandle h);
extern void netsentry_capture_stop(CaptureHandle h);
extern void netsentry_capture_register_callbacks(
    OnPacketFn on_packet,
    OnFlowFn on_flow,
    OnHeartbeatFn on_heartbeat
);

// Go-exported callbacks (defined in callbacks.go).
extern void goOnPacket(
    const uint8_t* src_ip, const uint8_t* dst_ip,
    uint16_t src_port, uint16_t dst_port,
    uint8_t protocol, uint8_t is_v6,
    uint64_t ts_ns, uint32_t orig_len,
    uint16_t master_proto, uint16_t app_proto,
    uint16_t category, uint64_t ndpi_risk,
    const uint8_t* payload, uint32_t payload_len
);

extern void goOnFlow(
    const uint8_t* src_ip, const uint8_t* dst_ip,
    uint16_t src_port, uint16_t dst_port,
    uint8_t protocol, uint8_t is_v6,
    uint64_t packets, uint64_t bytes,
    uint64_t first_seen_ns, uint64_t last_seen_ns,
    uint16_t master_proto, uint16_t app_proto,
    uint16_t category, uint64_t ndpi_risk,
    const char* host, uint32_t host_len
);

extern void goOnHeartbeat(
    uint32_t worker_id,
    uint64_t rx_packets, uint64_t rx_bytes,
    uint64_t ipc_pushed, uint64_t ipc_drops,
    uint64_t flow_count
);

static inline void register_go_callbacks() {
    netsentry_capture_register_callbacks(
        (OnPacketFn)goOnPacket,
        (OnFlowFn)goOnFlow,
        (OnHeartbeatFn)goOnHeartbeat
    );
}
*/
import "C"

import (
	"fmt"
	"unsafe"
)

// CaptureEngine wraps the Rust capture library loaded in-process.
type CaptureEngine struct {
	handle C.CaptureHandle
}

// Init loads the Rust capture engine with the given config file path.
// Must be called before Start().
func Init(configPath string) (*CaptureEngine, error) {
	cpath := C.CString(configPath)
	defer C.free(unsafe.Pointer(cpath))

	h := C.netsentry_capture_init(cpath)
	if h == nil {
		return nil, fmt.Errorf("embedded: capture init failed (check config at %s)", configPath)
	}
	return &CaptureEngine{handle: h}, nil
}

// RegisterCallbacks wires Go callback functions to the Rust capture engine.
// Must be called after Init() and before Start().
func (e *CaptureEngine) RegisterCallbacks() {
	C.register_go_callbacks()
}

// Start begins packet capture. Blocks until Stop() is called or an error occurs.
func (e *CaptureEngine) Start() error {
	rc := C.netsentry_capture_start(e.handle)
	if rc != 0 {
		return fmt.Errorf("embedded: capture start failed (rc=%d)", int(rc))
	}
	return nil
}

// Stop halts the capture engine and releases resources.
func (e *CaptureEngine) Stop() {
	if e.handle != nil {
		C.netsentry_capture_stop(e.handle)
		e.handle = nil
	}
}
