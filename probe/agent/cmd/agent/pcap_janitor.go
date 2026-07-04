package main

import (
	"context"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// pcapJanitor periodically removes PCAP segment files older than the configured
// retention window. It also removes accompanying .idx files.
func pcapJanitor(ctx context.Context, pcapDir string, retentionDays int) {
	if pcapDir == "" || retentionDays <= 0 {
		return
	}
	retention := time.Duration(retentionDays) * 24 * time.Hour
	slog.Info("pcap janitor started", "dir", pcapDir, "retention_days", retentionDays)

	// Run immediately on start, then every hour.
	sweep(pcapDir, retention)

	ticker := time.NewTicker(1 * time.Hour)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			slog.Info("pcap janitor stopped")
			return
		case <-ticker.C:
			sweep(pcapDir, retention)
		}
	}
}

func sweep(dir string, retention time.Duration) {
	cutoff := time.Now().Add(-retention)
	var removed int
	var freedBytes int64

	err := filepath.WalkDir(dir, func(path string, d os.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return nil
		}
		name := d.Name()
		// Only process .pcap and .pcap.zst files (skip .active)
		if !strings.HasSuffix(name, ".pcap") && !strings.HasSuffix(name, ".pcap.zst") {
			// Also remove orphan .idx files whose .pcap is gone
			if strings.HasSuffix(name, ".pcap.idx") {
				pcapPath := strings.TrimSuffix(path, ".idx")
				if _, err := os.Stat(pcapPath); os.IsNotExist(err) {
					os.Remove(path)
				}
			}
			return nil
		}
		if strings.Contains(name, ".active") {
			return nil
		}

		info, err := d.Info()
		if err != nil {
			return nil
		}

		if info.ModTime().Before(cutoff) {
			size := info.Size()
			if err := os.Remove(path); err == nil {
				removed++
				freedBytes += size
				// Also remove .idx sidecar
				os.Remove(path + ".idx")
			}
		}
		return nil
	})

	if err != nil {
		slog.Warn("pcap janitor: walk error", "err", err)
	}
	if removed > 0 {
		slog.Info("pcap janitor: cleaned expired segments",
			"removed", removed,
			"freed_mb", freedBytes/(1024*1024),
			"cutoff", cutoff.Format(time.RFC3339),
		)
	}
}
