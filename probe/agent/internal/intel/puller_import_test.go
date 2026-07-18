package intel

import (
	"context"
	"log/slog"
	"os"
	"testing"
	"time"
)

func TestImportByType_IP(t *testing.T) {
	// This test requires the DeepShield server running at localhost:30033
	serverURL := "http://127.0.0.1:30033"

	tmpDir, err := os.MkdirTemp("", "puller-test-*")
	if err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(tmpDir)

	cfg := PullerConfig{
		ServerURL: serverURL,
		APIKey:    "sk-traffic-635077b6",
		AgentID:   1,
		OrgID:     1,
		DataDir:   tmpDir,
		Interval:  5 * time.Minute,
	}

	logger := slog.New(slog.NewTextHandler(os.Stdout, &slog.HandlerOptions{Level: slog.LevelInfo}))
	puller := NewPuller(cfg, logger)

	t.Log("Starting IP IOC import from DeepShield server...")
	start := time.Now()
	result := puller.ImportByType(context.Background(), "ip")
	elapsed := time.Since(start)

	if result.Error != "" {
		t.Fatalf("Import failed: %s", result.Error)
	}

	t.Logf("Import completed in %s", elapsed)
	t.Logf("  Total IOCs pulled: %d", result.Total)
	t.Logf("  New IOCs:          %d", result.NewCount)
	t.Logf("  Duration:          %s", result.Duration)
	t.Logf("  Source stats:")
	for src, cnt := range result.SourceStats {
		t.Logf("    %-20s %d", src, cnt)
	}

	if result.Total == 0 {
		t.Fatal("Expected non-zero IOC count")
	}

	// Verify IOCs are in memory
	stats := puller.Stats()
	t.Logf("  Puller total_iocs: %v", stats["total_iocs"])

	// Test matching a known IP
	sources := puller.GetSources()
	t.Logf("  Sources count: %d", len(sources))
	for _, s := range sources {
		t.Logf("    Source: %-25s count=%d sync=%s", s.Name, s.Count, s.SyncTime)
	}

	if len(sources) == 0 {
		t.Fatal("Expected non-zero sources after import")
	}
}
