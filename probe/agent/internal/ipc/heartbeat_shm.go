package ipc

import (
	"encoding/binary"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
	"syscall"
	"time"
	"unsafe"
)

// HeartbeatShm magic and version must match the Rust side.
const (
	HBShmMagic   uint32 = 0x5347_4842 // "SGHB"
	HBShmVersion uint32 = 1
	HBShmSize    int    = 128
)

// Offsets into the 128-byte SHM layout (little-endian, native).
const (
	hbOff_Magic     = 0
	hbOff_Version   = 4
	hbOff_WorkerID  = 8
	hbOff_RxPackets = 16
	hbOff_RxBytes   = 24
	hbOff_IpcPushed = 32
	hbOff_IpcDrops  = 40
	hbOff_FlowCount = 48
	hbOff_Seq       = 56
)

// HeartbeatShmReader polls out-of-band heartbeat SHM files created by
// capture workers. It discovers `cap-w*.hb` files in the SHM directory
// and periodically reads their atomic counters, converting them into
// HeartbeatFrame events dispatched to the Handler.
//
// This is completely independent of the data ring and immune to ring
// backpressure — the core fix for heartbeat starvation under line rate.
type HeartbeatShmReader struct {
	shmDir   string
	handler  Handler
	logger   *slog.Logger
	interval time.Duration

	mu    sync.Mutex
	files map[string]*hbShmFile // path → file
	stopCh chan struct{}
	doneCh chan struct{}
}

type hbShmFile struct {
	path     string
	mmap     []byte
	file     *os.File
	lastSeq  uint64
}

// NewHeartbeatShmReader creates a reader that polls heartbeat SHM files
// every `interval` and dispatches HeartbeatFrame events to `handler`.
func NewHeartbeatShmReader(shmDir string, handler Handler, logger *slog.Logger, interval time.Duration) *HeartbeatShmReader {
	return &HeartbeatShmReader{
		shmDir:   shmDir,
		handler:  handler,
		logger:   logger,
		interval: interval,
		files:    make(map[string]*hbShmFile),
		stopCh:   make(chan struct{}),
		doneCh:   make(chan struct{}),
	}
}

// Start begins the polling goroutine.
func (r *HeartbeatShmReader) Start() {
	go r.run()
}

// Stop signals the polling goroutine to exit and waits for it.
func (r *HeartbeatShmReader) Stop() {
	close(r.stopCh)
	<-r.doneCh
	r.mu.Lock()
	defer r.mu.Unlock()
	for _, f := range r.files {
		_ = syscall.Munmap(f.mmap)
		_ = f.file.Close()
	}
	r.files = nil
}

func (r *HeartbeatShmReader) run() {
	defer close(r.doneCh)

	ticker := time.NewTicker(r.interval)
	defer ticker.Stop()

	// Initial scan.
	r.scan()
	r.poll()

	for {
		select {
		case <-r.stopCh:
			return
		case <-ticker.C:
			r.scan()
			r.poll()
		}
	}
}

// scan discovers new .hb files and mmaps them.
func (r *HeartbeatShmReader) scan() {
	matches, err := filepath.Glob(filepath.Join(r.shmDir, "cap-w*.hb"))
	if err != nil {
		return
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	for _, path := range matches {
		if _, ok := r.files[path]; ok {
			continue
		}
		f, err := r.openHBFile(path)
		if err != nil {
			r.logger.Warn("heartbeat-shm: open failed", "path", path, "err", err)
			continue
		}
		r.files[path] = f
		r.logger.Info("heartbeat-shm: attached", "path", path,
			"worker_id", r.readWorkerID(f))
	}
}

func (r *HeartbeatShmReader) openHBFile(path string) (*hbShmFile, error) {
	f, err := os.OpenFile(path, os.O_RDONLY, 0)
	if err != nil {
		return nil, fmt.Errorf("open: %w", err)
	}
	fi, err := f.Stat()
	if err != nil {
		_ = f.Close()
		return nil, fmt.Errorf("stat: %w", err)
	}
	if fi.Size() < int64(HBShmSize) {
		_ = f.Close()
		return nil, fmt.Errorf("file too small: %d", fi.Size())
	}
	mmap, err := syscall.Mmap(int(f.Fd()), 0, HBShmSize,
		syscall.PROT_READ, syscall.MAP_SHARED)
	if err != nil {
		_ = f.Close()
		return nil, fmt.Errorf("mmap: %w", err)
	}
	magic := binary.LittleEndian.Uint32(mmap[hbOff_Magic:])
	if magic != HBShmMagic {
		_ = syscall.Munmap(mmap)
		_ = f.Close()
		return nil, fmt.Errorf("bad magic %#x", magic)
	}
	return &hbShmFile{
		path:    path,
		mmap:    mmap,
		file:    f,
		lastSeq: 0,
	}, nil
}

// poll reads all attached .hb files and dispatches heartbeat events
// when the seq counter has advanced.
func (r *HeartbeatShmReader) poll() {
	r.mu.Lock()
	defer r.mu.Unlock()
	now := uint64(time.Now().UnixNano())
	for _, f := range r.files {
		seq := atomic.LoadUint64((*uint64)(unsafe.Pointer(&f.mmap[hbOff_Seq])))
		if seq == f.lastSeq {
			continue // no update since last poll
		}
		f.lastSeq = seq

		hb := HeartbeatFrame{
			TsNs:      now,
			WorkerID:  binary.LittleEndian.Uint32(f.mmap[hbOff_WorkerID:]),
			RxPackets: atomic.LoadUint64((*uint64)(unsafe.Pointer(&f.mmap[hbOff_RxPackets]))),
			RxBytes:   atomic.LoadUint64((*uint64)(unsafe.Pointer(&f.mmap[hbOff_RxBytes]))),
			IPCPushed: atomic.LoadUint64((*uint64)(unsafe.Pointer(&f.mmap[hbOff_IpcPushed]))),
			IPCDrops:  atomic.LoadUint64((*uint64)(unsafe.Pointer(&f.mmap[hbOff_IpcDrops]))),
			FlowCount: atomic.LoadUint64((*uint64)(unsafe.Pointer(&f.mmap[hbOff_FlowCount]))),
		}
		r.handler.OnHeartbeat(hb)
	}
}

func (r *HeartbeatShmReader) readWorkerID(f *hbShmFile) uint32 {
	return binary.LittleEndian.Uint32(f.mmap[hbOff_WorkerID:])
}
