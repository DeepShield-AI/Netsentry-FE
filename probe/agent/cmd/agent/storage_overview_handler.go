package main

import (
	"bufio"
	"fmt"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"
)

// ─── Types ───────────────────────────────────────────────────────────────────

type StorageOverviewResponse struct {
	Timestamp string         `json:"timestamp"`
	Summary   StorageSummary `json:"summary"`
	Pools     []StoragePool  `json:"pools"`
	Disks     []DiskInfo     `json:"disks"`
	ReadBps   uint64         `json:"read_bps"`
	WriteBps  uint64         `json:"write_bps"`
}

type StorageSummary struct {
	TotalBytes uint64  `json:"total_bytes"`
	UsedBytes  uint64  `json:"used_bytes"`
	FreeBytes  uint64  `json:"free_bytes"`
	TotalStr   string  `json:"total_str"`
	UsedStr    string  `json:"used_str"`
	FreeStr    string  `json:"free_str"`
	UsedPct    float64 `json:"used_pct"`
}

type StoragePool struct {
	Name       string  `json:"name"`
	MountPoint string  `json:"mount_point"`
	Device     string  `json:"device"`
	FsType     string  `json:"fs_type"`
	TotalBytes uint64  `json:"total_bytes"`
	UsedBytes  uint64  `json:"used_bytes"`
	FreeBytes  uint64  `json:"free_bytes"`
	TotalStr   string  `json:"total_str"`
	UsedStr    string  `json:"used_str"`
	FreeStr    string  `json:"free_str"`
	UsedPct    float64 `json:"used_pct"`
}

type DiskInfo struct {
	Name       string  `json:"name"`
	Model      string  `json:"model"`
	Serial     string  `json:"serial"`
	Firmware   string  `json:"firmware"`
	Capacity   string  `json:"capacity"`
	RPM        string  `json:"rpm"`
	IsSSD      bool    `json:"is_ssd"`
	Health     string  `json:"health"`
	BadSectors int     `json:"bad_sectors"`
	Temp       string  `json:"temp"`
	ReadBps    uint64  `json:"read_bps"`
	WriteBps   uint64  `json:"write_bps"`
	IOBusyPct  float64 `json:"io_busy_pct"`
}

// ─── Disk IO rate tracking (for delta computation) ───────────────────────────

type diskIOCounter struct {
	readSectors  uint64
	writeSectors uint64
	readTimeMs   uint64
	writeTimeMs  uint64
	ts           time.Time
}

var (
	diskIOPrevMu sync.Mutex
	diskIOPrev   map[string]diskIOCounter
)

func init() {
	diskIOPrev = make(map[string]diskIOCounter)
}

// ─── Handler ─────────────────────────────────────────────────────────────────

func storageOverviewHandler() http.HandlerFunc {
	return func(w http.ResponseWriter, _ *http.Request) {
		resp := StorageOverviewResponse{
			Timestamp: time.Now().Format("2006-01-02 15:04:05"),
		}

		// 1. Parse /proc/mounts for real filesystems → storage pools
		pools := readMounts()
		resp.Pools = pools

		// 2. Aggregate summary across all pools
		var total, used, free uint64
		seen := make(map[string]bool)
		for _, p := range pools {
			if seen[p.MountPoint] {
				continue
			}
			seen[p.MountPoint] = true
			total += p.TotalBytes
			used += p.UsedBytes
			free += p.FreeBytes
		}
		resp.Summary = StorageSummary{
			TotalBytes: total,
			UsedBytes:  used,
			FreeBytes:  free,
			TotalStr:   humanBytes(total),
			UsedStr:    humanBytes(used),
			FreeStr:    humanBytes(free),
		}
		if total > 0 {
			resp.Summary.UsedPct = float64(used) / float64(total) * 100
		}

		// 3. Read physical disks from /sys/block
		disks, totalReadBps, totalWriteBps := readPhysicalDisks()
		resp.Disks = disks
		resp.ReadBps = totalReadBps
		resp.WriteBps = totalWriteBps

		writeJSON(w, http.StatusOK, resp)
	}
}

