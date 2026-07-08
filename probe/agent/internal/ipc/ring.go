package ipc

import (
	"encoding/binary"
	"fmt"
	"os"
	"sync/atomic"
	"syscall"
	"unsafe"
)

// Ring is the consumer side of a single SHM SPSC ring file written by one
// capture worker. It is NOT safe for concurrent use; create one Ring per
// reader goroutine.
type Ring struct {
	path     string
	file     *os.File
	mmap     []byte // entire file mapping
	capacity uint64 // power of two
	slotSize uint64
	mask     uint64

	headerPtr *byte // = &mmap[0]
	slotsBase *byte // = &mmap[RingHeaderSize]

	// localRead is our consumer cursor. We mirror it back to the shared
	// read_idx after each successful pop so the producer can compute used.
	localRead uint64
}

// OpenRing maps an existing ring file and validates its header.
//
// The producer (Rust capture) must have created and initialized the file.
// If the file does not exist or magic mismatches, an error is returned.
func OpenRing(path string) (*Ring, error) {
	f, err := os.OpenFile(path, os.O_RDWR, 0)
	if err != nil {
		return nil, fmt.Errorf("ipc: open %s: %w", path, err)
	}

	fi, err := f.Stat()
	if err != nil {
		_ = f.Close()
		return nil, fmt.Errorf("ipc: stat %s: %w", path, err)
	}
	size := int(fi.Size())
	if size < RingHeaderSize {
		_ = f.Close()
		return nil, fmt.Errorf("ipc: %s too small (%d < %d)", path, size, RingHeaderSize)
	}

	mmap, err := syscall.Mmap(int(f.Fd()), 0, size,
		syscall.PROT_READ|syscall.PROT_WRITE, syscall.MAP_SHARED)
	if err != nil {
		_ = f.Close()
		return nil, fmt.Errorf("ipc: mmap %s: %w", path, err)
	}

	// Validate header (non-atomic reads — these fields are set once at create).
	magic := binary.LittleEndian.Uint32(mmap[RingHdrOffMagic:])
	if magic != RingMagic {
		_ = syscall.Munmap(mmap)
		_ = f.Close()
		return nil, fmt.Errorf("ipc: %s: bad ring magic %#x (want %#x)", path, magic, RingMagic)
	}
	version := binary.LittleEndian.Uint32(mmap[RingHdrOffVersion:])
	if version != RingVersion {
		_ = syscall.Munmap(mmap)
		_ = f.Close()
		return nil, fmt.Errorf("ipc: %s: unsupported ring version %d", path, version)
	}
	capacity := uint64(binary.LittleEndian.Uint32(mmap[RingHdrOffCapacity:]))
	slotSize := uint64(binary.LittleEndian.Uint32(mmap[RingHdrOffSlotSize:]))
	if capacity == 0 || (capacity&(capacity-1)) != 0 {
		_ = syscall.Munmap(mmap)
		_ = f.Close()
		return nil, fmt.Errorf("ipc: %s: capacity %d not power-of-two", path, capacity)
	}

	expected := int(RingHeaderSize) + int(capacity*slotSize)
	if size < expected {
		_ = syscall.Munmap(mmap)
		_ = f.Close()
		return nil, fmt.Errorf("ipc: %s: file %d < expected %d", path, size, expected)
	}

	// Fast-forward to current write_idx: anything in flight before we attached
	// is considered lost. This avoids drowning in stale slots (which the
	// producer may have already overwritten multiple times) and lets the
	// producer continue without seeing a full ring.
	curWrite := atomic.LoadUint64(writeIdxPtr(mmap))
	atomic.StoreUint64(readIdxPtr(mmap), curWrite)

	return &Ring{
		path:      path,
		file:      f,
		mmap:      mmap,
		capacity:  capacity,
		slotSize:  slotSize,
		mask:      capacity - 1,
		headerPtr: &mmap[0],
		slotsBase: &mmap[RingHeaderSize],
		localRead: curWrite,
	}, nil
}

// Close munmaps and closes the underlying file.
func (r *Ring) Close() error {
	var firstErr error
	if r.mmap != nil {
		if err := syscall.Munmap(r.mmap); err != nil {
			firstErr = err
		}
		r.mmap = nil
	}
	if r.file != nil {
		if err := r.file.Close(); err != nil && firstErr == nil {
			firstErr = err
		}
		r.file = nil
	}
	return firstErr
}

// Capacity returns the ring size in slots.
func (r *Ring) Capacity() uint64 { return r.capacity }

// SlotSize returns the per-slot byte size.
func (r *Ring) SlotSize() uint64 { return r.slotSize }

// DropCount returns the producer-reported cumulative drop counter.
func (r *Ring) DropCount() uint64 {
	return atomic.LoadUint64(dropCountPtr(r.mmap))
}

