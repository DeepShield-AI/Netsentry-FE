package manifest

import (
	"context"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// ScannerConfig holds parameters for the background segment scanner.
type ScannerConfig struct {
	PcapDir  string        // directory to scan for sealed segments
	Interval time.Duration // how often to scan (default 10s)
	Logger   *slog.Logger
	// OnRegister is called for each newly registered segment. Used to push
	// segment metadata to ClickHouse. May be nil.
	OnRegister func(seg *Segment)
}

// Scanner watches the PCAP directory for newly sealed segments and registers
// them in the manifest. It also removes entries for segments that no longer
// exist on disk (janitor deleted them).
type Scanner struct {
	manifest *Manifest
	cfg      ScannerConfig
}

// NewScanner creates a scanner bound to the given manifest.
func NewScanner(m *Manifest, cfg ScannerConfig) *Scanner {
	if cfg.Interval <= 0 {
		cfg.Interval = 10 * time.Second
	}
	if cfg.Logger == nil {
		cfg.Logger = slog.Default()
	}
	return &Scanner{manifest: m, cfg: cfg}
}

// Run starts the scan loop. It blocks until ctx is cancelled.
func (s *Scanner) Run(ctx context.Context) {
	s.cfg.Logger.Info("manifest scanner started", "dir", s.cfg.PcapDir, "interval", s.cfg.Interval)
	// Initial scan on startup.
	s.scan()

	ticker := time.NewTicker(s.cfg.Interval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			// Final save on shutdown.
			if err := s.manifest.Save(); err != nil {
				s.cfg.Logger.Warn("manifest save on shutdown failed", "err", err)
			}
			s.cfg.Logger.Info("manifest scanner stopped")
			return
		case <-ticker.C:
			s.scan()
		}
	}
}

func (s *Scanner) scan() {
	dir := s.cfg.PcapDir
	if dir == "" {
		return
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		if !os.IsNotExist(err) {
			s.cfg.Logger.Warn("manifest scan: read dir failed", "err", err)
		}
		return
	}

	// Track what's on disk for cleanup.
	onDisk := make(map[string]bool)
	var registered int

	for _, e := range entries {
		if e.IsDir() {
			continue
		}
		name := e.Name()
		if !strings.HasSuffix(name, ".pcap") {
			continue
		}
		// Skip .active segments.
		if strings.HasSuffix(name, ".pcap.active") {
			continue
		}
		onDisk[name] = true

		fullPath := filepath.Join(dir, name)
		added, err := s.manifest.Register(fullPath)
		if err != nil {
			s.cfg.Logger.Debug("manifest register failed", "file", name, "err", err)
			continue
		}
		if added {
			registered++
			// Notify callback (e.g. push to ClickHouse).
			if s.cfg.OnRegister != nil {
				s.manifest.mu.RLock()
				seg := s.manifest.segments[name]
				s.manifest.mu.RUnlock()
				if seg != nil {
					s.cfg.OnRegister(seg)
				}
			}
		}
	}

	// Remove manifest entries for segments no longer on disk.
	var removed int
	for _, seg := range s.manifest.All() {
		if !onDisk[seg.Name] {
			s.manifest.Remove(seg.Name)
			removed++
		}
	}

	if registered > 0 || removed > 0 {
		s.cfg.Logger.Info("manifest updated",
			"registered", registered,
			"removed", removed,
			"total", s.manifest.Count(),
		)
		// Persist changes.
		if err := s.manifest.Save(); err != nil {
			s.cfg.Logger.Warn("manifest save failed", "err", err)
		}
	}
}

// Manifest returns the underlying manifest (for use by handlers).
func (s *Scanner) Manifest() *Manifest { return s.manifest }
