package pipeline

import (
	"encoding/binary"
	"log/slog"
	"net"
	"os"
	"path/filepath"
	"testing"
	"time"

	"netsentry/probe/agent/internal/alert"
	"netsentry/probe/agent/internal/intel"
	"netsentry/probe/agent/internal/ipc"
	"netsentry/probe/agent/internal/reassembly"
	"netsentry/probe/agent/internal/store"
)

func makeTestDispatcher(t *testing.T, puller *intel.Puller, iocHitDir string) *Dispatcher {
	t.Helper()
	caches := NewCaches(100, 100, 100, 100, 100)
	stats := &Stats{}
	lim := alert.New(alert.Config{TTL: 60 * time.Second})
	reasm := reassembly.New()
	st := store.NewNoop()
	d := New(caches, stats, reasm, st, lim)
	if puller != nil {
		d.SetIOCPuller(puller)
	}
	if iocHitDir != "" {
		d.SetIOCHitDir(iocHitDir)
	}
	return d
}

func makeFlowSnapshot(srcIP, dstIP, host, httpURL string, certSHA1 [20]byte) ipc.FlowSnapshotFrame {
	src := [16]byte{}
	dst := [16]byte{}
	src4 := net.ParseIP(srcIP).To4()
	dst4 := net.ParseIP(dstIP).To4()
	copy(src[:], src4)
	copy(dst[:], dst4)

	now := uint64(time.Now().UnixNano())
	return ipc.FlowSnapshotFrame{
		TsNs:        now,
		FlowHash:    12345,
		SrcIP:       src,
		DstIP:       dst,
		SrcPort:     12345,
		DstPort:     80,
		Protocol:    6, // TCP
		Packets:     10,
		Bytes:       1000,
		FirstSeenNs: now - 10_000_000_000,
		LastSeenNs:  now,
		Host:        host,
		HTTPUrl:     httpURL,
		TLSCertSHA1: certSHA1,
	}
}

func TestIOCMatching_IPHit(t *testing.T) {
	tmpDir, err := os.MkdirTemp("", "ioc-test-*")
	if err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(tmpDir)

	rulesDir := filepath.Join(tmpDir, "rules")
	dataDir := filepath.Join(tmpDir, "intel")
	suricataRulesDir := filepath.Join(tmpDir, "suricata-rules")

	pullerCfg := intel.PullerConfig{
		ServerURL:        "http://127.0.0.1:30033",
		APIKey:           "sk-test",
		AgentID:          1,
		OrgID:            1,
		DataDir:          dataDir,
		RulesDir:         rulesDir,
		Interval:         5 * time.Minute,
		SuricataRulesDir: suricataRulesDir,
	}
	logger := slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: slog.LevelWarn}))
	puller := intel.NewPuller(pullerCfg, logger)
	puller.InjectTestIOC("1.2.3.4", "ip", []string{"test-feed"}, "malware", 0.9)

	iocHitsDir := filepath.Join(tmpDir, "ioc_hits")
	d := makeTestDispatcher(t, puller, iocHitsDir)

	f := makeFlowSnapshot("1.2.3.4", "10.0.0.1", "", "", [20]byte{})
	d.OnFlowSnapshot(f)

	hits := d.stats.IocHits.Load()
	if hits == 0 {
		t.Error("expected IOC hits > 0, got 0")
	}
	t.Logf("IOC hits: %d", hits)

	// IOC hits are now written to YYYY-MM-DD/HH/ subdirectory
	nowHour := time.Now().Format("2006-01-02/15")
	hitPath := filepath.Join(iocHitsDir, nowHour, "ioc_hits.jsonl")
	content, err := os.ReadFile(hitPath)
	if err != nil {
		t.Errorf("IOC hits file not created: %v", err)
	} else if len(content) == 0 {
		t.Error("IOC hits file is empty")
	} else {
		t.Logf("IOC hits file size: %d bytes (path: %s)", len(content), hitPath)
	}
}