// ─── /proc/mounts parsing ────────────────────────────────────────────────────

func readMounts() []StoragePool {
	f, err := os.Open("/proc/mounts")
	if err != nil {
		return nil
	}
	defer f.Close()

	var pools []StoragePool
	scanner := bufio.NewScanner(f)
	for scanner.Scan() {
		fields := strings.Fields(scanner.Text())
		if len(fields) < 4 {
			continue
		}
		device := fields[0]
		mountPoint := fields[1]
		fsType := fields[2]

		// Only real filesystems
		if !isRealFs(fsType) {
			continue
		}
		// Skip pseudo devices
		if strings.HasPrefix(device, "overlay") || strings.HasPrefix(device, "shm") ||
			strings.HasPrefix(device, "tmpfs") || strings.HasPrefix(device, "devtmpfs") {
			continue
		}

		var stat syscall.Statfs_t
		if err := syscall.Statfs(mountPoint, &stat); err != nil {
			continue
		}
		total := stat.Blocks * uint64(stat.Bsize)
		free := stat.Bavail * uint64(stat.Bsize)
		used := total - free
		if total == 0 {
			continue
		}

		pct := float64(used) / float64(total) * 100
		name := mountPoint
		if name == "/" {
			name = "root"
		}

		pools = append(pools, StoragePool{
			Name:       name,
			MountPoint: mountPoint,
			Device:     device,
			FsType:     fsType,
			TotalBytes: total,
			UsedBytes:  used,
			FreeBytes:  free,
			TotalStr:   humanBytes(total),
			UsedStr:    humanBytes(used),
			FreeStr:    humanBytes(free),
			UsedPct:    pct,
		})
	}
	return pools
}

func isRealFs(fsType string) bool {
	switch fsType {
	case "ext4", "ext3", "ext2", "xfs", "btrfs", "zfs", "f2fs", "ntfs", "vfat", "exfat", "fuse.s3fs":
		return true
	}
	return false
}

// ─── Physical disk info from /sys/block ──────────────────────────────────────

