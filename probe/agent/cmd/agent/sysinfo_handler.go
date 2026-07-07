package main

import (
	"bufio"
	"fmt"
	"net"
	"net/http"
	"os"
	"runtime"
	"strconv"
	"strings"
	"time"
)

// systemInfoResp is returned by GET /system-info.
type systemInfoResp struct {
	// Top-level KPIs
	SystemTime    string `json:"system_time"`
	UptimeSeconds int64  `json:"uptime_seconds"`
	Version       string `json:"version"`
	GoVersion     string `json:"go_version"`
	OS            string `json:"os"`
	Arch          string `json:"arch"`
	NumCPU        int    `json:"num_cpu"`
	Hostname      string `json:"hostname"`

	// Resource usage
	CPUUsage  float64 `json:"cpu_usage"`  // percent 0–100
	MemTotal  uint64  `json:"mem_total"`  // bytes
	MemUsed   uint64  `json:"mem_used"`   // bytes
	MemUsage  float64 `json:"mem_usage"`  // percent
	DiskTotal uint64  `json:"disk_total"` // bytes
	DiskUsed  uint64  `json:"disk_used"`  // bytes
	DiskUsage float64 `json:"disk_usage"` // percent

	// Network interfaces
	Interfaces []ifaceInfo `json:"interfaces"`

	// Load average
	LoadAvg1  float64 `json:"load_avg_1"`
	LoadAvg5  float64 `json:"load_avg_5"`
	LoadAvg15 float64 `json:"load_avg_15"`
}

type ifaceInfo struct {
	Name   string `json:"name"`
	Status string `json:"status"` // "up" | "down"
	IP     string `json:"ip"`
	Mac    string `json:"mac"`
	RxBytes uint64 `json:"rx_bytes"`
	TxBytes uint64 `json:"tx_bytes"`
}

func systemInfoHandler() http.HandlerFunc {
	startTime := time.Now()

	return func(w http.ResponseWriter, r *http.Request) {
		resp := systemInfoResp{
			SystemTime:    time.Now().Format("2006-01-02 15:04:05"),
			UptimeSeconds: int64(time.Since(startTime).Seconds()),
			Version:       appVersion,
			GoVersion:     runtime.Version(),
			OS:            runtime.GOOS,
			Arch:          runtime.GOARCH,
			NumCPU:        runtime.NumCPU(),
		}
		resp.Hostname, _ = os.Hostname()

		// CPU usage from /proc/stat (instant snapshot vs idle)
		resp.CPUUsage = readCPUUsage()

		// Memory from /proc/meminfo
		resp.MemTotal, resp.MemUsed, resp.MemUsage = readMemInfo()

		// Disk usage for root filesystem
		resp.DiskTotal, resp.DiskUsed, resp.DiskUsage = readDiskUsage("/")

		// Network interfaces
		resp.Interfaces = readInterfaces()

		// Load average from /proc/loadavg
		resp.LoadAvg1, resp.LoadAvg5, resp.LoadAvg15 = readLoadAvg()

		writeJSON(w, http.StatusOK, resp)
	}
}

// readCPUUsage reads /proc/stat twice with a short sleep to compute CPU%.
func readCPUUsage() float64 {
	idle1, total1 := readCPUStat()
	time.Sleep(100 * time.Millisecond)
	idle2, total2 := readCPUStat()
	idleDelta := float64(idle2 - idle1)
	totalDelta := float64(total2 - total1)
	if totalDelta == 0 {
		return 0
	}
	return (1.0 - idleDelta/totalDelta) * 100.0
}

func readCPUStat() (idle, total uint64) {
	f, err := os.Open("/proc/stat")
	if err != nil {
		return 0, 0
	}
	defer f.Close()
	scanner := bufio.NewScanner(f)
	for scanner.Scan() {
		line := scanner.Text()
		if !strings.HasPrefix(line, "cpu ") {
			continue
		}
		fields := strings.Fields(line)
		if len(fields) < 5 {
			return 0, 0
		}
		for i := 1; i < len(fields); i++ {
			v, _ := strconv.ParseUint(fields[i], 10, 64)
			total += v
			if i == 4 { // idle is the 4th value (0-indexed field 4)
				idle = v
			}
		}
		return
	}
	return 0, 0
}

