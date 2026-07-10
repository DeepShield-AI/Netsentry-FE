package main

import (
	"bufio"
	"context"
	"fmt"
	"net"
	"net/http"
	"os"
	"os/exec"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"time"

	"netsentry/probe/agent/internal/store"
)

// ─── Network Interfaces API ──────────────────────────────────────────────────

type NetworkInterfacesResponse struct {
	Timestamp  string           `json:"timestamp"`
	Interfaces []InterfaceInfo  `json:"interfaces"`
	Summary    InterfaceSummary `json:"summary"`
}

type InterfaceInfo struct {
	Name       string `json:"name"`
	Status     string `json:"status"`
	Up         bool   `json:"up"`
	Mac        string `json:"mac"`
	IP         string `json:"ip"`
	IPv6       string `json:"ipv6,omitempty"`
	Mtu        int    `json:"mtu"`
	Speed      string `json:"speed"`
	Duplex     string `json:"duplex"`
	Driver     string `json:"driver"`
	Model      string `json:"model"`
	AccessMode string `json:"access_mode"`
	Direction  string `json:"direction"`
	RxBytes    uint64 `json:"rx_bytes"`
	TxBytes    uint64 `json:"tx_bytes"`
	RxPackets  uint64 `json:"rx_packets"`
	TxPackets  uint64 `json:"tx_packets"`
	RxErrors   uint64 `json:"rx_errors"`
	TxErrors   uint64 `json:"tx_errors"`
	RxBps      uint64 `json:"rx_bps"`
	TxBps      uint64 `json:"tx_bps"`
	RxPps      uint64 `json:"rx_pps"`
	TxPps      uint64 `json:"tx_pps"`
}

type InterfaceSummary struct {
	TotalIface int    `json:"total_iface"`
	UpIface    int    `json:"up_iface"`
	TotalRxBps uint64 `json:"total_rx_bps"`
	TotalTxBps uint64 `json:"total_tx_bps"`
	TotalRxPps uint64 `json:"total_rx_pps"`
	TotalTxPps uint64 `json:"total_tx_pps"`
}

type ifaceRateCounter struct {
	rxBytes   uint64
	txBytes   uint64
	rxPackets uint64
	txPackets uint64
	ts        time.Time
}

var (
	ifaceRateMu   sync.Mutex
	ifaceRatePrev map[string]ifaceRateCounter
)

func init() {
	ifaceRatePrev = make(map[string]ifaceRateCounter)
}