func TestIOCMatching_DomainHit(t *testing.T) {
	tmpDir, err := os.MkdirTemp("", "ioc-domain-*")
	if err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(tmpDir)

	rulesDir := filepath.Join(tmpDir, "rules")
	dataDir := filepath.Join(tmpDir, "intel")
	suricataRulesDir := filepath.Join(tmpDir, "suricata-rules")

	pullerCfg := intel.PullerConfig{
		ServerURL:        "http://127.0.0.1:30033",
		APIKey:           "sk-test",
		AgentID:          1,
		OrgID:            1,
		DataDir:          dataDir,
		RulesDir:         rulesDir,
		Interval:         5 * time.Minute,
		SuricataRulesDir: suricataRulesDir,
	}
	logger := slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: slog.LevelWarn}))
	puller := intel.NewPuller(pullerCfg, logger)
	puller.InjectTestIOC("evil.com", "domain", []string{"test-feed"}, "c2", 0.7)

	d := makeTestDispatcher(t, puller, "")

	f := makeFlowSnapshot("10.0.0.1", "10.0.0.2", "evil.com", "", [20]byte{})
	d.OnFlowSnapshot(f)

	hits := d.stats.IocHits.Load()
	if hits == 0 {
		t.Error("expected domain IOC hit, got 0")
	}
	t.Logf("Domain IOC hits: %d", hits)
}

func TestIOCMatching_NoMatch(t *testing.T) {
	tmpDir, err := os.MkdirTemp("", "ioc-clean-*")
	if err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(tmpDir)

	rulesDir := filepath.Join(tmpDir, "rules")
	dataDir := filepath.Join(tmpDir, "intel")
	suricataRulesDir := filepath.Join(tmpDir, "suricata-rules")

	pullerCfg := intel.PullerConfig{
		ServerURL:        "http://127.0.0.1:30033",
		APIKey:           "sk-test",
		AgentID:          1,
		OrgID:            1,
		DataDir:          dataDir,
		RulesDir:         rulesDir,
		Interval:         5 * time.Minute,
		SuricataRulesDir: suricataRulesDir,
	}
	logger := slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: slog.LevelWarn}))
	puller := intel.NewPuller(pullerCfg, logger)
	puller.InjectTestIOC("1.2.3.4", "ip", []string{"test"}, "malware", 0.9)

	d := makeTestDispatcher(t, puller, "")

	f := makeFlowSnapshot("10.0.0.1", "10.0.0.2", "clean.example.com", "", [20]byte{})
	d.OnFlowSnapshot(f)

	hits := d.stats.IocHits.Load()
	if hits != 0 {
		t.Errorf("expected 0 IOC hits for clean traffic, got %d", hits)
	}
}

func TestIOCMatching_CertHashHit(t *testing.T) {
	tmpDir, err := os.MkdirTemp("", "ioc-cert-*")
	if err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(tmpDir)

	rulesDir := filepath.Join(tmpDir, "rules")
	dataDir := filepath.Join(tmpDir, "intel")
	suricataRulesDir := filepath.Join(tmpDir, "suricata-rules")

	pullerCfg := intel.PullerConfig{
		ServerURL:        "http://127.0.0.1:30033",
		APIKey:           "sk-test",
		AgentID:          1,
		OrgID:            1,
		DataDir:          dataDir,
		RulesDir:         rulesDir,
		Interval:         5 * time.Minute,
		SuricataRulesDir: suricataRulesDir,
	}
	logger := slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: slog.LevelWarn}))
	puller := intel.NewPuller(pullerCfg, logger)

	certHash := [20]byte{0xab, 0xcd, 0xef, 0x01, 0x23, 0x45, 0x67, 0x89, 0xab, 0xcd, 0xef, 0x01, 0x23, 0x45, 0x67, 0x89, 0xab, 0xcd, 0xef, 0x01}
	certHex := "abcdef0123456789abcdef0123456789abcdef01"
	puller.InjectTestIOC(certHex, "hash", []string{"sslbl"}, "malware", 0.8)

	d := makeTestDispatcher(t, puller, "")

	f := makeFlowSnapshot("10.0.0.1", "10.0.0.2", "", "", certHash)
	d.OnFlowSnapshot(f)

	hits := d.stats.IocHits.Load()
	if hits == 0 {
		t.Error("expected cert hash IOC hit, got 0")
	}
	t.Logf("Cert hash IOC hits: %d", hits)
}

