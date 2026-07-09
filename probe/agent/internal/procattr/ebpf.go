//go:build linux

package procattr

// EBPFAttributor uses eBPF tracepoints to track socket→PID mappings in
// real-time. It replaces the /proc polling approach with sub-microsecond
// accuracy, capturing even short-lived connections that /proc polling misses.
//
// Architecture:
//   Kernel tracepoints → BPF programs → sock_pid_map (LRU hash)
//   Go userspace reads the map on Lookup() — no periodic polling needed.
//
// Falls back to /proc-based Attributor if eBPF loading fails.

import (
	"errors"
	"fmt"
	"log"
	"sync"

	"github.com/cilium/ebpf"
	"github.com/cilium/ebpf/link"
	"github.com/cilium/ebpf/rlimit"
)

// EBPFAttributor provides real-time socket→process attribution via eBPF.
type EBPFAttributor struct {
	objs  *sockTraceObjects
	links []link.Link
	mu    sync.RWMutex
	alive bool
}

// NewEBPF creates and starts the eBPF-based attributor. Returns an error if
// the kernel doesn't support the required features (BTF, tracepoints, kprobes).
// Caller should fall back to /proc-based Attributor on error.
func NewEBPF() (*EBPFAttributor, error) {
	// Remove memlock rlimit for kernels < 5.11.
	if err := rlimit.RemoveMemlock(); err != nil {
		return nil, fmt.Errorf("ebpf procattr: remove memlock: %w", err)
	}

	var objs sockTraceObjects
	opts := &ebpf.CollectionOptions{
		Programs: ebpf.ProgramOptions{
			LogLevel: ebpf.LogLevelInstruction,
		},
	}

	if err := loadSockTraceObjects(&objs, opts); err != nil {
		return nil, fmt.Errorf("ebpf procattr: load objects: %w", err)
	}

	ea := &EBPFAttributor{
		objs:  &objs,
		alive: true,
	}

	// Attach programs. Collect links for cleanup.
	var attachErr error

	// 1. tracepoint/sock/inet_sock_set_state (TCP state transitions)
	if l, err := link.Tracepoint("sock", "inet_sock_set_state", objs.TraceInetSockSetState, nil); err == nil {
		ea.links = append(ea.links, l)
	} else {
		attachErr = errors.Join(attachErr, fmt.Errorf("tracepoint inet_sock_set_state: %w", err))
	}

	// 2. kprobe/inet_bind (server listen sockets)
	if l, err := link.Kprobe("inet_bind", objs.TraceInetBind, nil); err == nil {
		ea.links = append(ea.links, l)
	} else {
		// Non-fatal: some kernels rename this. Try __inet_bind.
		if l2, err2 := link.Kprobe("__inet_bind", objs.TraceInetBind, nil); err2 == nil {
			ea.links = append(ea.links, l2)
		} else {
			attachErr = errors.Join(attachErr, fmt.Errorf("kprobe inet_bind: %w", err))
		}
	}

	// 3. kprobe/udp_sendmsg (UDP client)
	if l, err := link.Kprobe("udp_sendmsg", objs.TraceUdpSendmsg, nil); err == nil {
		ea.links = append(ea.links, l)
	} else {
		attachErr = errors.Join(attachErr, fmt.Errorf("kprobe udp_sendmsg: %w", err))
	}

	// 4. kprobe/udpv6_sendmsg (UDP IPv6)
	if l, err := link.Kprobe("udpv6_sendmsg", objs.TraceUdpv6Sendmsg, nil); err == nil {
		ea.links = append(ea.links, l)
	} else {
		// Non-fatal: IPv6 UDP tracing is optional.
		log.Printf("ebpf procattr: udpv6_sendmsg kprobe unavailable: %v", err)
	}

	// If no links attached at all, fail.
	if len(ea.links) == 0 {
		objs.Close()
		return nil, fmt.Errorf("ebpf procattr: no probes attached: %w", attachErr)
	}

	if attachErr != nil {
		log.Printf("ebpf procattr: partial attach (some probes unavailable): %v", attachErr)
	}

	return ea, nil
}

// Lookup returns the process info for a local port (IPv4).
func (ea *EBPFAttributor) Lookup(localPort uint16) (ProcEntry, bool) {
	return ea.lookup(localPort, 0)
}

// Lookup6 returns the process info for a local port (IPv6).
func (ea *EBPFAttributor) Lookup6(localPort uint16) (ProcEntry, bool) {
	return ea.lookup(localPort, 1)
}

func (ea *EBPFAttributor) lookup(localPort uint16, isV6 uint8) (ProcEntry, bool) {
	ea.mu.RLock()
	defer ea.mu.RUnlock()
	if !ea.alive {
		return ProcEntry{}, false
	}

	// Try TCP first, then UDP.
	for _, proto := range []uint8{6, 17} {
		key := sockTraceSockKey{
			Protocol:  proto,
			IsV6:      isV6,
			LocalPort: localPort,
		}

		var val sockTraceSockInfo
		if err := ea.objs.SockPidMap.Lookup(&key, &val); err == nil {
			comm := commToString(val.Comm)
			return ProcEntry{
				PID:  int32(val.Pid),
				Name: comm,
				Exe:  "", // eBPF only gives us comm; exe resolved lazily if needed.
			}, true
		}
	}

	return ProcEntry{}, false
}

// LookupProto returns process info for a specific protocol + port.
func (ea *EBPFAttributor) LookupProto(protocol uint8, localPort uint16, isV6 bool) (ProcEntry, bool) {
	ea.mu.RLock()
	defer ea.mu.RUnlock()
	if !ea.alive {
		return ProcEntry{}, false
	}

	v6 := uint8(0)
	if isV6 {
		v6 = 1
	}
	key := sockTraceSockKey{
		Protocol:  protocol,
		IsV6:      v6,
		LocalPort: localPort,
	}

	var val sockTraceSockInfo
	if err := ea.objs.SockPidMap.Lookup(&key, &val); err == nil {
		return ProcEntry{
			PID:  int32(val.Pid),
			Name: commToString(val.Comm),
		}, true
	}
	return ProcEntry{}, false
}

// Stats returns the approximate number of entries in the BPF map.
func (ea *EBPFAttributor) Stats() int {
	ea.mu.RLock()
	defer ea.mu.RUnlock()
	if !ea.alive {
		return 0
	}

	var (
		key sockTraceSockKey
		cnt int
	)
	iter := ea.objs.SockPidMap.Iterate()
	var val sockTraceSockInfo
	for iter.Next(&key, &val) {
		cnt++
	}
	return cnt
}

// Close detaches all eBPF programs and releases resources.
func (ea *EBPFAttributor) Close() error {
	ea.mu.Lock()
	defer ea.mu.Unlock()
	ea.alive = false

	var errs error
	for _, l := range ea.links {
		if err := l.Close(); err != nil {
			errs = errors.Join(errs, err)
		}
	}
	ea.links = nil

	if ea.objs != nil {
		if err := ea.objs.Close(); err != nil {
			errs = errors.Join(errs, err)
		}
		ea.objs = nil
	}
	return errs
}

// commToString converts the BPF comm field (int8 array) to a Go string.
func commToString(comm [16]int8) string {
	buf := make([]byte, 0, 16)
	for _, c := range comm {
		if c == 0 {
			break
		}
		buf = append(buf, byte(c))
	}
	return string(buf)
}