func networkInterfacesHandler() http.HandlerFunc {
	return func(w http.ResponseWriter, _ *http.Request) {
		resp := NetworkInterfacesResponse{
			Timestamp: time.Now().Format("2006-01-02 15:04:05"),
		}

		ifaces, err := net.Interfaces()
		if err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]any{"error": err.Error()})
			return
		}

		now := time.Now()
		ifaceRateMu.Lock()
		defer ifaceRateMu.Unlock()

		var sumRxBps, sumTxBps, sumRxPps, sumTxPps uint64
		upCount := 0

		for _, ifc := range ifaces {
			if ifc.Flags&net.FlagLoopback != 0 {
				continue
			}

			info := InterfaceInfo{
				Name:       ifc.Name,
				Mac:        ifc.HardwareAddr.String(),
				Mtu:        ifc.MTU,
				AccessMode: "监控模式",
				Direction:  "接内",
			}

			if ifc.Flags&net.FlagUp != 0 {
				info.Status = "up"
				info.Up = true
				upCount++
			} else {
				info.Status = "down"
			}

			// IP addresses
			addrs, _ := ifc.Addrs()
			for _, a := range addrs {
				if ipnet, ok := a.(*net.IPNet); ok {
					if ipnet.IP.To4() != nil {
						info.IP = ipnet.IP.String()
					} else {
						info.IPv6 = ipnet.IP.String()
					}
				}
			}

			// Statistics from /sys/class/net
			info.RxBytes = readSysNetStat(ifc.Name, "rx_bytes")
			info.TxBytes = readSysNetStat(ifc.Name, "tx_bytes")
			info.RxPackets = readSysNetStat(ifc.Name, "rx_packets")
			info.TxPackets = readSysNetStat(ifc.Name, "tx_packets")
			info.RxErrors = readSysNetStat(ifc.Name, "rx_errors")
			info.TxErrors = readSysNetStat(ifc.Name, "tx_errors")

			// Speed and duplex
			info.Speed = readSysFileStr(fmt.Sprintf("/sys/class/net/%s/speed", ifc.Name))
			if info.Speed == "" || info.Speed == "0" {
				info.Speed = "—"
			} else {
				info.Speed += " Mbps"
			}
			info.Duplex = readSysFileStr(fmt.Sprintf("/sys/class/net/%s/duplex", ifc.Name))
			if info.Duplex == "" {
				info.Duplex = "—"
			}

			// Driver info from ethtool
			info.Driver, info.Model = readEthtoolInfo(ifc.Name)
			if info.Driver == "" {
				info.Driver = "—"
			}
			if info.Model == "" {
				info.Model = "—"
			}

			// Compute rates via delta
			prev, hasPrev := ifaceRatePrev[ifc.Name]
			if hasPrev {
				elapsed := now.Sub(prev.ts).Seconds()
				if elapsed > 0 {
					info.RxBps = uint64(float64(info.RxBytes-prev.rxBytes) / elapsed)
					info.TxBps = uint64(float64(info.TxBytes-prev.txBytes) / elapsed)
					info.RxPps = uint64(float64(info.RxPackets-prev.rxPackets) / elapsed)
					info.TxPps = uint64(float64(info.TxPackets-prev.txPackets) / elapsed)
				}
			}
			ifaceRatePrev[ifc.Name] = ifaceRateCounter{
				rxBytes:   info.RxBytes,
				txBytes:   info.TxBytes,
				rxPackets: info.RxPackets,
				txPackets: info.TxPackets,
				ts:        now,
			}

			sumRxBps += info.RxBps
			sumTxBps += info.TxBps
			sumRxPps += info.RxPps
			sumTxPps += info.TxPps

			resp.Interfaces = append(resp.Interfaces, info)
		}

		resp.Summary = InterfaceSummary{
			TotalIface: len(resp.Interfaces),
			UpIface:    upCount,
			TotalRxBps: sumRxBps,
			TotalTxBps: sumTxBps,
			TotalRxPps: sumRxPps,
			TotalTxPps: sumTxPps,
		}

		writeJSON(w, http.StatusOK, resp)
	}
}

func readSysFileStr(path string) string {
	b, err := os.ReadFile(path)
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(b))
}

func readEthtoolInfo(ifname string) (driver, model string) {
	// Try ethtool -i <iface>
	ethtoolPath, err := exec.LookPath("ethtool")
	if err != nil {
		return "", ""
	}
	cmd := exec.Command(ethtoolPath, "-i", ifname)
	output, err := cmd.CombinedOutput()
	if err != nil {
		return "", ""
	}
	for _, line := range strings.Split(string(output), "\n") {
		if strings.HasPrefix(line, "driver:") {
			driver = strings.TrimSpace(strings.TrimPrefix(line, "driver:"))
		}
		if strings.HasPrefix(line, "bus-info:") {
			model = strings.TrimSpace(strings.TrimPrefix(line, "bus-info:"))
		}
	}
	return
}

// ─── System Check API ────────────────────────────────────────────────────────

type SystemCheckResponse struct {
	Timestamp string       `json:"timestamp"`
	Hardware  []CheckItem  `json:"hardware"`
	Software  []CheckItem  `json:"software"`
	Network   []CheckItem  `json:"network"`
	Summary   CheckSummary `json:"summary"`
}

type CheckItem struct {
	Name   string `json:"name"`
	Value  string `json:"value"`
	Status string `json:"status"`
	Detail string `json:"detail,omitempty"`
}

type CheckSummary struct {
	Total   int `json:"total"`
	Passed  int `json:"passed"`
	Warning int `json:"warning"`
	Failed  int `json:"failed"`
}