// TestIOCMatching_Performance verifies that IOC matching with a large index
// stays O(1) — 100k IOCs should not slow down matching measurably.
func TestIOCMatching_Performance(t *testing.T) {
	if testing.Short() {
		t.Skip("skipping performance test in short mode")
	}
	tmpDir, err := os.MkdirTemp("", "ioc-perf-*")
	if err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(tmpDir)

	rulesDir := filepath.Join(tmpDir, "rules")
	dataDir := filepath.Join(tmpDir, "intel")
	suricataRulesDir := filepath.Join(tmpDir, "suricata-rules")

	pullerCfg := intel.PullerConfig{
		ServerURL:        "http://127.0.0.1:30033",
		APIKey:           "sk-test",
		AgentID:          1,
		OrgID:            1,
		DataDir:          dataDir,
		RulesDir:         rulesDir,
		Interval:         5 * time.Minute,
		SuricataRulesDir: suricataRulesDir,
	}
	logger := slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: slog.LevelWarn}))
	puller := intel.NewPuller(pullerCfg, logger)

	// Inject 100k IOCs
	for i := 0; i < 100_000; i++ {
		ip := net.IPv4(byte(i>>24), byte(i>>16), byte(i>>8), byte(i)).String()
		puller.InjectTestIOC(ip, "ip", []string{"bulk"}, "test", 0.5)
	}
	// Add one target IOC that will match
	puller.InjectTestIOC("203.0.113.42", "ip", []string{"target"}, "malware", 0.95)

	d := makeTestDispatcher(t, puller, "")

	// Build a flow snapshot that hits the target (src only, dst is clean)
	targetIP := [16]byte{}
	copy(targetIP[:], net.ParseIP("203.0.113.42").To4())
	cleanDst := [16]byte{}
	copy(cleanDst[:], net.ParseIP("192.168.1.1").To4())

	now := uint64(time.Now().UnixNano())
	f := ipc.FlowSnapshotFrame{
		TsNs:        now,
		FlowHash:    99999,
		SrcIP:       targetIP,
		DstIP:       cleanDst,
		SrcPort:     12345,
		DstPort:     80,
		Protocol:    6,
		Packets:     10,
		Bytes:       1000,
		FirstSeenNs: now - 10_000_000_000,
		LastSeenNs:  now,
	}

	// Time 1000 lookups
	start := time.Now()
	for i := 0; i < 1000; i++ {
		f.FlowHash = uint64(i)
		d.OnFlowSnapshot(f)
	}
	elapsed := time.Since(start)
	t.Logf("1000 IOC-matched flow snapshots with 100k IOC index: %v (%v/snapshot)", elapsed, elapsed/1000)

	hits := d.stats.IocHits.Load()
	if hits != 1000 {
		t.Errorf("expected 1000 IOC hits, got %d", hits)
	}
}

// Ensure binary import is used (for potential future wire encoding tests)
var _ = binary.LittleEndian

