package main

// tune.go — 硬件感知自动调优。
//
// 根据部署机器的 NIC 速率、CPU 核数、/dev/shm 可用空间、数据盘可用空间
// 自动计算最佳配置参数，避免 IPC 速率不匹配导致的高丢包率和 worker 假卡死。
//
// 用法：
//   agent --config config.yaml --tune [--iface eth0] [--apply]
//
// --apply 会直接将推荐值写入 config.yaml，否则仅打印建议。

import (
	"encoding/json"
	"fmt"
	"math/bits"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"syscall"

	yaml "go.yaml.in/yaml/v3"
)

// HWProfile holds detected hardware capabilities.
type HWProfile struct {
	Iface        string `json:"iface"`
	NICSpeedMbps int    `json:"nic_speed_mbps"` // 0 = unknown
	NICQueues    int    `json:"nic_queues"`     // combined RSS queues
	CPUCores     int    `json:"cpu_cores"`      // online cores
	TotalRAMMB   int    `json:"total_ram_mb"`
	ShmFreeMB    int    `json:"shm_free_mb"`  // /dev/shm available
	DataDiskMB   int    `json:"data_disk_mb"` // pcap.dir partition free space
}

// TuneResult holds the recommended configuration values.
type TuneResult struct {
	Workers                  int    `json:"workers" yaml:"workers"`
	ReservedCores            int    `json:"reserved_cores" yaml:"-"` // cores left for agent/OS/system
	BlockSize                int    `json:"block_size" yaml:"block_size"`
	BlockCount               int    `json:"block_count" yaml:"block_count"`
	FrameSize                int    `json:"frame_size" yaml:"frame_size"`
	FlowTableSizePerCore     int    `json:"flow_table_size_per_core" yaml:"flow_table_size_per_core"`
	RingCapacity             int    `json:"ring_capacity" yaml:"ring_capacity"`
	RingSlotSize             int    `json:"ring_slot_size" yaml:"ring_slot_size"`
	IpcBackpressureThreshold int    `json:"ipc_backpressure_threshold" yaml:"ipc_backpressure_threshold"`
	PcapMaxDiskMB            int    `json:"pcap_max_disk_mb" yaml:"pcap_max_disk_mb"`
	CHQueueCap               int    `json:"clickhouse_queue_cap" yaml:"clickhouse_queue_cap"`
	Reason                   string `json:"tier" yaml:"-"` // descriptive tier label
}

// DetectHardware probes the local system for performance-relevant specs.
func DetectHardware(iface, pcapDir, shmDir string) HWProfile {
	p := HWProfile{
		Iface:    iface,
		CPUCores: runtime.NumCPU(),
	}

	// ─── NIC speed ─────────────────────────────────────────────────────
	p.NICSpeedMbps = readNICSpeed(iface)
	p.NICQueues = readNICQueues(iface)

	// ─── RAM ───────────────────────────────────────────────────────────
	p.TotalRAMMB = readTotalRAM()

	// ─── SHM free space ────────────────────────────────────────────────
	p.ShmFreeMB = readFreeSpace(shmDir)

	// ─── Data disk free ────────────────────────────────────────────────
	if pcapDir != "" {
		p.DataDiskMB = readFreeSpace(pcapDir)
	}

	return p
}