func systemCheckHandler(chQuery *store.ClickHouse) http.HandlerFunc {
	return func(w http.ResponseWriter, _ *http.Request) {
		resp := SystemCheckResponse{
			Timestamp: time.Now().Format("2006-01-02 15:04:05"),
		}

		// ── Hardware checks ──
		hostname, _ := os.Hostname()

		// CPU model
		cpuModel := readCPUModel()
		cpuCores := runtime.NumCPU()
		resp.Hardware = append(resp.Hardware, CheckItem{
			Name: "CPU", Value: fmt.Sprintf("%s (%d cores)", cpuModel, cpuCores),
			Status: "pass", Detail: fmt.Sprintf("逻辑核心: %d", cpuCores),
		})

		// Memory
		memTotal, memUsed, memUsage := readMemInfo()
		memStatus := "pass"
		if memUsage > 90 {
			memStatus = "warning"
		}
		resp.Hardware = append(resp.Hardware, CheckItem{
			Name: "内存", Value: fmt.Sprintf("%s / %s (%.1f%%)", humanBytes(memUsed), humanBytes(memTotal), memUsage),
			Status: memStatus,
		})

		// Disk
		diskTotal, diskUsed, diskUsage := readDiskUsage("/")
		diskStatus := "pass"
		if diskUsage > 85 {
			diskStatus = "warning"
		}
		resp.Hardware = append(resp.Hardware, CheckItem{
			Name: "磁盘(/)", Value: fmt.Sprintf("%s / %s (%.1f%%)", humanBytes(diskUsed), humanBytes(diskTotal), diskUsage),
			Status: diskStatus,
		})

		// Disk physical info
		if entries, err := os.ReadDir("/sys/block"); err == nil {
			for _, entry := range entries {
				name := entry.Name()
				if strings.HasPrefix(name, "loop") || strings.HasPrefix(name, "ram") {
					continue
				}
				sizeSectors := readSysUint64("/sys/block/" + name + "/size")
				if sizeSectors == 0 {
					continue
				}
				model := readSysFileStr("/sys/block/" + name + "/device/model")
				rotational := readSysFileStr("/sys/block/" + name + "/queue/rotational")
				diskType := "SSD"
				if rotational == "1" {
					diskType = "HDD"
				}
				resp.Hardware = append(resp.Hardware, CheckItem{
					Name: "磁盘-" + name, Value: fmt.Sprintf("%s %s (%s)", model, humanBytes(sizeSectors*512), diskType),
					Status: "pass",
				})
			}
		}

		// Network interfaces
		ifaces, _ := net.Interfaces()
		upCount := 0
		for _, ifc := range ifaces {
			if ifc.Flags&net.FlagLoopback != 0 {
				continue
			}
			if ifc.Flags&net.FlagUp != 0 {
				upCount++
			}
		}
		resp.Hardware = append(resp.Hardware, CheckItem{
			Name: "网络接口", Value: fmt.Sprintf("%d 个 (%d up)", len(ifaces)-1, upCount),
			Status: "pass",
		})

		// ── Software checks ──
		// OS version
		osInfo := readOSInfo()
		resp.Software = append(resp.Software, CheckItem{
			Name: "操作系统", Value: osInfo, Status: "pass",
		})

		// Kernel
		kernel := readSysFileStr("/proc/sys/kernel/osrelease")
		resp.Software = append(resp.Software, CheckItem{
			Name: "内核版本", Value: kernel, Status: "pass",
		})

		// Hostname
		resp.Software = append(resp.Software, CheckItem{
			Name: "主机名", Value: hostname, Status: "pass",
		})

		// Go version
		resp.Software = append(resp.Software, CheckItem{
			Name: "Agent版本", Value: appVersion, Status: "pass",
		})

		// Go runtime
		resp.Software = append(resp.Software, CheckItem{
			Name: "Go运行时", Value: runtime.Version(), Status: "pass",
		})

		// Uptime
		uptime := readUptime()
		resp.Software = append(resp.Software, CheckItem{
			Name: "系统运行时间", Value: formatDuration(uptime), Status: "pass",
		})

		// Load average
		l1, l5, l15 := readLoadAvg()
		loadStatus := "pass"
		if l1 > float64(cpuCores) {
			loadStatus = "warning"
		}
		resp.Software = append(resp.Software, CheckItem{
			Name: "系统负载", Value: fmt.Sprintf("%.2f / %.2f / %.2f", l1, l5, l15),
			Status: loadStatus,
		})

		// ── Network checks ──
		// DNS resolution test
		dnsStatus := "pass"
		dnsDetail := ""
		start := time.Now()
		_, err := net.LookupHost("dns.google")
		dnsLatency := time.Since(start)
		if err != nil {
			dnsStatus = "warning"
			dnsDetail = fmt.Sprintf("DNS解析失败: %v", err)
		} else {
			dnsDetail = fmt.Sprintf("延迟: %dms", dnsLatency.Milliseconds())
		}
		dnsValue := "正常"
		if dnsStatus != "pass" {
			dnsValue = "异常"
		}
		resp.Network = append(resp.Network, CheckItem{
			Name: "DNS解析", Value: dnsValue,
			Status: dnsStatus, Detail: dnsDetail,
		})

		// Default gateway
		gw := readDefaultGateway()
		gwStatus := "pass"
		if gw == "" {
			gwStatus = "warning"
			gw = "未检测到"
		}
		resp.Network = append(resp.Network, CheckItem{
			Name: "默认网关", Value: gw, Status: gwStatus,
		})

		// NTP sync
		ntpStatus := "pass"
		ntpDetail := ""
		if _, err := os.Stat("/run/chrony/chronyd.pid"); err == nil {
			ntpDetail = "chrony"
		} else if _, err := os.Stat("/run/ntpd.pid"); err == nil {
			ntpDetail = "ntpd"
		} else {
			ntpDetail = "未检测到NTP服务"
			ntpStatus = "warning"
		}
		resp.Network = append(resp.Network, CheckItem{
			Name: "NTP同步", Value: ntpDetail, Status: ntpStatus,
		})

		// ClickHouse connectivity (reuse existing)
		chStatus := "pass"
		chDetail := ""
		if chQuery != nil {
			ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
			err := chQuery.Ping(ctx)
			cancel()
			if err != nil {
				chStatus = "warning"
				chDetail = fmt.Sprintf("连接失败: %v", err)
			} else {
				chDetail = "连接正常"
			}
		} else {
			chStatus = "warning"
			chDetail = "未配置"
		}
		resp.Network = append(resp.Network, CheckItem{
			Name: "ClickHouse", Value: chDetail, Status: chStatus,
		})

		// Summary
		all := append(append(resp.Hardware, resp.Software...), resp.Network...)
		for _, item := range all {
			resp.Summary.Total++
			switch item.Status {
			case "pass":
				resp.Summary.Passed++
			case "warning":
				resp.Summary.Warning++
			case "fail":
				resp.Summary.Failed++
			}
		}

		writeJSON(w, http.StatusOK, resp)
	}
}