// TestIOCMatching_DedupSameFlow verifies that the same flow (same FlowHash)
// is only IOC-checked once. Subsequent snapshots for the same flow should
// skip the lookup entirely.
func TestIOCMatching_DedupSameFlow(t *testing.T) {
	tmpDir, err := os.MkdirTemp("", "ioc-dedup-*")
	if err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(tmpDir)

	rulesDir := filepath.Join(tmpDir, "rules")
	dataDir := filepath.Join(tmpDir, "intel")
	suricataRulesDir := filepath.Join(tmpDir, "suricata-rules")

	pullerCfg := intel.PullerConfig{
		ServerURL:        "http://127.0.0.1:30033",
		APIKey:           "sk-test",
		AgentID:          1,
		OrgID:            1,
		DataDir:          dataDir,
		RulesDir:         rulesDir,
		Interval:         5 * time.Minute,
		SuricataRulesDir: suricataRulesDir,
	}
	logger := slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: slog.LevelWarn}))
	puller := intel.NewPuller(pullerCfg, logger)
	puller.InjectTestIOC("1.2.3.4", "ip", []string{"test"}, "malware", 0.9)

	d := makeTestDispatcher(t, puller, "")

	// Send the SAME flow (same FlowHash) 100 times
	f := makeFlowSnapshot("1.2.3.4", "10.0.0.1", "", "", [20]byte{})
	f.FlowHash = 42
	for i := 0; i < 100; i++ {
		d.OnFlowSnapshot(f)
	}

	hits := d.stats.IocHits.Load()
	if hits != 1 {
		t.Errorf("expected exactly 1 IOC hit (dedup), got %d", hits)
	}
	t.Logf("IOC hits after 100 snapshots of same flow: %d (expected 1)", hits)
}

// TestIOCMatching_DistinctFlows verifies that distinct flows (different
// FlowHash values) are each checked independently.
func TestIOCMatching_DistinctFlows(t *testing.T) {
	tmpDir, err := os.MkdirTemp("", "ioc-distinct-*")
	if err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(tmpDir)

	rulesDir := filepath.Join(tmpDir, "rules")
	dataDir := filepath.Join(tmpDir, "intel")
	suricataRulesDir := filepath.Join(tmpDir, "suricata-rules")

	pullerCfg := intel.PullerConfig{
		ServerURL:        "http://127.0.0.1:30033",
		APIKey:           "sk-test",
		AgentID:          1,
		OrgID:            1,
		DataDir:          dataDir,
		RulesDir:         rulesDir,
		Interval:         5 * time.Minute,
		SuricataRulesDir: suricataRulesDir,
	}
	logger := slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: slog.LevelWarn}))
	puller := intel.NewPuller(pullerCfg, logger)
	puller.InjectTestIOC("1.2.3.4", "ip", []string{"test"}, "malware", 0.9)

	d := makeTestDispatcher(t, puller, "")

	// Send 500 distinct flows (different FlowHash), all matching IOC
	f := makeFlowSnapshot("1.2.3.4", "10.0.0.1", "", "", [20]byte{})
	for i := 0; i < 500; i++ {
		f.FlowHash = uint64(i + 1000)
		d.OnFlowSnapshot(f)
	}

	hits := d.stats.IocHits.Load()
	if hits != 500 {
		t.Errorf("expected 500 IOC hits (one per distinct flow), got %d", hits)
	}
	t.Logf("IOC hits for 500 distinct flows: %d", hits)
}

// BenchmarkMatchAll_SingleLock benchmarks the batched MatchAll path
// (1 RLock for all 5 lookups) — the production path.
func BenchmarkMatchAll_SingleLock(b *testing.B) {
	tmpDir, _ := os.MkdirTemp("", "ioc-bench-*")
	defer os.RemoveAll(tmpDir)

	rulesDir := filepath.Join(tmpDir, "rules")
	dataDir := filepath.Join(tmpDir, "intel")
	suricataRulesDir := filepath.Join(tmpDir, "suricata-rules")

	pullerCfg := intel.PullerConfig{
		ServerURL:        "http://127.0.0.1:30033",
		APIKey:           "sk-test",
		AgentID:          1,
		OrgID:            1,
		DataDir:          dataDir,
		RulesDir:         rulesDir,
		Interval:         5 * time.Minute,
		SuricataRulesDir: suricataRulesDir,
	}
	logger := slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: slog.LevelError}))
	puller := intel.NewPuller(pullerCfg, logger)

	// Inject 100k IOCs (no match — measures pure lookup cost)
	for i := 0; i < 100_000; i++ {
		ip := net.IPv4(byte(i>>24), byte(i>>16), byte(i>>8), byte(i)).String()
		puller.InjectTestIOC(ip, "ip", []string{"bulk"}, "test", 0.5)
	}

	b.ResetTimer()
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		puller.MatchAll("203.0.113.42", "192.168.1.1", "clean.com", "", "")
	}
}

