package intel

import (
	"log/slog"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestGenerateIOCDatasets_RulesDir(t *testing.T) {
	tmpDir, err := os.MkdirTemp("", "rules-test-*")
	if err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(tmpDir)

	rulesDir := filepath.Join(tmpDir, "rules")
	dataDir := filepath.Join(tmpDir, "intel")
	suricataRulesDir := filepath.Join(tmpDir, "suricata-rules")

	cfg := PullerConfig{
		ServerURL:        "http://127.0.0.1:30033",
		APIKey:           "sk-test",
		AgentID:          1,
		OrgID:            1,
		DataDir:          dataDir,
		RulesDir:         rulesDir,
		Interval:         5 * time.Minute,
		SuricataRulesDir: suricataRulesDir,
	}

	logger := slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: slog.LevelInfo}))
	p := NewPuller(cfg, logger)

	// Inject test IOCs into the index
	p.mu.Lock()
	p.iocIndex["1.2.3.4"] = &PulledIOC{Indicator: "1.2.3.4", Type: "ip"}
	p.iocIndex["5.6.7.8"] = &PulledIOC{Indicator: "5.6.7.8", Type: "ip"}
	p.iocIndex["evil.com"] = &PulledIOC{Indicator: "evil.com", Type: "domain"}
	p.iocIndex["http://malware.example.com/payload"] = &PulledIOC{Indicator: "http://malware.example.com/payload", Type: "url"}
	p.iocIndex["abcdef0123456789abcdef0123456789abcdef0123456789abcdef0123456789"] = &PulledIOC{Indicator: "abcdef0123456789abcdef0123456789abcdef0123456789abcdef0123456789", Type: "hash"}
	p.mu.Unlock()

	// Generate datasets
	p.GenerateIOCDatasets()

	// Verify subdirectories were created and files written
	expectedFiles := map[string]string{
		"ip":          "ds-malicious-ips.list",
		"dns":         "ds-malicious-domains.list",
		"url":         "ds-malicious-urls.list",
		"certificate": "ds-malicious-hashes.list",
		"suricata":    "ds-ioc.rules",
	}

	for sub, filename := range expectedFiles {
		path := filepath.Join(rulesDir, sub, filename)
		info, err := os.Stat(path)
		if err != nil {
			t.Errorf("expected file %s not found: %v", path, err)
			continue
		}
		if info.Size() == 0 {
			t.Errorf("file %s is empty", path)
		}
		t.Logf("OK: %s (%d bytes)", path, info.Size())
	}

	// Verify IP list content
	ipPath := filepath.Join(rulesDir, "ip", "ds-malicious-ips.list")
	ipContent, err := os.ReadFile(ipPath)
	if err != nil {
		t.Fatalf("cannot read IP list: %v", err)
	}
	if !contains(string(ipContent), "1.2.3.4") {
		t.Errorf("IP list missing 1.2.3.4")
	}
	if !contains(string(ipContent), "5.6.7.8") {
		t.Errorf("IP list missing 5.6.7.8")
	}
	t.Logf("IP list content has %d bytes", len(ipContent))

	// Verify Suricata rules file references the correct paths
	rulesPath := filepath.Join(rulesDir, "suricata", "ds-ioc.rules")
	rulesContent, err := os.ReadFile(rulesPath)
	if err != nil {
		t.Fatalf("cannot read ds-ioc.rules: %v", err)
	}
	rulesStr := string(rulesContent)
	if !contains(rulesStr, "ds-malicious-ips") {
		t.Errorf("ds-ioc.rules missing IP dataset reference")
	}
	if !contains(rulesStr, "ds-malicious-domains") {
		t.Errorf("ds-ioc.rules missing domain dataset reference")
	}
	t.Logf("Suricata rules file content:\n%s", rulesStr)
}

func contains(s, substr string) bool {
	return len(s) >= len(substr) && (s == substr || len(s) > 0 && indexOf(s, substr) >= 0)
}

func indexOf(s, substr string) int {
	for i := 0; i <= len(s)-len(substr); i++ {
		if s[i:i+len(substr)] == substr {
			return i
		}
	}
	return -1
}
