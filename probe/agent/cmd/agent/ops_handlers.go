package main

import (
	"context"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"time"

	"netsentry/probe/agent/internal/store"
)

// ─── Database Health ────────────────────────────────────────────────────────

type DbHealthResponse struct {
	Status     string        `json:"status"`  // ok / degraded / unreachable
	Reasons    []string      `json:"reasons"` // why not ok
	Latency    string        `json:"latency"` // ping latency
	LatencyMs  float64       `json:"latency_ms"`
	Version    string        `json:"version"` // ClickHouse server version
	Uptime     uint64        `json:"uptime"`  // server uptime seconds
	Tables     []DbTableInfo `json:"tables"`  // per-table sizes
	TotalRows  uint64        `json:"total_rows"`
	TotalBytes uint64        `json:"total_bytes"`
}

type DbTableInfo struct {
	Table    string `json:"table"`
	Rows     uint64 `json:"rows"`
	Bytes    uint64 `json:"bytes"`
	BytesStr string `json:"bytes_str"`
	Parts    uint64 `json:"parts"`
}

func opsDbHealthHandler(ch *store.ClickHouse) http.HandlerFunc {
	return func(w http.ResponseWriter, _ *http.Request) {
		if ch == nil {
			writeJSON(w, http.StatusOK, DbHealthResponse{
				Status:  "unreachable",
				Reasons: []string{"ClickHouse 未配置"},
			})
			return
		}

		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()

		resp := DbHealthResponse{Status: "ok"}
		var reasons []string

		// Ping latency
		start := time.Now()
		err := ch.Ping(ctx)
		lat := time.Since(start)
		resp.Latency = lat.Round(time.Microsecond).String()
		resp.LatencyMs = float64(lat.Microseconds()) / 1000.0

		if err != nil {
			resp.Status = "unreachable"
			reasons = append(reasons, fmt.Sprintf("Ping 失败: %v", err))
			resp.Reasons = reasons
			writeJSON(w, http.StatusOK, resp)
			return
		}

		// Server version
		resp.Version, _ = ch.ServerVersion(ctx)

		// Server uptime
		resp.Uptime, _ = ch.ServerUptime(ctx)

		// Table sizes
		tables, err := ch.TableSizes(ctx)
		if err == nil {
			var totalRows, totalBytes uint64
			for _, t := range tables {
				totalRows += t.Rows
				totalBytes += t.Bytes
				resp.Tables = append(resp.Tables, DbTableInfo{
					Table:    t.Table,
					Rows:     t.Rows,
					Bytes:    t.Bytes,
					BytesStr: humanBytes(t.Bytes),
					Parts:    t.Parts,
				})
			}
			resp.TotalRows = totalRows
			resp.TotalBytes = totalBytes
		}

		// Check for degraded conditions
		if resp.LatencyMs > 500 {
			reasons = append(reasons, fmt.Sprintf("延迟过高 (%.1fms)", resp.LatencyMs))
		}

		if len(reasons) > 0 {
			resp.Status = "degraded"
			resp.Reasons = reasons
		}

		writeJSON(w, http.StatusOK, resp)
	}
}

// ─── Storage Health ─────────────────────────────────────────────────────────

type StorageHealthResponse struct {
	Status       string   `json:"status"` // ok / degraded / critical
	Reasons      []string `json:"reasons"`
	Dir          string   `json:"dir"`
	DiskFree     uint64   `json:"disk_free_bytes"`
	DiskTotal    uint64   `json:"disk_total_bytes"`
	DiskFreeStr  string   `json:"disk_free_str"`
	DiskTotalStr string   `json:"disk_total_str"`
	DiskUsedPct  float64  `json:"disk_used_pct"`
	SegmentCount int      `json:"segment_count"`
	TotalSize    uint64   `json:"total_size_bytes"`
	TotalSizeStr string   `json:"total_size_str"`
	OldestSeg    string   `json:"oldest_segment"`
	NewestSeg    string   `json:"newest_segment"`
	WriteRate    string   `json:"write_rate"` // inferred from recent segments
}

func opsStorageHealthHandler(pcapDir string) http.HandlerFunc {
	return func(w http.ResponseWriter, _ *http.Request) {
		resp := StorageHealthResponse{
			Status: "ok",
			Dir:    pcapDir,
		}
		var reasons []string

		if pcapDir == "" {
			resp.Status = "degraded"
			resp.Reasons = []string{"全流量存储未配置 (pcap-dir 为空)"}
			writeJSON(w, http.StatusOK, resp)
			return
		}

		// Disk stats
		free, total := diskStats(pcapDir)
		resp.DiskFree = free
		resp.DiskTotal = total
		resp.DiskFreeStr = humanBytes(free)
		resp.DiskTotalStr = humanBytes(total)
		if total > 0 {
			resp.DiskUsedPct = float64(total-free) / float64(total) * 100
		}

		// Scan segments (recursive for sharded YYYY/MM/DD/HH/ dirs)
		var totalSize uint64
		var count int
		var oldest, newest string

		err := filepath.WalkDir(pcapDir, func(_ string, d os.DirEntry, err error) error {
			if err != nil || d.IsDir() {
				return nil
			}
			name := d.Name()
			if filepath.Ext(name) != ".pcap" {
				return nil
			}
			count++
			info, err := d.Info()
			if err != nil {
				return nil
			}
			totalSize += uint64(info.Size())
			if oldest == "" || name < oldest {
				oldest = name
			}
			if name > newest {
				newest = name
			}
			return nil
		})
		if err != nil {
			reasons = append(reasons, fmt.Sprintf("目录读取失败: %v", err))
		}

		resp.SegmentCount = count
		resp.TotalSize = totalSize
		resp.TotalSizeStr = humanBytes(totalSize)
		resp.OldestSeg = oldest
		resp.NewestSeg = newest

		// Check health conditions
		if free < 512*1024*1024 { // < 512 MB free
			reasons = append(reasons, fmt.Sprintf("磁盘空间不足 (剩余 %s)", humanBytes(free)))
			resp.Status = "critical"
		} else if free < 2*1024*1024*1024 { // < 2 GB free
			reasons = append(reasons, fmt.Sprintf("磁盘空间偏低 (剩余 %s)", humanBytes(free)))
			if resp.Status == "ok" {
				resp.Status = "degraded"
			}
		}

		if count == 0 && err == nil {
			reasons = append(reasons, "无 PCAP 段文件 (可能未开始采集)")
		}

		resp.Reasons = reasons
		writeJSON(w, http.StatusOK, resp)
	}
}

// ─── Helpers ────────────────────────────────────────────────────────────────

func humanBytes(b uint64) string {
	if b == 0 {
		return "0 B"
	}
	const unit = 1024
	if b < unit {
		return fmt.Sprintf("%d B", b)
	}
	div, exp := uint64(unit), 0
	for n := b / unit; n >= unit; n /= unit {
		div *= unit
		exp++
	}
	suffix := []string{"KB", "MB", "GB", "TB", "PB"}
	return fmt.Sprintf("%.1f %s", float64(b)/float64(div), suffix[exp])
}