func readCPUModel() string {
	f, err := os.Open("/proc/cpuinfo")
	if err != nil {
		return "unknown"
	}
	defer f.Close()
	scanner := bufio.NewScanner(f)
	for scanner.Scan() {
		line := scanner.Text()
		if strings.HasPrefix(line, "model name") {
			parts := strings.SplitN(line, ":", 2)
			if len(parts) == 2 {
				return strings.TrimSpace(parts[1])
			}
		}
	}
	return "unknown"
}

func readOSInfo() string {
	// Try /etc/os-release
	data, err := os.ReadFile("/etc/os-release")
	if err == nil {
		for _, line := range strings.Split(string(data), "\n") {
			if strings.HasPrefix(line, "PRETTY_NAME=") {
				return strings.Trim(strings.TrimPrefix(line, "PRETTY_NAME="), `"`)
			}
		}
	}
	return runtime.GOOS
}

func readUptime() time.Duration {
	data, err := os.ReadFile("/proc/uptime")
	if err != nil {
		return 0
	}
	fields := strings.Fields(string(data))
	if len(fields) < 1 {
		return 0
	}
	secs, _ := strconv.ParseFloat(fields[0], 64)
	return time.Duration(secs * float64(time.Second))
}

func formatDuration(d time.Duration) string {
	if d <= 0 {
		return "—"
	}
	days := int(d.Hours()) / 24
	hours := int(d.Hours()) % 24
	mins := int(d.Minutes()) % 60
	return fmt.Sprintf("%dd %dh %dm", days, hours, mins)
}

func readDefaultGateway() string {
	data, err := os.ReadFile("/proc/net/route")
	if err != nil {
		return ""
	}
	lines := strings.Split(string(data), "\n")
	for i, line := range lines {
		if i == 0 {
			continue // header
		}
		fields := strings.Fields(line)
		if len(fields) < 3 {
			continue
		}
		if fields[1] == "00000000" {
			// Default route, gateway is in hex little-endian
			gwHex := fields[2]
			if len(gwHex) == 8 {
				b := make([]byte, 4)
				for j := 0; j < 4; j++ {
					v, _ := strconv.ParseUint(gwHex[j*2:j*2+2], 16, 8)
					b[3-j] = byte(v)
				}
				return net.IP(b).String()
			}
		}
	}
	return ""
}

// ─── System Logs API ─────────────────────────────────────────────────────────

type SystemLogsResponse struct {
	Timestamp  string     `json:"timestamp"`
	OpLogs     []LogEntry `json:"op_logs"`
	AlarmLogs  []LogEntry `json:"alarm_logs"`
	OpTotal    int        `json:"op_total"`
	AlarmTotal int        `json:"alarm_total"`
}

