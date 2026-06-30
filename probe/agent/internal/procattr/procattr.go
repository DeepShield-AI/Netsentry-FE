package procattr

// procattr provides /proc-based process attribution for network flows.
// It reads /proc/net/tcp, /proc/net/udp, /proc/net/tcp6, /proc/net/udp6
// to build a mapping of local port → PID, then resolves PID → process name/exe
// via /proc/<pid>/comm and /proc/<pid>/exe.
//
// This is the "baseline" approach (no eBPF required). It works by polling
// /proc every few seconds. The mapping is approximate for short-lived
// connections (the process may have exited before we read /proc), but
// covers long-lived flows and server processes well.

import (
	"bufio"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"
)

// ProcEntry holds the resolved process info for a local port.
type ProcEntry struct {
	PID  int32
	Name string
	Exe  string
}

// Attributor maintains a local port → process mapping by polling /proc.
type Attributor struct {
	mu       sync.RWMutex
	portMap  map[uint16]ProcEntry // IPv4
	portMap6 map[uint16]ProcEntry // IPv6
	interval time.Duration
	stop     chan struct{}
}

// New creates an Attributor with the given poll interval (default 5s if 0).
func New(interval time.Duration) *Attributor {
	if interval <= 0 {
		interval = 5 * time.Second
	}
	return &Attributor{
		portMap:  make(map[uint16]ProcEntry),
		portMap6: make(map[uint16]ProcEntry),
		interval: interval,
		stop:     make(chan struct{}),
	}
}

// Run starts the polling loop. Blocks until Stop is called.
// Call in a goroutine.
func (a *Attributor) Run() {
	a.refresh()
	ticker := time.NewTicker(a.interval)
	defer ticker.Stop()
	for {
		select {
		case <-ticker.C:
			a.refresh()
		case <-a.stop:
			return
		}
	}
}

// Stop terminates the polling loop.
func (a *Attributor) Stop() {
	select {
	case <-a.stop:
	default:
		close(a.stop)
	}
}

// Lookup returns the process info for a local port on IPv4.
func (a *Attributor) Lookup(localPort uint16) (ProcEntry, bool) {
	a.mu.RLock()
	defer a.mu.RUnlock()
	e, ok := a.portMap[localPort]
	return e, ok
}

// Lookup6 returns the process info for a local port on IPv6.
func (a *Attributor) Lookup6(localPort uint16) (ProcEntry, bool) {
	a.mu.RLock()
	defer a.mu.RUnlock()
	e, ok := a.portMap6[localPort]
	return e, ok
}

// Stats returns the number of mapped ports.
func (a *Attributor) Stats() (int, int) {
	a.mu.RLock()
	defer a.mu.RUnlock()
	return len(a.portMap), len(a.portMap6)
}

// refresh reads /proc/net/{tcp,udp,tcp6,udp6} and rebuilds the port maps.
func (a *Attributor) refresh() {
	v4 := make(map[uint16]ProcEntry)
	v6 := make(map[uint16]ProcEntry)
	// Per-refresh inode cache — avoids stale PIDs across refresh cycles.
	iCache := make(map[uint64]int32)

	parseProcNet("/proc/net/tcp", v4, false, iCache)
	parseProcNet("/proc/net/udp", v4, false, iCache)
	parseProcNet("/proc/net/tcp6", v6, true, iCache)
	parseProcNet("/proc/net/udp6", v6, true, iCache)

	a.mu.Lock()
	a.portMap = v4
	a.portMap6 = v6
	a.mu.Unlock()
}