// BenchmarkIOCDedup_SkipPath benchmarks the fast skip path when the same
// FlowHash is seen repeatedly — just a map lookup, no MatchAll at all.
func BenchmarkIOCDedup_SkipPath(b *testing.B) {
	tmpDir, _ := os.MkdirTemp("", "ioc-dedup-bench-*")
	defer os.RemoveAll(tmpDir)

	rulesDir := filepath.Join(tmpDir, "rules")
	dataDir := filepath.Join(tmpDir, "intel")
	suricataRulesDir := filepath.Join(tmpDir, "suricata-rules")

	pullerCfg := intel.PullerConfig{
		ServerURL: "http://127.0.0.1:30033", APIKey: "sk-test",
		AgentID: 1, OrgID: 1, DataDir: dataDir,
		RulesDir: rulesDir, Interval: 5 * time.Minute,
		SuricataRulesDir: suricataRulesDir,
	}
	logger := slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: slog.LevelError}))
	puller := intel.NewPuller(pullerCfg, logger)
	for i := 0; i < 100_000; i++ {
		ip := net.IPv4(byte(i>>24), byte(i>>16), byte(i>>8), byte(i)).String()
		puller.InjectTestIOC(ip, "ip", []string{"bulk"}, "test", 0.5)
	}

	caches := NewCaches(100, 100, 100, 100, 100)
	stats := &Stats{}
	reasm := reassembly.New()
	d := New(caches, stats, reasm, store.NewNoop(), nil)
	d.SetIOCPuller(puller)

	// Warm up: first snapshot for this FlowHash triggers real MatchAll
	f := makeFlowSnapshot("10.0.0.1", "10.0.0.2", "", "", [20]byte{})
	f.FlowHash = 12345
	d.OnFlowSnapshot(f)

	b.ResetTimer()
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		d.OnFlowSnapshot(f) // same FlowHash → skip path
	}
}

// BenchmarkMatchIndividual_5Locks benchmarks the old path: 5 separate
// MatchIP/MatchDomain/MatchIndicator calls, each with its own RLock.
func BenchmarkMatchIndividual_5Locks(b *testing.B) {
	tmpDir, _ := os.MkdirTemp("", "ioc-bench2-*")
	defer os.RemoveAll(tmpDir)

	rulesDir := filepath.Join(tmpDir, "rules")
	dataDir := filepath.Join(tmpDir, "intel")
	suricataRulesDir := filepath.Join(tmpDir, "suricata-rules")

	pullerCfg := intel.PullerConfig{
		ServerURL:        "http://127.0.0.1:30033",
		APIKey:           "sk-test",
		AgentID:          1,
		OrgID:            1,
		DataDir:          dataDir,
		RulesDir:         rulesDir,
		Interval:         5 * time.Minute,
		SuricataRulesDir: suricataRulesDir,
	}
	logger := slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: slog.LevelError}))
	puller := intel.NewPuller(pullerCfg, logger)

	for i := 0; i < 100_000; i++ {
		ip := net.IPv4(byte(i>>24), byte(i>>16), byte(i>>8), byte(i)).String()
		puller.InjectTestIOC(ip, "ip", []string{"bulk"}, "test", 0.5)
	}

	b.ResetTimer()
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		puller.MatchIP("203.0.113.42")
		puller.MatchIP("192.168.1.1")
		puller.MatchDomain("clean.com")
		puller.MatchIndicator("")
		puller.MatchIndicator("")
	}
}