type LogEntry struct {
	Time    string `json:"time"`
	Level   string `json:"level"`
	Source  string `json:"source"`
	Message string `json:"message"`
}

func systemLogsHandler(logFile string) http.HandlerFunc {
	return func(w http.ResponseWriter, _ *http.Request) {
		resp := SystemLogsResponse{
			Timestamp: time.Now().Format("2006-01-02 15:04:05"),
		}

		// Read agent log file (last 200 lines)
		entries := readLogFile(logFile, 200)
		for _, e := range entries {
			if e.Level == "ERROR" || e.Level == "WARN" {
				resp.AlarmLogs = append(resp.AlarmLogs, e)
			} else {
				resp.OpLogs = append(resp.OpLogs, e)
			}
		}
		resp.OpTotal = len(resp.OpLogs)
		resp.AlarmTotal = len(resp.AlarmLogs)

		// Also read system journal if available
		sysLogs := readJournalctl(50)
		resp.OpLogs = append(sysLogs, resp.OpLogs...)
		resp.OpTotal = len(resp.OpLogs)

		writeJSON(w, http.StatusOK, resp)
	}
}

func readLogFile(path string, maxLines int) []LogEntry {
	if path == "" {
		return nil
	}
	f, err := os.Open(path)
	if err != nil {
		return nil
	}
	defer f.Close()

	var lines []string
	scanner := bufio.NewScanner(f)
	scanner.Buffer(make([]byte, 0, 256*1024), 256*1024)
	for scanner.Scan() {
		lines = append(lines, scanner.Text())
		if len(lines) > maxLines*2 {
			lines = lines[len(lines)-maxLines:]
		}
	}
	// Take last maxLines
	start := 0
	if len(lines) > maxLines {
		start = len(lines) - maxLines
	}
	lines = lines[start:]

	var entries []LogEntry
	for _, line := range lines {
		e := parseLogLine(line)
		if e.Message != "" {
			entries = append(entries, e)
		}
	}
	return entries
}

func parseLogLine(line string) LogEntry {
	// Expected format: time=2026-07-10T09:17:34.541+08:00 level=INFO msg=starting svc=netsentry-agent ...
	e := LogEntry{}
	// Extract time
	if idx := strings.Index(line, "time="); idx >= 0 {
		rest := line[idx+5:]
		end := strings.Index(rest, " ")
		if end > 0 {
			e.Time = rest[:end]
		}
	}
	// Extract level
	if idx := strings.Index(line, "level="); idx >= 0 {
		rest := line[idx+6:]
		end := strings.Index(rest, " ")
		if end > 0 {
			e.Level = rest[:end]
		}
	}
	// Extract msg
	if idx := strings.Index(line, "msg="); idx >= 0 {
		rest := line[idx+4:]
		end := strings.Index(rest, " ")
		if end > 0 {
			e.Message = rest[:end]
		} else {
			e.Message = rest
		}
	}
	// Extract source (svc=)
	if idx := strings.Index(line, "svc="); idx >= 0 {
		rest := line[idx+4:]
		end := strings.Index(rest, " ")
		if end > 0 {
			e.Source = rest[:end]
		}
	}
	if e.Time == "" {
		e.Time = time.Now().Format("2006-01-02T15:04:05")
	}
	if e.Level == "" {
		e.Level = "INFO"
	}
	return e
}

func readJournalctl(maxLines int) []LogEntry {
	journalctlPath, err := exec.LookPath("journalctl")
	if err != nil {
		return nil
	}
	cmd := exec.Command(journalctlPath, "-n", strconv.Itoa(maxLines), "--no-pager", "-o", "short-iso")
	output, err := cmd.CombinedOutput()
	if err != nil {
		return nil
	}
	var entries []LogEntry
	for _, line := range strings.Split(string(output), "\n") {
		if len(line) < 20 {
			continue
		}
		// Format: 2026-07-10T09:17:34+0800 [PID] service: message
		e := LogEntry{
			Time:    line[:25],
			Message: strings.TrimSpace(line[25:]),
			Level:   "INFO",
		}
		if strings.Contains(e.Message, "error") || strings.Contains(e.Message, "failed") {
			e.Level = "ERROR"
		} else if strings.Contains(e.Message, "warn") {
			e.Level = "WARN"
		}
		entries = append(entries, e)
	}
	return entries
}