// ComputeTuning calculates optimal values from the hardware profile.
func ComputeTuning(hw HWProfile) TuneResult {
	r := TuneResult{
		BlockSize:    1048576, // 1 MB — proven default
		FrameSize:    2048,
		RingSlotSize: 2048,
	}

	// ─── Workers ───────────────────────────────────────────────────────
	// CRITICAL: reserve cores for agent (Go runtime), ClickHouse writer,
	// nDPI analysis, and OS kernel tasks. Without headroom the capture
	// workers starve everything else → system freeze.
	//
	// Policy:
	//   ≤ 2 cores  → 1 worker (reserve 1 for agent/OS)
	//   3-4 cores  → cores-1 workers (reserve 1)
	//   5-8 cores  → cores-2 workers (reserve 2)
	//   9-16 cores → 75% of cores (reserve 25%)
	//   17+ cores  → 75% of cores, capped at 24
	var reserved int
	switch {
	case hw.CPUCores <= 2:
		reserved = 1
	case hw.CPUCores <= 4:
		reserved = 1
	case hw.CPUCores <= 8:
		reserved = 2
	default:
		// Reserve 25% of cores, minimum 2.
		reserved = hw.CPUCores / 4
		if reserved < 2 {
			reserved = 2
		}
	}
	workers := hw.CPUCores - reserved
	if hw.NICQueues > 0 && hw.NICQueues < workers {
		workers = hw.NICQueues
	}
	if workers < 1 {
		workers = 1
	}
	if workers > 24 {
		workers = 24 // hard cap — leave breathing room even on big boxes
	}
	r.Workers = workers
	r.ReservedCores = reserved

	// ─── Classify NIC speed tier ───────────────────────────────────────
	speedMbps := hw.NICSpeedMbps
	if speedMbps <= 0 {
		speedMbps = 1000 // assume 1G if unknown
		r.Reason = "1G（默认，未检测到网卡速率）"
	}

	switch {
	case speedMbps <= 1000:
		r.Reason = fmt.Sprintf("%dM — 低速网卡", speedMbps)
	case speedMbps <= 10000:
		r.Reason = fmt.Sprintf("%dM — 万兆网卡", speedMbps)
	case speedMbps <= 25000:
		r.Reason = fmt.Sprintf("%dM — 25G 网卡", speedMbps)
	case speedMbps <= 40000:
		r.Reason = fmt.Sprintf("%dM — 40G 网卡", speedMbps)
	default:
		r.Reason = fmt.Sprintf("%dM — 超高速网卡", speedMbps)
	}

	// ─── AF_PACKET block_count ─────────────────────────────────────────
	// More blocks = more kernel buffering before drops.
	// 1G: 64, 10G: 128, 25G: 192, 40G+: 256
	gbps := (speedMbps + 999) / 1000
	blockCount := gbps * 16
	blockCount = clampInt(blockCount, 32, 512)
	r.BlockCount = blockCount

	// ─── Flow table size per core ──────────────────────────────────────
	// Higher bandwidth → more concurrent flows.
	flowSize := gbps * 16384
	flowSize = nextPow2(flowSize)
	flowSize = clampInt(flowSize, 16384, 524288)
	r.FlowTableSizePerCore = flowSize

	// ─── IPC ring_capacity ─────────────────────────────────────────────
	// Target: buffer ~0.5s of per-worker packet rate.
	// Estimate pps: speed_bps / (8 * avg_pkt_size). avg ~600 bytes.
	totalPPS := int64(speedMbps) * 1_000_000 / (8 * 600)
	perWorkerPPS := totalPPS / int64(workers)
	ringCap := int(perWorkerPPS / 2) // 0.5s buffer
	ringCap = nextPow2(ringCap)
	ringCap = clampInt(ringCap, 8192, 1048576)

	// Bound by available SHM: leave 30% headroom.
	if hw.ShmFreeMB > 0 {
		maxSlots := int64(hw.ShmFreeMB) * 1024 * 1024 * 7 / 10 / int64(workers) / int64(r.RingSlotSize)
		maxCap := int(maxSlots)
		maxCap = prevPow2(maxCap)
		if maxCap < ringCap && maxCap >= 8192 {
			ringCap = maxCap
		}
	}
	r.RingCapacity = ringCap

	// ─── IPC backpressure threshold ────────────────────────────────────
	// Scale with ring capacity — activate backpressure after ~2x ring worth
	// of consecutive drops (short burst tolerance).
	bpThreshold := ringCap * 2
	bpThreshold = clampInt(bpThreshold, 10000, 1000000)
	r.IpcBackpressureThreshold = bpThreshold

	// ─── PCAP disk budget ──────────────────────────────────────────────
	// Use 70% of data disk, cap at 102400 MB (100 GB).
	if hw.DataDiskMB > 0 {
		diskBudget := hw.DataDiskMB * 7 / 10
		diskBudget = clampInt(diskBudget, 1024, 102400)
		r.PcapMaxDiskMB = diskBudget
	} else {
		r.PcapMaxDiskMB = 4096 // safe default
	}

	// ─── ClickHouse queue_cap ──────────────────────────────────────────
	chQueue := gbps * 8192
	chQueue = clampInt(chQueue, 16384, 131072)
	r.CHQueueCap = chQueue

	return r
}

