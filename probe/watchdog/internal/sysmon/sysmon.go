package sysmon

import (
	"fmt"
	"os"
	"runtime"
	"strings"
	"syscall"
)

// Snapshot holds a point-in-time system resource measurement.
type Snapshot struct {
	CPUPercent     float32
	MemUsedBytes   uint64
	MemTotalBytes  uint64
	DiskFreeBytes  uint64
	DiskTotalBytes uint64
	IfaceLinkUp    bool
	IfaceRxErrors  uint64
	IfaceTxErrors  uint64
	UptimeSeconds  uint64
}

// Collect gathers system resource metrics.
func Collect(iface, diskPath string) Snapshot {
	s := Snapshot{}
	s.UptimeSeconds = systemUptime()
	s.CPUPercent = loadAvgPercent()
	s.MemTotalBytes = totalMemory()
	s.MemUsedBytes = usedMemory()
	s.DiskFreeBytes, s.DiskTotalBytes = diskStats(diskPath)
	s.IfaceLinkUp = checkIfaceUp(iface)
	s.IfaceRxErrors, s.IfaceTxErrors = ifaceErrors(iface)
	return s
}

func systemUptime() uint64 {
	data, err := os.ReadFile("/proc/uptime")
	if err != nil {
		return 0
	}
	var up float64
	fmt.Sscanf(string(data), "%f", &up)
	return uint64(up)
}

func loadAvgPercent() float32 {
	data, err := os.ReadFile("/proc/loadavg")
	if err != nil {
		return 0
	}
	var load1 float32
	fmt.Sscanf(string(data), "%f", &load1)
	n := float32(runtime.NumCPU())
	if n <= 0 {
		n = 1
	}
	pct := (load1 / n) * 100
	if pct > 100 {
		pct = 100
	}
	return pct
}

func totalMemory() uint64 {
	data, err := os.ReadFile("/proc/meminfo")
	if err != nil {
		return 0
	}
	for _, line := range strings.Split(string(data), "\n") {
		if strings.HasPrefix(line, "MemTotal:") {
			var kb uint64
			fmt.Sscanf(line, "MemTotal: %d kB", &kb)
			return kb * 1024
		}
	}
	return 0
}

func usedMemory() uint64 {
	data, err := os.ReadFile("/proc/meminfo")
	if err != nil {
		return 0
	}
	var total, free, buffers, cached uint64
	for _, line := range strings.Split(string(data), "\n") {
		switch {
		case strings.HasPrefix(line, "MemTotal:"):
			fmt.Sscanf(line, "MemTotal: %d kB", &total)
		case strings.HasPrefix(line, "MemFree:"):
			fmt.Sscanf(line, "MemFree: %d kB", &free)
		case strings.HasPrefix(line, "Buffers:"):
			fmt.Sscanf(line, "Buffers: %d kB", &buffers)
		case strings.HasPrefix(line, "Cached:"):
			fmt.Sscanf(line, "Cached: %d kB", &cached)
		}
	}
	used := total - free - buffers - cached
	return used * 1024
}

func diskStats(path string) (free, total uint64) {
	if path == "" {
		path = "/"
	}
	var stat syscall.Statfs_t
	if syscall.Statfs(path, &stat) != nil {
		return 0, 0
	}
	free = stat.Bavail * uint64(stat.Bsize)
	total = stat.Blocks * uint64(stat.Bsize)
	return
}

func checkIfaceUp(iface string) bool {
	if iface == "" {
		return true
	}
	data, err := os.ReadFile(fmt.Sprintf("/sys/class/net/%s/operstate", iface))
	if err != nil {
		return true
	}
	return strings.TrimSpace(string(data)) == "up"
}

func ifaceErrors(iface string) (rx, tx uint64) {
	if iface == "" {
		return 0, 0
	}
	rxData, _ := os.ReadFile(fmt.Sprintf("/sys/class/net/%s/statistics/rx_errors", iface))
	txData, _ := os.ReadFile(fmt.Sprintf("/sys/class/net/%s/statistics/tx_errors", iface))
	fmt.Sscanf(strings.TrimSpace(string(rxData)), "%d", &rx)
	fmt.Sscanf(strings.TrimSpace(string(txData)), "%d", &tx)
	return
}