// Pop tries to dequeue one slot. Returns the payload bytes (a slice into
// the SHM region) and true on success.
//
// The returned slice is valid only until the next Pop call on this Ring,
// because the producer is allowed to overwrite the slot after we publish
// the new read_idx. Callers must copy or fully consume in-place.
func (r *Ring) Pop() ([]byte, bool) {
	w := atomic.LoadUint64(writeIdxPtr(r.mmap)) // Acquire
	if w < r.localRead {
		// Producer reset — resync.
		r.localRead = w
		atomic.StoreUint64(readIdxPtr(r.mmap), w)
		return nil, false
	}
	if w == r.localRead {
		return nil, false
	}
	slotIdx := r.localRead & r.mask
	// SAFETY: slotIdx < capacity, slot_size bytes are within the mapping.
	slotPtr := unsafe.Add(unsafe.Pointer(r.slotsBase), slotIdx*r.slotSize)
	length := *(*uint32)(slotPtr)
	if uint64(length)+4 > r.slotSize {
		// Producer wrote a corrupt slot — skip it but still advance.
		r.advance()
		return nil, false
	}
	// Construct a Go slice over [slotPtr+4, slotPtr+4+length).
	payload := unsafe.Slice((*byte)(unsafe.Add(slotPtr, 4)), int(length))
	return payload, true
}

// Commit advances the consumer cursor, releasing the slot back to the producer.
// Must be called after the caller is done with the slice returned by Pop().
func (r *Ring) Commit() {
	r.advance()
}

func (r *Ring) advance() {
	r.localRead++
	// Release: ensures handler reads complete before producer can overwrite.
	atomic.StoreUint64(readIdxPtr(r.mmap), r.localRead)
}

// PopBatch drains up to len(out) payloads in one shot. Returns the number
// of payloads written into `out`. The caller MUST call CommitBatch(n) once
// it is done processing all n slices before calling PopBatch again.
//
// This is the throughput-oriented alternative to Pop/Commit: it amortizes
// the shared read_idx atomic store across the whole batch (1 store per N
// packets instead of 1 per packet), which cuts cross-core cache-line
// ping-pong with the Rust producer by ~N×.
//
// SPSC safety: because localRead is not published until CommitBatch, the
// producer sees the ring as fuller than it "really" is during the batch
// window and will not overwrite any of the returned slots.
func (r *Ring) PopBatch(out [][]byte) int {
	if len(out) == 0 {
		return 0
	}
	w := atomic.LoadUint64(writeIdxPtr(r.mmap)) // Acquire
	// Detect producer reset: if write_idx wrapped behind our read cursor,
	// the capture process restarted and re-initialized the ring. Fast-forward
	// our read pointer to the current write head (lose in-flight frames but
	// recover automatically without requiring an agent restart).
	if w < r.localRead {
		r.localRead = w
		atomic.StoreUint64(readIdxPtr(r.mmap), w)
		return 0
	}
	avail := w - r.localRead
	if avail == 0 {
		return 0
	}
	if uint64(len(out)) < avail {
		avail = uint64(len(out))
	}
	for i := uint64(0); i < avail; i++ {
		slotIdx := (r.localRead + i) & r.mask
		slotPtr := unsafe.Add(unsafe.Pointer(r.slotsBase), slotIdx*r.slotSize)
		// Prefetch the slot 4 ahead to hide inter-core cache transfer latency
		// (~60-100ns per cold cache-line from the producer's write-back).
		if i+4 < avail {
			futureIdx := (r.localRead + i + 4) & r.mask
			prefetchRead(unsafe.Add(unsafe.Pointer(r.slotsBase), futureIdx*r.slotSize))
		}
		length := *(*uint32)(slotPtr)
		if uint64(length)+4 > r.slotSize {
			// Corrupt slot: stop the batch early so caller can commit
			// what we have and skip the bad slot on the next iteration.
			if i == 0 {
				// Advance past the corrupt slot alone so we don't loop.
				r.advance()
				return 0
			}
			return int(i)
		}
		out[i] = unsafe.Slice((*byte)(unsafe.Add(slotPtr, 4)), int(length))
	}
	return int(avail)
}

// CommitBatch publishes n slots back to the producer with one atomic store.
// Must be called with the same n returned by the paired PopBatch call.
func (r *Ring) CommitBatch(n int) {
	if n <= 0 {
		return
	}
	r.localRead += uint64(n)
	// Release: single memory barrier for the whole batch instead of one
	// per packet — this is the whole point of the batch API.
	atomic.StoreUint64(readIdxPtr(r.mmap), r.localRead)
}

// ───── atomic accessors (cast SHM bytes to *uint64) ──────────────────────
//
// SAFETY: mmap is page-aligned, our offsets (64/128/192) are 8-byte aligned,
// satisfying sync/atomic's 64-bit alignment requirement on all Linux targets
// NetSentry supports (x86_64, arm64).

func writeIdxPtr(mmap []byte) *uint64 {
	return (*uint64)(unsafe.Pointer(&mmap[RingHdrOffWriteIdx]))
}

func readIdxPtr(mmap []byte) *uint64 {
	return (*uint64)(unsafe.Pointer(&mmap[RingHdrOffReadIdx]))
}

func dropCountPtr(mmap []byte) *uint64 {
	return (*uint64)(unsafe.Pointer(&mmap[RingHdrOffDropCount]))
}