func readPhysicalDisks() ([]DiskInfo, uint64, uint64) {
	entries, err := os.ReadDir("/sys/block")
	if err != nil {
		return nil, 0, 0
	}

	var disks []DiskInfo
	var totalReadBps, totalWriteBps uint64
	now := time.Now()

	// Read /proc/diskstats for IO counters
	diskStats := readDiskStats()

	diskIOPrevMu.Lock()
	defer diskIOPrevMu.Unlock()

	for _, entry := range entries {
		name := entry.Name()
		// Skip loop, ram, fd, sr (cdrom) devices
		if strings.HasPrefix(name, "loop") || strings.HasPrefix(name, "ram") ||
			strings.HasPrefix(name, "fd") || strings.HasPrefix(name, "sr") {
			continue
		}

		basePath := "/sys/block/" + name

		// Capacity from /sys/block/<dev>/size (in 512-byte sectors)
		sizeSectors := readSysUint64(basePath + "/size")
		capacityBytes := sizeSectors * 512
		capacityStr := humanBytes(capacityBytes)

		// Rotational flag
		rotational := readSysString(basePath + "/queue/rotational")
		isSSD := strings.TrimSpace(rotational) == "0"
		rpm := ""
		if !isSSD {
			rpm = "7200"
		}

		// Model and serial
		model := readSysString(basePath + "/device/model")
		serial := readSysString(basePath + "/device/serial")
		firmware := readSysString(basePath + "/device/rev")

		model = strings.TrimSpace(model)
		serial = strings.TrimSpace(serial)
		firmware = strings.TrimSpace(firmware)
		if model == "" {
			model = "—"
		}
		if serial == "" {
			serial = "—"
		}
		if firmware == "" {
			firmware = "—"
		}

		// Temperature from hwmon (if available)
		temp := readDiskTemp(name)

		// Health via SMART (try smartctl, fallback to "正常")
		health, badSectors := readSmartHealth(name)

		// IO rates from /proc/diskstats delta
		var readBps, writeBps uint64
		var ioBusyPct float64
		if ds, ok := diskStats[name]; ok {
			prev, hasPrev := diskIOPrev[name]
			if hasPrev {
				elapsed := now.Sub(prev.ts).Seconds()
				if elapsed > 0 {
					// diskstats sectors are 512 bytes
					readDelta := ds.readSectors - prev.readSectors
					writeDelta := ds.writeSectors - prev.writeSectors
					readBps = uint64(float64(readDelta*512) / elapsed)
					writeBps = uint64(float64(writeDelta*512) / elapsed)
					ioBusyPct = float64(ds.readTimeMs+ds.writeTimeMs-prev.readTimeMs-prev.writeTimeMs) / (elapsed * 10)
					if ioBusyPct > 100 {
						ioBusyPct = 100
					}
				}
			}
			diskIOPrev[name] = diskIOCounter{
				readSectors:  ds.readSectors,
				writeSectors: ds.writeSectors,
				readTimeMs:   ds.readTimeMs,
				writeTimeMs:  ds.writeTimeMs,
				ts:           now,
			}
		}

		totalReadBps += readBps
		totalWriteBps += writeBps

		disks = append(disks, DiskInfo{
			Name:       name,
			Model:      model,
			Serial:     serial,
			Firmware:   firmware,
			Capacity:   capacityStr,
			RPM:        rpm,
			IsSSD:      isSSD,
			Health:     health,
			BadSectors: badSectors,
			Temp:       temp,
			ReadBps:    readBps,
			WriteBps:   writeBps,
			IOBusyPct:  ioBusyPct,
		})
	}

	return disks, totalReadBps, totalWriteBps
}

// ─── /proc/diskstats parsing ─────────────────────────────────────────────────

type diskStatEntry struct {
	readSectors  uint64
	writeSectors uint64
	readTimeMs   uint64
	writeTimeMs  uint64
}

func readDiskStats() map[string]diskStatEntry {
	f, err := os.Open("/proc/diskstats")
	if err != nil {
		return nil
	}
	defer f.Close()

	result := make(map[string]diskStatEntry)
	scanner := bufio.NewScanner(f)
	for scanner.Scan() {
		fields := strings.Fields(scanner.Text())
		if len(fields) < 14 {
			continue
		}
		// Field 3 = device name
		// Field 6 = sectors read
		// Field 7 = time spent reading (ms)
		// Field 10 = sectors written
		// Field 11 = time spent writing (ms)
		name := fields[2]
		readSectors, _ := strconv.ParseUint(fields[5], 10, 64)
		readTimeMs, _ := strconv.ParseUint(fields[6], 10, 64)
		writeSectors, _ := strconv.ParseUint(fields[9], 10, 64)
		writeTimeMs, _ := strconv.ParseUint(fields[10], 10, 64)
		result[name] = diskStatEntry{
			readSectors:  readSectors,
			writeSectors: writeSectors,
			readTimeMs:   readTimeMs,
			writeTimeMs:  writeTimeMs,
		}
	}
	return result
}

// ─── Disk temperature from hwmon ─────────────────────────────────────────────