// parseProcNet parses a /proc/net/tcp or /proc/net/udp file and populates
// the given map with local_port → ProcEntry.
func parseProcNet(path string, out map[uint16]ProcEntry, isV6 bool, iCache map[uint64]int32) {
	f, err := os.Open(path)
	if err != nil {
		return
	}
	defer f.Close()

	scanner := bufio.NewScanner(f)
	scanner.Buffer(make([]byte, 0, 64*1024), 1024*1024)

	lineNum := 0
	for scanner.Scan() {
		lineNum++
		if lineNum == 1 {
			continue // skip header
		}
		fields := strings.Fields(scanner.Text())
		if len(fields) < 10 {
			continue
		}

		// fields[1] = local_address (hex), fields[2] = rem_address (hex)
		// fields[7] = inode (for tcp) — but we need uid to find PID
		// Actually, /proc/net/tcp doesn't directly give PID. We need
		// to match the inode to /proc/<pid>/fd/* socket inodes.
		// For simplicity in the baseline, we use the local port and
		// scan /proc for matching socket inodes.
		//
		// However, that's expensive. A simpler approach: use /proc/net/tcp
		// local port + state to build a port→inode map, then scan
		// /proc/<pid>/fd/ for matching inodes.
		//
		// For the baseline, we just extract the local port and inode,
		// then do a reverse lookup.
		localAddr := fields[1]
		// Format: hex_ip:hex_port
		colonIdx := strings.LastIndex(localAddr, ":")
		if colonIdx < 0 {
			continue
		}
		portHex := localAddr[colonIdx+1:]
		port, err := strconv.ParseUint(portHex, 16, 16)
		if err != nil {
			continue
		}

		// inode is fields[9] for tcp, fields[9] for udp
		inodeStr := fields[9]
		inode, err := strconv.ParseUint(inodeStr, 10, 64)
		if err != nil || inode == 0 {
			continue
		}

		// Try to find PID by inode
		pid := findPIDByInode(inode, iCache)
		if pid <= 0 {
			continue
		}

		entry := resolvePID(int32(pid))
		out[uint16(port)] = entry
	}
}

// findPIDByInode scans /proc/<pid>/fd/ for a socket matching the given inode.
// iCache is a per-refresh cache to avoid rescanning /proc for the same inode.
func findPIDByInode(inode uint64, iCache map[uint64]int32) int32 {
	if pid, ok := iCache[inode]; ok {
		return pid
	}

	entries, err := os.ReadDir("/proc")
	if err != nil {
		return 0
	}

	for _, entry := range entries {
		if !entry.IsDir() {
			continue
		}
		name := entry.Name()
		pid, err := strconv.Atoi(name)
		if err != nil || pid <= 0 {
			continue
		}

		fdDir := filepath.Join("/proc", name, "fd")
		fds, err := os.ReadDir(fdDir)
		if err != nil {
			continue
		}

		for _, fd := range fds {
			link, err := os.Readlink(filepath.Join(fdDir, fd.Name()))
			if err != nil {
				continue
			}
			// socket:[12345]
			if strings.HasPrefix(link, "socket:[") {
				linkInodeStr := link[8 : len(link)-1]
				linkInode, err := strconv.ParseUint(linkInodeStr, 10, 64)
				if err != nil {
					continue
				}
				if linkInode == inode {
					iCache[inode] = int32(pid)
					return int32(pid)
				}
			}
		}
	}

	iCache[inode] = 0
	return 0
}

// resolvePID reads /proc/<pid>/comm and /proc/<pid>/exe to get process info.
func resolvePID(pid int32) ProcEntry {
	entry := ProcEntry{PID: pid}

	// /proc/<pid>/comm — process name (truncated to 15 chars by kernel)
	if data, err := os.ReadFile(fmt.Sprintf("/proc/%d/comm", pid)); err == nil {
		entry.Name = strings.TrimSpace(string(data))
	}

	// /proc/<pid>/exe — symlink to executable
	if exe, err := os.Readlink(fmt.Sprintf("/proc/%d/exe", pid)); err == nil {
		entry.Exe = exe
	}

	return entry
}

// ResetInodeCache is a no-op kept for backward compatibility.
// The inode cache is now local to each refresh() call.
func ResetInodeCache() {}
