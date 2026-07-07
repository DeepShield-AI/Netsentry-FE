package ipc

import (
	"syscall"
	"unsafe"
)

// Eventfd wraps a Linux eventfd(2) file descriptor for efficient cross-process
// wakeup signaling. Used to replace poll-based idle sleep in the pump loop:
// instead of sleeping a fixed duration on ring-empty, the pump epoll_waits on
// the eventfd with a timeout, and the Rust producer signals the eventfd when
// it pushes data past a watermark.
//
// This eliminates the tradeoff between latency (short sleep = high CPU) and
// CPU waste (long sleep = missed data). With eventfd, wakeup is instantaneous
// when data arrives, and CPU is zero when idle.
type Eventfd struct {
	fd int
}

// NewEventfd creates a new non-blocking eventfd with initial value 0.
func NewEventfd() (*Eventfd, error) {
	// EFD_NONBLOCK | EFD_SEMAPHORE = 0x800 | 0x1
	fd, _, errno := syscall.Syscall(syscall.SYS_EVENTFD2, 0, 0x800, 0)
	if errno != 0 {
		return nil, errno
	}
	return &Eventfd{fd: int(fd)}, nil
}

// Fd returns the underlying file descriptor for epoll registration or
// sharing with the Rust producer via SHM header.
func (e *Eventfd) Fd() int { return e.fd }

// Signal writes 1 to the eventfd, waking any epoll_wait blocked on it.
func (e *Eventfd) Signal() error {
	val := uint64(1)
	_, _, errno := syscall.Syscall(syscall.SYS_WRITE, uintptr(e.fd),
		uintptr(unsafe.Pointer(&val)), 8)
	if errno != 0 {
		return errno
	}
	return nil
}

// Wait blocks until the eventfd is signaled or the timeout expires.
// Uses epoll_wait(1) internally for efficient kernel-side blocking.
// Returns true if signaled, false on timeout.
func (e *Eventfd) Wait(timeoutMs int) (bool, error) {
	// Create a temporary epoll fd (in production, cache this per-pump).
	epfd, err := syscall.EpollCreate1(0)
	if err != nil {
		return false, err
	}
	defer syscall.Close(epfd)

	event := syscall.EpollEvent{Events: syscall.EPOLLIN, Fd: int32(e.fd)}
	if err := syscall.EpollCtl(epfd, syscall.EPOLL_CTL_ADD, e.fd, &event); err != nil {
		return false, err
	}

	events := make([]syscall.EpollEvent, 1)
	n, err := syscall.EpollWait(epfd, events, timeoutMs)
	if err != nil {
		return false, err
	}
	if n > 0 {
		// Consume the eventfd counter to reset it.
		var buf [8]byte
		syscall.Read(e.fd, buf[:])
		return true, nil
	}
	return false, nil
}

// Close releases the eventfd file descriptor.
func (e *Eventfd) Close() error {
	return syscall.Close(e.fd)
}