// readMemInfo parses /proc/meminfo for total and available memory.
func readMemInfo() (total, used uint64, pct float64) {
	f, err := os.Open("/proc/meminfo")
	if err != nil {
		return 0, 0, 0
	}
	defer f.Close()
	var memTotal, memAvailable uint64
	scanner := bufio.NewScanner(f)
	for scanner.Scan() {
		line := scanner.Text()
		if strings.HasPrefix(line, "MemTotal:") {
			memTotal = parseMemLine(line)
		} else if strings.HasPrefix(line, "MemAvailable:") {
			memAvailable = parseMemLine(line)
		}
	}
	if memTotal == 0 {
		return 0, 0, 0
	}
	total = memTotal * 1024 // kB -> bytes
	used = (memTotal - memAvailable) * 1024
	pct = float64(used) / float64(total) * 100.0
	return
}

func parseMemLine(line string) uint64 {
	fields := strings.Fields(line)
	if len(fields) < 2 {
		return 0
	}
	v, _ := strconv.ParseUint(fields[1], 10, 64)
	return v
}

// readDiskUsage uses syscall.Statfs to get disk usage.
func readDiskUsage(path string) (total, used uint64, pct float64) {
	var stat syscallStatfs
	if err := statfs(path, &stat); err != nil {
		return 0, 0, 0
	}
	total = stat.Blocks * uint64(stat.Bsize)
	free := stat.Bavail * uint64(stat.Bsize)
	used = total - free
	if total > 0 {
		pct = float64(used) / float64(total) * 100.0
	}
	return
}

// readInterfaces lists all non-loopback network interfaces.
func readInterfaces() []ifaceInfo {
	ifaces, err := net.Interfaces()
	if err != nil {
		return nil
	}
	var result []ifaceInfo
	for _, ifc := range ifaces {
		if ifc.Flags&net.FlagLoopback != 0 {
			continue
		}
		info := ifaceInfo{
			Name: ifc.Name,
			Mac:  ifc.HardwareAddr.String(),
		}
		if ifc.Flags&net.FlagUp != 0 {
			info.Status = "up"
		} else {
			info.Status = "down"
		}
		addrs, _ := ifc.Addrs()
		for _, a := range addrs {
			if ipnet, ok := a.(*net.IPNet); ok && ipnet.IP.To4() != nil {
				info.IP = ipnet.IP.String()
				break
			}
		}
		// Read RX/TX bytes from /sys/class/net/<name>/statistics/
		info.RxBytes = readSysNetStat(ifc.Name, "rx_bytes")
		info.TxBytes = readSysNetStat(ifc.Name, "tx_bytes")
		result = append(result, info)
	}
	return result
}

func readSysNetStat(ifname, stat string) uint64 {
	data, err := os.ReadFile(fmt.Sprintf("/sys/class/net/%s/statistics/%s", ifname, stat))
	if err != nil {
		return 0
	}
	v, _ := strconv.ParseUint(strings.TrimSpace(string(data)), 10, 64)
	return v
}

// readLoadAvg parses /proc/loadavg.
func readLoadAvg() (l1, l5, l15 float64) {
	data, err := os.ReadFile("/proc/loadavg")
	if err != nil {
		return 0, 0, 0
	}
	fields := strings.Fields(string(data))
	if len(fields) < 3 {
		return 0, 0, 0
	}
	l1, _ = strconv.ParseFloat(fields[0], 64)
	l5, _ = strconv.ParseFloat(fields[1], 64)
	l15, _ = strconv.ParseFloat(fields[2], 64)
	return
}