// PrintReport prints a human-readable tuning report.
func PrintReport(hw HWProfile, r TuneResult) {
	hdr := "╔════════════════════════════════════════════════════════════╗"
	mid := "╠════════════════════════════════════════════════════════════╣"
	bot := "╚════════════════════════════════════════════════════════════╝"

	fmt.Println(hdr)
	fmt.Println("║          NetSentry 自动调优报告                            ║")
	fmt.Println(mid)
	fmt.Println("║  硬件检测                                                  ║")
	fmt.Println(mid)
	fmt.Printf("  网卡:        %s\n", hw.Iface)
	fmt.Printf("  链路速率:    %s\n", formatSpeed(hw.NICSpeedMbps))
	fmt.Printf("  RSS 队列:    %d\n", hw.NICQueues)
	fmt.Printf("  CPU 核数:    %d\n", hw.CPUCores)
	fmt.Printf("  总内存:      %d MB\n", hw.TotalRAMMB)
	fmt.Printf("  SHM 可用:    %d MB (%s)\n", hw.ShmFreeMB, "/dev/shm")
	fmt.Printf("  数据盘可用:  %d MB\n", hw.DataDiskMB)
	fmt.Println(mid)
	fmt.Println("║  推荐配置                                                  ║")
	fmt.Println(mid)
	fmt.Printf("  速率档位:                  %s\n", r.Reason)
	fmt.Println()
	fmt.Println("  [capture]")
	fmt.Printf("    workers:                 %d  (预留 %d 核给 agent/OS)\n", r.Workers, r.ReservedCores)
	fmt.Printf("    block_size:              %d  (%.0f MB)\n", r.BlockSize, float64(r.BlockSize)/1048576)
	fmt.Printf("    block_count:             %d\n", r.BlockCount)
	fmt.Printf("    frame_size:              %d\n", r.FrameSize)
	fmt.Printf("    flow_table_size_per_core: %d\n", r.FlowTableSizePerCore)
	fmt.Printf("    ipc_backpressure_threshold: %d\n", r.IpcBackpressureThreshold)
	fmt.Println()
	fmt.Println("  [ipc]")
	fmt.Printf("    ring_capacity:           %d  (每 worker %.0f MB SHM)\n",
		r.RingCapacity, float64(r.RingCapacity)*float64(r.RingSlotSize)/1048576)
	fmt.Printf("    ring_slot_size:          %d\n", r.RingSlotSize)
	shmTotal := float64(r.RingCapacity) * float64(r.RingSlotSize) * float64(r.Workers) / 1048576
	fmt.Printf("    总 SHM 用量:             %.0f MB (%d workers)\n", shmTotal, r.Workers)
	fmt.Println()
	fmt.Println("  [pcap]")
	fmt.Printf("    max_disk_mb:             %d  (%.1f GB)\n", r.PcapMaxDiskMB, float64(r.PcapMaxDiskMB)/1024)
	fmt.Println()
	fmt.Println("  [clickhouse]")
	fmt.Printf("    queue_cap:               %d\n", r.CHQueueCap)
	fmt.Println(bot)
}

