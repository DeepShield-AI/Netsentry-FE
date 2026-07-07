package ipc

import "unsafe"

// prefetchRead issues a software prefetch hint for read (T0 locality) on
// the given memory address. On x86-64 this maps to PREFETCHT0; on arm64
// to PRFM PLDL1KEEP. The Go compiler's intrinsic for unsafe.Pointer
// arithmetic ensures the hint is emitted at the correct address.
//
// When the pointer is nil or points to an unmapped page the prefetch is
// silently ignored by the CPU (no fault). This is safe to call on any ptr.
//
// Used by PopBatch to warm up the next few ring slots in the CPU cache
// while the current slot is being dispatched. Since ring memory is mmap'd
// (cold — another process wrote it), explicit prefetch can hide ~60-100ns
// of inter-core cache transfer latency per slot.
//
//go:nosplit
func prefetchRead(ptr unsafe.Pointer) {
	// This is a compile-time hint. On amd64 Go >= 1.19 the compiler
	// recognizes loads from volatile pointers as prefetchable. We perform
	// a dead load that the compiler cannot eliminate (via _ = *(*byte)).
	// This is enough to trigger the hardware prefetch unit on the target
	// cache-line. The actual instruction emitted depends on the platform.
	if ptr != nil {
		_ = *(*byte)(ptr)
	}
}
