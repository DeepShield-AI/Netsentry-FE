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
	store    ManifestStore
	manifest *Manifest       // non-nil when using JSON backend (for OnRegister callback)
	sqlite   *SQLiteManifest // non-nil when using SQLite backend
	cfg      ScannerConfig
}

// NewScanner creates a scanner bound to the given manifest (JSON backend).
func NewScanner(m *Manifest, cfg ScannerConfig) *Scanner {
	if cfg.Interval <= 0 {
		cfg.Interval = 10 * time.Second
	}
	if cfg.Logger == nil {
		cfg.Logger = slog.Default()
	}
	return &Scanner{store: m, manifest: m, cfg: cfg}
}

// NewSQLiteScanner creates a scanner bound to a SQLite manifest backend.
func NewSQLiteScanner(m *SQLiteManifest, cfg ScannerConfig) *Scanner {
	if cfg.Interval <= 0 {
		cfg.Interval = 10 * time.Second
	}
	if cfg.Logger == nil {
		cfg.Logger = slog.Default()
	}
	return &Scanner{store: m, sqlite: m, cfg: cfg}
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

	// Track what's on disk for cleanup.
	onDisk := make(map[string]bool)
	var registered int

	// Walk recursively to support sharded YYYY/MM/DD/HH/ directories (PCAP-P3).
	err := filepath.WalkDir(dir, func(path string, d os.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return nil
		}
		name := d.Name()
		if !strings.HasSuffix(name, ".pcap") && !strings.HasSuffix(name, ".pcap.zst") {
			return nil
		}
		// Skip .active segments.
		if strings.HasSuffix(name, ".pcap.active") {
			return nil
		}
		onDisk[name] = true

		added, err := s.store.Register(path)
		if err != nil {
			s.cfg.Logger.Debug("manifest register failed", "file", name, "err", err)
			return nil
		}
		if added && s.cfg.OnRegister != nil {
			registered++
			// Look up the segment for the callback.
			var seg *Segment
			if s.sqlite != nil {
				s.sqlite.mu.Lock()
				seg = s.sqlite.segments[name]
				s.sqlite.mu.Unlock()
			} else if s.manifest != nil {
				s.manifest.mu.RLock()
				seg = s.manifest.segments[name]
				s.manifest.mu.RUnlock()
			}
			if seg != nil {
				s.cfg.OnRegister(seg)
			}
		}
		return nil
	})
	if err != nil {
		if !os.IsNotExist(err) {
			s.cfg.Logger.Warn("manifest scan: walk dir failed", "err", err)
		}
		return
	}

	// Remove manifest entries for segments no longer on disk.
	var removed int
	for _, seg := range s.store.All() {
		if !onDisk[seg.Name] {
			s.store.Remove(seg.Name)
			removed++
		}
	}

	if registered > 0 || removed > 0 {
		s.cfg.Logger.Info("manifest updated",
			"registered", registered,
			"removed", removed,
			"total", s.store.Count(),
		)
		if err := s.store.Save(); err != nil {
			s.cfg.Logger.Warn("manifest save failed", "err", err)
		}
	}
}

// Manifest returns the underlying JSON-backed manifest (for use by handlers).
// Returns nil if using SQLite backend.
func (s *Scanner) Manifest() *Manifest { return s.manifest }

// SQLiteManifest returns the underlying SQLite manifest (for use by handlers).
// Returns nil if using JSON backend.
func (s *Scanner) SQLiteManifest() *SQLiteManifest { return s.sqlite }