func readDiskTemp(devName string) string {
	// Try /sys/class/hwmon/hwmon*/temp*_label + temp*_input
	hwmonDir := "/sys/class/hwmon"
	entries, err := os.ReadDir(hwmonDir)
	if err != nil {
		return "—"
	}
	for _, e := range entries {
		hwmonPath := filepath.Join(hwmonDir, e.Name())
		// Check if this hwmon corresponds to our disk
		nameFile := filepath.Join(hwmonPath, "name")
		nameBytes, err := os.ReadFile(nameFile)
		if err != nil {
			continue
		}
		hwmonName := strings.TrimSpace(string(nameBytes))
		// Disk hwmon names often contain the device name
		if !strings.Contains(hwmonName, devName) && hwmonName != "nvme" && hwmonName != "drivetemp" {
			continue
		}

		// Find temp*_label that matches, or just read temp1_input
		tempInputs, _ := filepath.Glob(filepath.Join(hwmonPath, "temp*_input"))
		tempLabels, _ := filepath.Glob(filepath.Join(hwmonPath, "temp*_label"))

		for i, tempInput := range tempInputs {
			label := ""
			if i < len(tempLabels) {
				labelBytes, _ := os.ReadFile(tempLabels[i])
				label = strings.TrimSpace(string(labelBytes))
			}
			// Prefer "Composite" or "Temperature" labels
			if label == "" || strings.Contains(strings.ToLower(label), "temp") ||
				strings.Contains(strings.ToLower(label), "composite") {
				tempBytes, err := os.ReadFile(tempInput)
				if err != nil {
					continue
				}
				tempMilli, _ := strconv.ParseFloat(strings.TrimSpace(string(tempBytes)), 64)
				return fmt.Sprintf("%.0f °C", tempMilli/1000)
			}
		}
		// If no label matched, try first temp input
		if len(tempInputs) > 0 {
			tempBytes, err := os.ReadFile(tempInputs[0])
			if err == nil {
				tempMilli, _ := strconv.ParseFloat(strings.TrimSpace(string(tempBytes)), 64)
				return fmt.Sprintf("%.0f °C", tempMilli/1000)
			}
		}
	}
	return "—"
}

// ─── SMART health via smartctl ───────────────────────────────────────────────

func readSmartHealth(devName string) (string, int) {
	smartctlPath := "/usr/sbin/smartctl"
	if _, err := os.Stat(smartctlPath); err != nil {
		if p, err2 := exec.LookPath("smartctl"); err2 == nil {
			smartctlPath = p
		} else {
			return "正常", 0
		}
	}

	cmd := exec.Command(smartctlPath, "-H", "-A", "/dev/"+devName)
	output, err := cmd.CombinedOutput()
	if err != nil {
		return "未知", 0
	}

	health := "正常"
	badSectors := 0

	lines := strings.Split(string(output), "\n")
	for _, line := range lines {
		// SMART overall-health: PASSED/FAILED
		if strings.Contains(line, "overall-health") || strings.Contains(line, "SMART Health Status") {
			if strings.Contains(line, "PASSED") || strings.Contains(line, "OK") {
				health = "正常"
			} else if strings.Contains(line, "FAILED") {
				health = "异常"
			}
		}
		// Reallocated_Sector_Ct (ID 5) — raw value = bad sectors
		if strings.Contains(line, "Reallocated_Sector_Ct") || strings.Contains(line, "Reallocated Sector Count") {
			fields := strings.Fields(line)
			if len(fields) > 0 {
				// Last field is typically the raw value
				rawVal, err := strconv.Atoi(fields[len(fields)-1])
				if err == nil && rawVal > 0 {
					badSectors = rawVal
					if rawVal > 0 {
						health = "警告"
					}
				}
			}
		}
		// NVMe: Media and Data Integrity Errors
		if strings.Contains(line, "Media and Data Integrity Errors") {
			fields := strings.Fields(line)
			if len(fields) > 0 {
				val, err := strconv.Atoi(fields[len(fields)-1])
				if err == nil && val > 0 {
					health = "异常"
					badSectors = val
				}
			}
		}
	}

	return health, badSectors
}

// ─── Helpers ─────────────────────────────────────────────────────────────────

func readSysString(path string) string {
	b, err := os.ReadFile(path)
	if err != nil {
		return ""
	}
	return string(b)
}

func readSysUint64(path string) uint64 {
	s := strings.TrimSpace(readSysString(path))
	v, _ := strconv.ParseUint(s, 10, 64)
	return v
}