// ApplyTuning writes the recommended values into the config file.
func ApplyTuning(cfgPath string, r TuneResult) error {
	data, err := os.ReadFile(cfgPath)
	if err != nil {
		return fmt.Errorf("read config: %w", err)
	}

	// Parse as generic YAML to preserve structure and comments as much as possible.
	var root yaml.Node
	if err := yaml.Unmarshal(data, &root); err != nil {
		return fmt.Errorf("parse config YAML: %w", err)
	}

	if root.Kind != yaml.DocumentNode || len(root.Content) == 0 {
		return fmt.Errorf("unexpected YAML structure")
	}
	top := root.Content[0] // mapping node

	// Helper to set a value in a nested mapping.
	setVal := func(section, key string, val int) {
		sec := findMapKey(top, section)
		if sec == nil {
			return
		}
		setMapInt(sec, key, val)
	}

	setVal("capture", "block_count", r.BlockCount)
	setVal("capture", "flow_table_size_per_core", r.FlowTableSizePerCore)
	setVal("capture", "ipc_backpressure_threshold", r.IpcBackpressureThreshold)
	setVal("ipc", "ring_capacity", r.RingCapacity)
	setVal("pcap", "max_disk_mb", r.PcapMaxDiskMB)
	setVal("clickhouse", "queue_cap", r.CHQueueCap)

	out, err := yaml.Marshal(&root)
	if err != nil {
		return fmt.Errorf("marshal config: %w", err)
	}

	if err := os.WriteFile(cfgPath, out, 0644); err != nil {
		return fmt.Errorf("write config: %w", err)
	}
	return nil
}

// ApplyTuningSimple writes the recommended values using line-level text replacement
// to preserve comments and formatting better than YAML re-marshal.
func ApplyTuningSimple(cfgPath string, r TuneResult) error {
	data, err := os.ReadFile(cfgPath)
	if err != nil {
		return fmt.Errorf("read config: %w", err)
	}
	content := string(data)

	replacements := []struct {
		key string
		val int
	}{
		{"block_count:", r.BlockCount},
		{"flow_table_size_per_core:", r.FlowTableSizePerCore},
		{"ipc_backpressure_threshold:", r.IpcBackpressureThreshold},
		{"ring_capacity:", r.RingCapacity},
		{"max_disk_mb:", r.PcapMaxDiskMB},
		{"queue_cap:", r.CHQueueCap},
	}

	lines := strings.Split(content, "\n")
	for i, line := range lines {
		trimmed := strings.TrimSpace(line)
		for _, rep := range replacements {
			if strings.HasPrefix(trimmed, rep.key) {
				indent := line[:len(line)-len(strings.TrimLeft(line, " \t"))]
				lines[i] = fmt.Sprintf("%s%s %d", indent, rep.key, rep.val)
				break
			}
		}
	}

	result := strings.Join(lines, "\n")
	if err := os.WriteFile(cfgPath, []byte(result), 0644); err != nil {
		return fmt.Errorf("write config: %w", err)
	}
	return nil
}

// ExportJSON outputs the profile and recommendation as JSON.
func ExportJSON(hw HWProfile, r TuneResult) string {
	m := map[string]interface{}{
		"hardware":    hw,
		"recommended": r,
	}
	b, _ := json.MarshalIndent(m, "", "  ")
	return string(b)
}

// ───── Hardware detection helpers ──────────────────────────────────────

func readNICSpeed(iface string) int {
	// Try sysfs first (most reliable for physical NICs).
	path := fmt.Sprintf("/sys/class/net/%s/speed", iface)
	data, err := os.ReadFile(path)
	if err == nil {
		s := strings.TrimSpace(string(data))
		if v, err := strconv.Atoi(s); err == nil && v > 0 {
			return v
		}
	}
	// Fallback: ethtool
	out, err := exec.Command("ethtool", iface).Output()
	if err == nil {
		for _, line := range strings.Split(string(out), "\n") {
			line = strings.TrimSpace(line)
			if strings.HasPrefix(line, "Speed:") {
				// "Speed: 10000Mb/s"
				s := strings.TrimPrefix(line, "Speed:")
				s = strings.TrimSpace(s)
				s = strings.TrimSuffix(s, "Mb/s")
				s = strings.TrimSuffix(s, "Gb/s")
				if strings.Contains(line, "Gb/s") {
					if v, err := strconv.Atoi(s); err == nil {
						return v * 1000
					}
				}
				if v, err := strconv.Atoi(s); err == nil {
					return v
				}
			}
		}
	}
	return 0
}

func readNICQueues(iface string) int {
	// ethtool -l <iface> → "Combined: N"
	out, err := exec.Command("ethtool", "-l", iface).Output()
	if err != nil {
		return 0
	}
	// Parse "Current hardware settings" section.
	inCurrent := false
	for _, line := range strings.Split(string(out), "\n") {
		if strings.Contains(line, "Current hardware settings") {
			inCurrent = true
			continue
		}
		if strings.Contains(line, "Pre-set maximums") {
			inCurrent = false
			continue
		}
		if inCurrent && strings.HasPrefix(strings.TrimSpace(line), "Combined:") {
			parts := strings.Fields(line)
			if len(parts) >= 2 {
				if v, err := strconv.Atoi(parts[len(parts)-1]); err == nil && v > 0 {
					return v
				}
			}
		}
	}
	// Fallback: count /sys/class/net/<iface>/queues/rx-*
	pattern := fmt.Sprintf("/sys/class/net/%s/queues/rx-*", iface)
	matches, _ := filepath.Glob(pattern)
	if len(matches) > 0 {
		return len(matches)
	}
	return 0
}

func readTotalRAM() int {
	var info syscall.Sysinfo_t
	if err := syscall.Sysinfo(&info); err != nil {
		return 0
	}
	return int(info.Totalram * uint64(info.Unit) / (1024 * 1024))
}

func readFreeSpace(dir string) int {
	// Ensure directory exists for stat.
	if _, err := os.Stat(dir); os.IsNotExist(err) {
		// Try parent.
		dir = filepath.Dir(dir)
	}
	var stat syscall.Statfs_t
	if err := syscall.Statfs(dir, &stat); err != nil {
		return 0
	}
	freeMB := int(stat.Bavail * uint64(stat.Bsize) / (1024 * 1024))
	return freeMB
}

// ───── Math helpers ────────────────────────────────────────────────────

func nextPow2(v int) int {
	if v <= 0 {
		return 1
	}
	v--
	v = 1 << bits.Len(uint(v))
	return v
}

func prevPow2(v int) int {
	if v <= 0 {
		return 1
	}
	return 1 << (bits.Len(uint(v)) - 1)
}

func clampInt(v, lo, hi int) int {
	if v < lo {
		return lo
	}
	if v > hi {
		return hi
	}
	return v
}

func formatSpeed(mbps int) string {
	if mbps <= 0 {
		return "未知"
	}
	if mbps >= 1000 {
		return fmt.Sprintf("%d Gbps (%d Mbps)", mbps/1000, mbps)
	}
	return fmt.Sprintf("%d Mbps", mbps)
}

// ───── YAML node helpers ──────────────────────────────────────────────

func findMapKey(m *yaml.Node, key string) *yaml.Node {
	if m.Kind != yaml.MappingNode {
		return nil
	}
	for i := 0; i+1 < len(m.Content); i += 2 {
		if m.Content[i].Value == key {
			return m.Content[i+1]
		}
	}
	return nil
}

func setMapInt(m *yaml.Node, key string, val int) {
	if m.Kind != yaml.MappingNode {
		return
	}
	for i := 0; i+1 < len(m.Content); i += 2 {
		if m.Content[i].Value == key {
			m.Content[i+1].Value = strconv.Itoa(val)
			m.Content[i+1].Tag = "!!int"
			return
		}
	}
}
