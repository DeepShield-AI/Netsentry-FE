// Package main 是 NetSentry Probe Agent 的入口。
//
// 当前状态：M1。集成 IPC Reader，从 Rust capture sidecar 消费数据；
// 暂用 logging handler 验证闭环。后续接入：L7 解析、告警引擎、ClickHouse。
package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"syscall"
	"time"

	"netsentry/probe/agent/internal/alert"
	"netsentry/probe/agent/internal/analysis"
	"netsentry/probe/agent/internal/cache"
	"netsentry/probe/agent/internal/causal"
	"netsentry/probe/agent/internal/correlate"
	"netsentry/probe/agent/internal/flowfeat"
	"netsentry/probe/agent/internal/intel"
	"netsentry/probe/agent/internal/intel/ja3"
	"netsentry/probe/agent/internal/ipc"
	"netsentry/probe/agent/internal/manifest"
	"netsentry/probe/agent/internal/ml"
	"netsentry/probe/agent/internal/pcapfederation"
	"netsentry/probe/agent/internal/pipeline"
	"netsentry/probe/agent/internal/results"
	"netsentry/probe/agent/internal/store"
	"netsentry/probe/agent/internal/suricata"
	"netsentry/probe/agent/internal/trafficstats"
	"netsentry/probe/agent/internal/uplink"
	"netsentry/probe/agent/internal/vpndetect"
	"netsentry/probe/agent/pkg/model"
	"netsentry/tool/llm"

	"github.com/ClickHouse/clickhouse-go/v2/lib/driver"
)

const (
	appName    = "netsentry-agent"
	appVersion = "0.1.0"
)

func main() {
	var (
		configPath   = flag.String("config", "/root/NetSentry/config/config.yaml", "path to config file (unified or legacy agent.yaml)")
		listen       = flag.String("listen", ":7080", "HTTP listen address")
		shmDir       = flag.String("shm-dir", "/dev/shm/netsentry", "directory containing capture SHM ring files")
		chDSN        = flag.String("clickhouse-dsn", "", "ClickHouse DSN (e.g. clickhouse://default:@127.0.0.1:9000/netsentry); empty disables persistence")
		tenantID     = flag.String("tenant-id", "default", "tenant ID stamped into every row")
		probeID      = flag.String("probe-id", "probe-1", "probe ID stamped into every row")
		iface        = flag.String("iface", "", "capture network interface (used to classify link media: ethernet/wifi/cellular)")
		pcapDir      = flag.String("pcap-dir", "", "full-traffic PCAP storage directory written by the capture sidecar (for /pcap/* read+extract)")
		alertTTL     = flag.Duration("alert-ttl", 60*time.Second, "suppress duplicate (flow,rule) alerts within this window")
		uiDir        = flag.String("ui-dir", "", "serve a built dashboard SPA from this directory at /ui/ (empty = disabled)")
		storeL2      = flag.Bool("store-l2-frames", true, "persist link-layer frame analysis into the l2_frames table (requires ClickHouse)")
		noClickhouse = flag.Bool("no-clickhouse", false, "force-disable ClickHouse persistence regardless of config (use Noop store)")
		showVer      = flag.Bool("version", false, "print version and exit")
		tuneMode     = flag.Bool("tune", false, "detect hardware and print recommended config tuning (does not start agent)")
		tuneApply    = flag.Bool("apply", false, "with --tune, write recommended values into config file")
		tuneJSON     = flag.Bool("tune-json", false, "with --tune, output JSON instead of human-readable report")
		captureMode  = flag.String("capture-mode", "", "capture mode hint from start.sh (af_packet|af_xdp); used for Suricata mode auto-detection")
	)
	flag.Parse()

	if *showVer {
		fmt.Printf("%s %s\n", appName, appVersion)
		return
	}

	// ─── 加载配置文件（全部超参数的单一来源）─────────────────────────────
	// 优先级：显式命令行 flag > agent.yaml > 内置默认值。
	cfg, cfgErr := loadAgentConfig(*configPath)
	setFlags := map[string]bool{}
	flag.Visit(func(f *flag.Flag) { setFlags[f.Name] = true })

	// 命令行覆盖：仅当用户显式传入对应 flag 时才覆盖配置文件值。
	if setFlags["listen"] {
		cfg.Agent.Listen = *listen
	}
	if setFlags["shm-dir"] {
		cfg.IPC.ShmDir = *shmDir
	}
	if setFlags["tenant-id"] {
		cfg.Agent.TenantID = *tenantID
	}
	if setFlags["probe-id"] {
		cfg.Agent.ProbeID = *probeID
	}
	if setFlags["iface"] {
		cfg.Agent.Iface = *iface
	}
	if setFlags["pcap-dir"] {
		cfg.PCAP.Dir = *pcapDir
	}
	if setFlags["alert-ttl"] {
		cfg.Alert.TTLSeconds = int((*alertTTL).Seconds())
	}
	if setFlags["store-l2-frames"] {
		cfg.Store.L2Frames = *storeL2
	}
	// probe_id 缺省时按主机名生成。
	if strings.TrimSpace(cfg.Agent.ProbeID) == "" {
		host, _ := os.Hostname()
		cfg.Agent.ProbeID = "probe-" + host
	}
	// DSN：显式 --clickhouse-dsn 优先；否则由 store.clickhouse.* 组装；
	// --no-clickhouse 强制关闭。
	effDSN := cfg.dsn()
	if setFlags["clickhouse-dsn"] {
		effDSN = *chDSN
	}
	if *noClickhouse {
		effDSN = ""
	}
	effListen := cfg.Agent.Listen
	effShmDir := cfg.IPC.ShmDir

	// ─── 自动调优模式 ───────────────────────────────────────────────────
	if *tuneMode {
		tuneIface := cfg.Agent.Iface
		if setFlags["iface"] {
			tuneIface = *iface
		}
		if tuneIface == "" {
			fmt.Fprintln(os.Stderr, "错误：--tune 需要指定网卡，请通过 --iface 或 config.yaml network.iface 设置")
			os.Exit(1)
		}
		pcapPath := cfg.PCAP.Dir
		if pcapPath == "" {
			pcapPath = "/var/lib/netsentry/pcap"
		}
		shmPath := effShmDir
		if shmPath == "" {
			shmPath = "/dev/shm/netsentry"
		}
		hw := DetectHardware(tuneIface, pcapPath, shmPath)
		rec := ComputeTuning(hw)

		if *tuneJSON {
			fmt.Println(ExportJSON(hw, rec))
		} else {
			PrintReport(hw, rec)
		}

		if *tuneApply {
			if err := ApplyTuningSimple(*configPath, rec); err != nil {
				fmt.Fprintf(os.Stderr, "写入配置失败: %v\n", err)
				os.Exit(1)
			}
			fmt.Printf("\n✔ 推荐值已写入 %s\n", *configPath)
		} else if !*tuneJSON {
			fmt.Printf("\n提示：添加 --apply 可将推荐值自动写入配置文件\n")
			fmt.Printf("  agent --config %s --iface %s --tune --apply\n", *configPath, tuneIface)
		}
		return
	}

	// 结构化、分级日志（debug/info/warn/error）。级别由 agent.yaml 的
	// agent.log_level 控制。所有日志带 svc 属性，输出形如：
	//   time=... level=WARN svc=netsentry-agent msg="..." key=val
	logger := setupLogger(cfg.Agent.LogLevel)
	slog.SetDefault(logger)

	if cfgErr != nil && cfgErr != os.ErrNotExist {
		slog.Warn("config load failed; using defaults", "err", cfgErr)
	} else if cfgErr == os.ErrNotExist {
		slog.Info("config file not found; using built-in defaults", "path", *configPath)
	}
	slog.Info("starting", "version", appVersion, "config", *configPath, "shm", effShmDir, "listen", effListen)

	// ─── 主流水线：解析 + cache + reassembly + persistence ────────────────────────
	// Ring 容量全部来自 agent.yaml 的 cache: 段。
	caches := pipeline.NewCachesFrom(pipeline.CacheCaps{
		DNS: cfg.Cache.DNS, HTTP: cfg.Cache.HTTP,
		TLS: cfg.Cache.TLS, Alerts: cfg.Cache.Alerts, Flows: cfg.Cache.Flows,
		L2Events: cfg.Cache.L2Events, DNSTx: cfg.Cache.DNSTx, HTTPTx: cfg.Cache.HTTPTx,
	})
	stats := &pipeline.Stats{}

	// ClickHouse store 是可选的：未配 DSN 时使用 Noop， agent 仍然能跑。
	var st store.Store
	var chQuery *store.ClickHouse // non-nil only when ClickHouse is healthy; powers /history and /insights
	if effDSN == "" {
		st = store.NewNoop()
		slog.Warn("store: ClickHouse disabled (no endpoint / --no-clickhouse); persistence off")
	} else {
		initCtx, cancelInit := context.WithTimeout(context.Background(), cfg.dialTimeout())
		ch, err := store.New(initCtx, store.Config{
			DSN: effDSN, TenantID: cfg.Agent.TenantID, ProbeID: cfg.Agent.ProbeID,
			QueueCap: cfg.Store.ClickHouse.QueueCap, BatchRows: cfg.Store.ClickHouse.BatchRows,
			FlushInterval: cfg.flushInterval(), DialTimeout: cfg.dialTimeout(),
			QueueCapHigh:        cfg.Store.ClickHouse.QueueCapHigh,
			QueueCapNormal:      cfg.Store.ClickHouse.QueueCapNormal,
			QueueCapLow:         cfg.Store.ClickHouse.QueueCapLow,
			BackpressureTimeout: cfg.backpressureTimeout(),
			FlushConns:          cfg.Store.ClickHouse.FlushConns,
		})
		cancelInit()
		if err != nil {
			slog.Error("store: ClickHouse init failed; falling back to Noop", "err", err)
			st = store.NewNoop()
		} else {
			st = ch
			chQuery = ch
			slog.Info("store: ClickHouse connected",
				"tenant", cfg.Agent.TenantID, "probe", cfg.Agent.ProbeID,
				"queue", cfg.Store.ClickHouse.QueueCap, "batch", cfg.Store.ClickHouse.BatchRows,
				"flush", cfg.flushInterval())
		}
	}

	// ─── DeepShield uplink (optional, hot-connectable) ──────────────────
	// The Manager wraps the local store and supports runtime connect/
	// disconnect via HTTP API. When deepshield.enabled is true in config,
	// it auto-connects at startup. The dashboard can also trigger
	// connect/disconnect via /api/uplink/connect and /api/uplink/disconnect.
	uplinkStatePath := "/var/lib/netsentry/uplink_state.json"
	uplinkWALDir := "/var/lib/netsentry/wal"
	uplinkManager = uplink.NewManager(st, cfg.Agent.ProbeID, uplinkStatePath, uplinkWALDir)
	uplinkManager.StartFlowAgg(context.Background())

	// Create ConfigSync for hot-update from server (wired to heartbeat).
	if cfg.DeepShieldServerURL() != "" {
		globalConfigSync = uplink.NewConfigSync(uplink.ConfigSyncConfig{
			ServerURL:   cfg.DeepShieldServerURL(),
			APIKey:      cfg.DeepShield.APIKey,
			PollTimeout: 10 * time.Second,
		})
		uplinkManager.SetConfigSync(globalConfigSync)
	}

	if cfg.DeepShield.Enabled && cfg.DeepShieldServerURL() != "" {
		gzip := cfg.DeepShield.Gzip
		if err := uplinkManager.Connect(uplink.ConnectRequest{
			ServerURL:          cfg.DeepShieldServerURL(),
			APIKey:             cfg.DeepShield.APIKey,
			OrgID:              cfg.DeepShield.OrgID,
			BatchRows:          cfg.DeepShield.BatchRows,
			FlushIntervalS:     cfg.DeepShield.FlushIntervalS,
			HeartbeatIntervalS: cfg.DeepShield.HeartbeatIntervalS,
			Gzip:               &gzip,
			UploadPolicy:       cfg.DeepShield.UploadPolicy,
			SummaryWindowS:     cfg.DeepShield.SummaryWindowS,
		}); err != nil {
			slog.Warn("uplink: auto-connect failed", "err", err)
		}
	} else {
		// Try to load persisted state from a previous runtime connect
		if err := uplinkManager.LoadState(); err != nil {
			slog.Warn("uplink: load state failed", "err", err)
		}
	}
	// Use the manager itself as the store — it implements store.Store and
	// delegates through an atomic pointer, enabling hot connect/disconnect.
	st = uplinkManager
	if uplinkManager.Status().Connected {
		slog.Info("uplink: enabled",
			"server", cfg.DeepShieldServerURL(),
			"probe_id", cfg.Agent.ProbeID)
	} else {
		slog.Info("uplink: disabled (connect via dashboard or config)")
	}

	// Alert rate-limiter: suppress identical (flow_hash, rule_id) alerts
	// within the TTL window. Without this, every FlowSnapshot tick re-emits
	// the same alerts for long-lived flows.
	limiter := alert.New(alert.Config{TTL: cfg.alertTTL()})

	// Server-pushed alert rule store (hot-updatable via ConfigSync).
	ruleStore := alert.NewRuleStore()

	// Wire ConfigSync callbacks for hot-update.
	if globalConfigSync != nil {
		globalConfigSync.OnAlertRules = func(specs []uplink.AlertRuleSpec) error {
			rules := make([]alert.ServerRule, len(specs))
			for i, s := range specs {
				rules[i] = alert.ServerRule{
					ID:             s.ID,
					Name:           s.Name,
					RuleType:       s.RuleType,
					ConditionField: s.ConditionField,
					ConditionOp:    s.ConditionOp,
					ConditionValue: s.ConditionValue,
					AlertLevel:     s.AlertLevel,
					Enabled:        s.Enabled,
				}
			}
			ruleStore.Update(rules)
			slog.Info("config sync: alert rules updated", "count", len(rules))
			return nil
		}
		globalConfigSync.OnPricing = func(p uplink.PricingConfig) error {
			SetPricing(p.Multiplier, p.BaseInputPerM, p.BaseOutputPerM, p.BaseCacheHitPerM)
			slog.Info("config sync: pricing updated", "multiplier", p.Multiplier)
			return nil
		}
	}

	// Wire heartbeat pricing callback (pricing can also arrive via heartbeat response).
	if uplinkManager != nil {
		uplinkManager.SetOnPricing(func(p uplink.PricingConfig) {
			SetPricing(p.Multiplier, p.BaseInputPerM, p.BaseOutputPerM, p.BaseCacheHitPerM)
		})
	}

	// 方案 B: 按 flow_hash 分片的 Dispatcher。同一条流恒定落到同一个子分片,
	// 使每流状态 (TCP 重组 / DNS·HTTP 配对 / 连接时延跟踪 / 累计字节表) 相互
	// 隔离, 把单把锁上的跨核竞争降到 1/K (K = 分片数, 见 DefaultShardCount)。
	// 全局聚合器 (stats / caches / store / trafficStats / vpnDetector 等) 仍
	// 跨分片共享。
	shardCount := pipeline.DefaultShardCount()
	dispatcher := pipeline.NewSharded(shardCount, caches, stats, st, limiter)
	slog.Info("pipeline: sharded dispatcher", "shards", dispatcher.ShardCount())
	// Enumerate every IPv4/IPv6 address bound on this host so the
	// dispatcher can label sessions as outbound / inbound / internal /
	// unknown. This runs once at startup; we don't watch for IP changes.
	locals := enumerateLocalIPs()
	if len(locals) > 0 {
		dispatcher.SetLocalIPs(locals)
		slog.Info("direction: local IPs detected", "count", len(locals))
	} else {
		slog.Warn("direction: no local IPs detected — all sessions will be 'unknown'")
	}
	// Parse local CIDRs for bandwidth direction classification (mirror-port).
	if len(cfg.LocalCIDRs) > 0 {
		var cidrs []*net.IPNet
		for _, s := range cfg.LocalCIDRs {
			_, cidr, err := net.ParseCIDR(s)
			if err != nil {
				slog.Warn("bad local_cidr, skipping", "cidr", s, "err", err)
				continue
			}
			cidrs = append(cidrs, cidr)
		}
		if len(cidrs) > 0 {
			dispatcher.SetLocalCIDRs(cidrs)
			slog.Info("bandwidth direction: local CIDRs configured", "count", len(cidrs), "cidrs", cfg.LocalCIDRs)
		}
	}
	// Link-layer frame persistence toggle (req: configurable storage).
	// Only meaningful when ClickHouse is connected; on Noop store it's a no-op.
	dispatcher.SetStoreL2Frames(cfg.Store.L2Frames)
	slog.Info("l2_frames persistence", "enabled", cfg.Store.L2Frames && chQuery != nil)

	// L7 parse level: 0=none, 1=dns+tls, 2=full (default).
	// Dispatcher constructor defaults to 2 (full). YAML parse_level values:
	//   not set / 0 → keep default 2 (backward compat)
	//   1       → DNS + TLS only
	//   2       → full (explicit)
	//  -1       → level 0 (no parsing; sentinel to work around YAML zero-value)
	switch {
	case cfg.ParseLevel == -1:
		dispatcher.SetParseLevel(0)
	case cfg.ParseLevel == 1:
		dispatcher.SetParseLevel(1)
	case cfg.ParseLevel == 2:
		dispatcher.SetParseLevel(2)
		// 0 or unset: keep constructor default (2)
	}
	slog.Info("L7 parse level configured", "config_value", cfg.ParseLevel)

	// Classify the link MEDIA once from the capture interface and stamp it
	// onto every frame/flow (ethernet/wifi/cellular/loopback/...). Media is
	// a property of the NIC, not the packet bytes — see media.go.
	media := classifyMedia(cfg.Agent.Iface)
	dispatcher.SetMedia(media)
	slog.Info("link media classified", "iface", cfg.Agent.Iface, "media", media)

	// Flow filter: drop incomplete TCP flows (SYN scans) before persisting.
	dispatcher.SetFlowFilter(cfg.FlowFilter.Enabled, cfg.FlowFilter.TCPMinPackets, cfg.FlowFilter.TCPMinBytes)
	dispatcher.SetFlowFilterIgnorePorts(cfg.FlowFilter.IgnorePorts)

	// Alert severity filter: alerts below min_severity are not persisted to
	// ClickHouse (still visible in dashboard via in-memory ring).
	dispatcher.SetAlertMinSeverity(cfg.Alert.MinSeverity)
	slog.Info("alert severity filter", "min_severity", cfg.Alert.MinSeverity)

	// TCP connection latency tracking (SYN→SYN-ACK timing).
	tcpConnTracker := correlate.NewTCPConnTracker(0)
	tlsHSTracker := correlate.NewTLSHandshakeTracker(0)
	dispatcher.SetConnLatencyTrackers(tcpConnTracker, tlsHSTracker)
	slog.Info("TCP connection latency tracking enabled")

	// JA3 threat intel (RT-P2): match TLS fingerprints against known-bad list.
	ja3Store := ja3.NewStore()
	ja3Store.Update(ja3.DefaultKnownBad)
	dispatcher.SetJA3Store(ja3Store)
	slog.Info("JA3 threat intel enabled", "known_bad", ja3Store.Count())

	// VPN/Proxy/Anonymizer detection engine (multi-signal).
	globalVPNDetector = vpndetect.New(vpndetect.Config{
		MaxDetections:    2000,
		EnableBehavioral: true,
	})
	dispatcher.SetVPNDetector(globalVPNDetector)
	slog.Info("VPN detection engine enabled", "behavioral", true)
	slog.Info("flow filter", "enabled", cfg.FlowFilter.Enabled, "tcp_min_packets", cfg.FlowFilter.TCPMinPackets, "tcp_min_bytes", cfg.FlowFilter.TCPMinBytes, "ignore_ports", cfg.FlowFilter.IgnorePorts)

	// ─── Traffic statistics aggregator ──────────────────────────────────────
	tsAgg := trafficstats.NewAggregator()
	dispatcher.SetTrafficStats(tsAgg)
	slog.Info("traffic statistics aggregator enabled")

	// ─── Intel enricher (server-side threat intel, token-billed) ────────────
	if uplinkManager.Client() != nil {
		intelEnricher := intel.NewEnricher(uplinkManager.Client(), logger.With("component", "intel"))
		dispatcher.SetIntelEnricher(intelEnricher)
		slog.Info("intel enricher enabled (server-side, token-billed)")
	} else {
		slog.Info("intel enricher disabled (uplink not connected)")
	}

	// ─── Intel IOC puller (bulk pull from server for local matching) ────────
	// Derive project root from config path: config/config.yaml → <root>/
	projectRoot := filepath.Dir(filepath.Dir(*configPath))
	pullerRulesDir := filepath.Join(projectRoot, "rules")
	suricataRulesDir := filepath.Join(projectRoot, "rules", "suricata")
	resultsDir := filepath.Join(projectRoot, "results")

	// Initialize Intel config store (alert config & notify settings)
	initIntelConfigStore(resultsDir)

	var iocPuller *intel.Puller
	if cfg.DeepShield.Enabled && cfg.DeepShieldServerURL() != "" {
		pullerDataDir := "/var/lib/netsentry/intel"
		pullerCfg := intel.PullerConfig{
			ServerURL:        cfg.DeepShieldServerURL(),
			APIKey:           cfg.DeepShield.APIKey,
			AgentID:          uplinkManager.Status().AgentID,
			OrgID:            cfg.DeepShield.OrgID,
			DataDir:          pullerDataDir,
			RulesDir:         pullerRulesDir,
			Interval:         5 * time.Minute,
			SuricataRulesDir: suricataRulesDir,
		}
		iocPuller = intel.NewPuller(pullerCfg, logger.With("component", "intel-puller"))
		if chQuery != nil {
			iocPuller.SetClickHouse(chQuery.Conn())
		}
		go iocPuller.Run(context.Background())
		slog.Info("intel IOC puller enabled", "dir", pullerDataDir, "clickhouse", chQuery != nil)
	}
	// Wire IOC puller into dispatcher for local O(1) matching
	if iocPuller != nil {
		iocHitDir := filepath.Join(resultsDir, "ioc_hits")
		dispatcher.SetIOCPuller(iocPuller)
		dispatcher.SetIOCHitDir(iocHitDir)
		slog.Info("IOC matching enabled on dispatcher", "ioc_hits_dir", iocHitDir)
	}

	// ─── IPC Reader：从 capture 消费 ──────────────────────────────────────
	reader := ipc.New(ipc.Config{
		ShmDir:         effShmDir,
		PollIdle:       cfg.pollIdle(),
		RescanInterval: cfg.rescanInterval(),
		Logger:         logger.With("component", "ipc"),
	}, dispatcher)
	// Enable per-pump isolation (shared-nothing): each pump gets its own
	// IsolatedHandler that buffers locally before flushing to the shared
	// dispatcher. This eliminates cross-core atomic/channel contention.
	hPool := pipeline.NewHandlerPool(dispatcher)
	// Decouple heavy OnFlowSnapshot processing (per-flow *model.Flow build +
	// aggregation) from the pump goroutines. Without this, when the 3s flow
	// snapshot burst coincides with a Go GC cycle, the pump incurs GC
	// mark-assist while building flows and stops draining its ring → the
	// burst overflows → periodic IPC drop spikes. Async workers absorb the
	// GC-assist on spare cores while pumps keep draining. capBatches is sized
	// to hold several snapshot bursts so pumps never block on handoff.
	snapWorkers := runtime.GOMAXPROCS(0) / 8
	if snapWorkers < 4 {
		snapWorkers = 4
	} else if snapWorkers > 16 {
		snapWorkers = 16
	}
	hPool.SetStats(stats)
	hPool.StartAsync(snapWorkers, 1024)
	slog.Info("pipeline: async flow-snapshot workers", "workers", snapWorkers, "queue_batches", 1024)
	reader.SetHandlerFactory(func() ipc.Handler { return hPool.Factory()() })

	// ─── PCAP Segment Manifest ──────────────────────────────────────────
	// Track sealed PCAP segments with time ranges for efficient pruning.
	// Prefer SQLite backend (manifest.db) for persistent, queryable storage;
	// fall back to JSON (manifest.json) if SQLite unavailable.
	var pcapManifest *manifest.Manifest
	var pcapSQLiteManifest *manifest.SQLiteManifest
	if cfg.PCAP.Dir != "" {
		// Try SQLite first.
		sqliteM, err := manifest.NewSQLite(cfg.PCAP.Dir)
		if err != nil {
			slog.Warn("manifest: SQLite init failed, falling back to JSON", "err", err)
			pcapManifest, err = manifest.New(cfg.PCAP.Dir)
			if err != nil {
				slog.Warn("manifest: JSON init failed; PCAP time-range pruning disabled", "err", err)
			}
		} else {
			pcapSQLiteManifest = sqliteM
			slog.Info("manifest: SQLite backend initialized", "dir", cfg.PCAP.Dir)
		}

		// Callback: push newly registered segments to ClickHouse.
		var onRegister func(seg *manifest.Segment)
		if chQuery != nil {
			onRegister = func(seg *manifest.Segment) {
				st.PushSegment(&model.PcapSegment{
					SegmentID: seg.ID,
					Name:      seg.Name,
					StoreNode: "local",
					Path:      seg.Path,
					WorkerID:  uint8(seg.WorkerID),
					TsStart:   seg.StartTime(),
					TsEnd:     seg.EndTime(),
					Bytes:     uint64(seg.Bytes),
					Packets:   seg.Packets,
					SealedAt:  time.Unix(seg.SealedAt, 0),
				})
			}
		}

		if pcapSQLiteManifest != nil {
			scanner := manifest.NewSQLiteScanner(pcapSQLiteManifest, manifest.ScannerConfig{
				PcapDir:    cfg.PCAP.Dir,
				Interval:   10 * time.Second,
				Logger:     logger.With("component", "manifest"),
				OnRegister: onRegister,
			})
			go scanner.Run(context.Background())
			slog.Info("manifest: SQLite scanner started", "dir", cfg.PCAP.Dir)
		} else if pcapManifest != nil {
			scanner := manifest.NewScanner(pcapManifest, manifest.ScannerConfig{
				PcapDir:    cfg.PCAP.Dir,
				Interval:   10 * time.Second,
				Logger:     logger.With("component", "manifest"),
				OnRegister: onRegister,
			})
			go scanner.Run(context.Background())
			slog.Info("manifest: JSON scanner started", "dir", cfg.PCAP.Dir)
		}
	}

	// ─── PCAP Janitor: age-based retention ──────────────────────────────
	if cfg.PCAP.Dir != "" && cfg.PCAP.RetentionDays > 0 {
		go pcapJanitor(context.Background(), cfg.PCAP.Dir, cfg.PCAP.RetentionDays)
	}

	// ─── Causal Linker ─────────────────────────────────────────────────
	// Infer causal relationships between transactions (R1: DNS→Connect,
	// R8: Same-Session Sequence) and write edges to causal_edges table.
	if chQuery != nil && cfg.Agent.TenantID != "" {
		linker := causal.New(chQuery.Conn(), causal.LinkerConfig{
			TenantID:       cfg.Agent.TenantID,
			ProbeID:        cfg.Agent.ProbeID,
			PollInterval:   30 * time.Second,
			LookbackWindow: 5 * time.Minute,
		}, logger.With("component", "causal"))
		go linker.Run(context.Background())
		slog.Info("causal linker: started",
			"tenant", cfg.Agent.TenantID,
			"probe", cfg.Agent.ProbeID,
		)
	}

	// ─── HTTP 服务 ──────────────────────────────────────────────────────
	mux := http.NewServeMux()
	mux.HandleFunc("/health", handleHealth)
	mux.HandleFunc("/version", handleVersion)
	mux.HandleFunc("/stats", statsHandler(stats))
	mux.HandleFunc("/system-info", systemInfoHandler())
	mux.HandleFunc("/recent/dns", recentHandler(caches.DNS))
	mux.HandleFunc("/recent/http", recentHandler(caches.HTTP))
	mux.HandleFunc("/recent/tls", recentHandler(caches.TLS))
	mux.HandleFunc("/recent/alerts", recentAlertsHandler(caches.Alerts))
	mux.HandleFunc("/recent/flows", recentFlowsHandler(caches.Flows))
	mux.HandleFunc("/recent/l2events", recentFlowsHandler(caches.L2Events))
	mux.HandleFunc("/recent/dns_transactions", recentDNSTxHandler(caches.DNSTx))
	mux.HandleFunc("/recent/http_transactions", recentHTTPTxHandler(caches.HTTPTx))
	mux.HandleFunc("/recent/http_stats", httpStatsHandler(caches.HTTPTx))
	mux.HandleFunc("/recent/smtp", recentHandler(caches.SMTP))
	mux.HandleFunc("/recent/ftp", recentHandler(caches.FTP))
	mux.HandleFunc("/recent/telnet", recentHandler(caches.Telnet))
	mux.HandleFunc("/recent/db", recentHandler(caches.DB))
	mux.HandleFunc("/recent/auth", recentHandler(caches.Auth))
	mux.HandleFunc("/recent/ssh", recentHandler(caches.SSH))
	// Historical / aggregated endpoints — served only when ClickHouse is
	// reachable. When chQuery is nil they return 503 with {"disabled":true}.
	mux.HandleFunc("/history/dns_transactions", historyDNSTxHandler(chQuery))
	mux.HandleFunc("/history/http_transactions", historyHTTPTxHandler(chQuery))
	mux.HandleFunc("/history/http_stats", historyHTTPStatsHandler(chQuery))
	mux.HandleFunc("/history/l2frames", historyL2FramesHandler(chQuery))
	mux.HandleFunc("/history/l2stats", historyL2StatsHandler(chQuery))
	mux.HandleFunc("/history/l2timeseries", historyL2TimeseriesHandler(chQuery))
	mux.HandleFunc("/history/l2conversations", historyL2ConversationsHandler(chQuery))
	// Per-protocol session + alert history (survives agent restarts).
	mux.HandleFunc("/history/flows", historyFlowsHandler(chQuery))
	// Forensic Hunt: field-filtered session_flows search; rows feed /pcap/sessions.
	mux.HandleFunc("/history/hunt", huntHandler(chQuery))
	// Flow features (lzprobe extractor over stored PCAP); ?flow_hash= for the drawer.
	mux.HandleFunc("/history/flow-features", flowFeaturesHandler(chQuery))
	mux.HandleFunc("/history/tls", sessionHistoryHandler(chQuery, (*store.ClickHouse).QueryTLSSessions))
	mux.HandleFunc("/history/ssh", sessionHistoryHandler(chQuery, (*store.ClickHouse).QuerySSHSessions))
	mux.HandleFunc("/history/alerts", historyAlertsHandler(chQuery))
	mux.HandleFunc("/insights/transactions", insightsHandler(chQuery))
	mux.HandleFunc("/insights/overview", overviewStatsHandler(chQuery))
	mux.HandleFunc("/store/stats", storeStatsHandler(st))
	// ─── Debug / diagnostics endpoints ──────────────────────────────────────
	mux.HandleFunc("/debug/packet-drops", packetDropDebugHandler(stats, st, "/root/NetSentry/log"))
	mux.HandleFunc("/debug/softnet", debugSoftnetHandler())
	// ─── Traffic statistics endpoints ───────────────────────────────────────
	mux.HandleFunc("/traffic/top-domains", trafficTopDomainsHandler(tsAgg))
	mux.HandleFunc("/traffic/top-apps", trafficTopAppsHandler(tsAgg))
	mux.HandleFunc("/traffic/top-connections", trafficTopConnectionsHandler(tsAgg))
	mux.HandleFunc("/traffic/online-users", trafficOnlineUsersHandler(tsAgg))
	mux.HandleFunc("/traffic/bandwidth", trafficBandwidthHandler(tsAgg))
	mux.HandleFunc("/traffic/bandwidth-by-category", trafficBandwidthByCategoryHandler(tsAgg))
	mux.HandleFunc("/traffic/key-protocols", trafficKeyProtocolsHandler(tsAgg))
	mux.HandleFunc("/traffic/pq-overview", pqOverviewHandler(tsAgg))
	mux.HandleFunc("/traffic/pq-diagnosis", pqDiagnosisHandler(tsAgg))
	mux.HandleFunc("/traffic/pq-sessions", pqSessionsHandler(tsAgg))
	mux.HandleFunc("/traffic/pq-app-latency", pqAppLatencyHandler(tsAgg))
	mux.HandleFunc("/traffic/pq-retransmission", pqRetransmissionHandler(tsAgg))
	// Per-app bandwidth/users/connections endpoints
	mux.HandleFunc("/traffic/app-bandwidth", trafficAppBandwidthHandler(tsAgg))
	mux.HandleFunc("/traffic/app-online-users", trafficAppOnlineUsersHandler(tsAgg))
	mux.HandleFunc("/traffic/app-top-connections", trafficAppTopConnectionsHandler(tsAgg))
	mux.HandleFunc("/traffic/protocol-stats", trafficProtocolStatsHandler(tsAgg))
	// ─── Security analytics endpoints ────────────────────────────────────────
	mux.HandleFunc("/traffic/cert-analysis", certAnalysisHandler(tsAgg))
	mux.HandleFunc("/traffic/passive-domains", passiveDomainsHandler(tsAgg))
	mux.HandleFunc("/traffic/cross-border", crossBorderHandler(tsAgg))
	mux.HandleFunc("/traffic/dns-tunnel", dnsTunnelHandler(tsAgg))
	mux.HandleFunc("/traffic/ip-profile", ipProfileHandler(tsAgg))
	mux.HandleFunc("/traffic/domain-profile", domainProfileHandler(tsAgg))
	mux.HandleFunc("/traffic/domain-realtime", domainRealtimeHandler(tsAgg))
	mux.HandleFunc("/traffic/domain-history", domainHistoryHandler(tsAgg))
	mux.HandleFunc("/traffic/domain-overview", domainOverviewHandler(tsAgg))
	mux.HandleFunc("/traffic/domain-analysis", domainAnalysisHandler(tsAgg))
	mux.HandleFunc("/traffic/domain-delta", domainDeltaHandler(tsAgg))
	mux.HandleFunc("/traffic/domain-delta-analysis", domainDeltaAnalysisHandler(tsAgg))
	mux.HandleFunc("/traffic/domain-trend", domainTrendHandler(tsAgg))
	// Historical (ClickHouse-backed) day/week/month traffic metrics rollup.
	// Returns 503 {disabled:true} when ClickHouse is off.
	mux.HandleFunc("/history/traffic", historyTrafficHandler(chQuery, cfg.Agent.TenantID, cfg.Agent.ProbeID))
	// ─── Intel enrichment hits (token-billed server lookups) ─────────────────
	mux.HandleFunc("/intel/hits", intelHitsHandler(dispatcher.IntelEnricher()))
	mux.HandleFunc("/intel/hit-stats", intelHitStatsHandler(chQuery, locals))

	// ─── Security Posture 2 (sec2) data APIs ─────────────────────────────────
	mux.HandleFunc("/sec2/cert-analysis", sec2CertAnalysisHandler(chQuery))
	mux.HandleFunc("/sec2/dns-tunnel", sec2DnsTunnelHandler(chQuery))
	mux.HandleFunc("/sec2/passive-domain", sec2PassiveDomainHandler(chQuery))
	mux.HandleFunc("/sec2/asset-monitor", sec2AssetMonitorHandler(chQuery))

	mux.HandleFunc("/intel/puller", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if iocPuller == nil {
			json.NewEncoder(w).Encode(map[string]any{"enabled": false})
			return
		}
		stats := iocPuller.Stats()
		stats["enabled"] = true
		json.NewEncoder(w).Encode(stats)
	})
	mux.HandleFunc("/intel/sync-settings", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if iocPuller == nil {
			http.Error(w, `{"error":"puller not enabled"}`, http.StatusServiceUnavailable)
			return
		}
		switch r.Method {
		case http.MethodGet:
			json.NewEncoder(w).Encode(iocPuller.GetSyncSettings())
		case http.MethodPut, http.MethodPost:
			var s intel.SyncSettings
			if err := json.NewDecoder(r.Body).Decode(&s); err != nil {
				http.Error(w, `{"error":"invalid body"}`, http.StatusBadRequest)
				return
			}
			iocPuller.SetSyncSettings(s)
			json.NewEncoder(w).Encode(map[string]any{"ok": true})
		default:
			http.Error(w, `{"error":"method not allowed"}`, http.StatusMethodNotAllowed)
		}
	})
	mux.HandleFunc("/intel/sources", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if iocPuller == nil {
			json.NewEncoder(w).Encode([]any{})
			return
		}
		json.NewEncoder(w).Encode(iocPuller.GetSources())
	})
	mux.HandleFunc("/intel/sync-now", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if iocPuller == nil {
			http.Error(w, `{"error":"puller not enabled"}`, http.StatusServiceUnavailable)
			return
		}
		iocPuller.SyncNow()
		json.NewEncoder(w).Encode(map[string]any{"ok": true, "msg": "sync triggered"})
	})
	mux.HandleFunc("/intel/import", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if r.Method != http.MethodPost {
			http.Error(w, `{"error":"method not allowed"}`, http.StatusMethodNotAllowed)
			return
		}
		if iocPuller == nil {
			http.Error(w, `{"error":"puller not enabled"}`, http.StatusServiceUnavailable)
			return
		}
		iocType := r.URL.Query().Get("type")
		if iocType == "" {
			iocType = "all"
		}
		// Run import synchronously (the server query is fast enough for typical sizes)
		var result intel.ImportResult
		if iocType == "all" {
			result = iocPuller.ImportAll(r.Context())
		} else {
			result = iocPuller.ImportByType(r.Context(), iocType)
		}
		json.NewEncoder(w).Encode(result)
	})
	// ─── Intel alert config & notify ──────────────────────────────────────────
	mux.HandleFunc("/intel/alert-config", intelAlertConfigHandler())
	mux.HandleFunc("/intel/alert-notify", intelAlertNotifyHandler())
	mux.HandleFunc("/intel/alert-notify/test", intelAlertNotifyTestHandler())

	// ─── Intel server proxy (forward /intel/server/* → DeepShield Server /api/intel/*) ──
	mux.HandleFunc("/intel/server/", func(w http.ResponseWriter, r *http.Request) {
		serverURL := cfg.DeepShieldServerURL()
		apiKey := cfg.DeepShield.APIKey
		if serverURL == "" {
			http.Error(w, `{"error":"uplink not configured"}`, http.StatusServiceUnavailable)
			return
		}
		// Strip prefix: /intel/server/sources → /api/v1/intel/sources
		suffix := strings.TrimPrefix(r.URL.Path, "/intel/server")
		target := strings.TrimRight(serverURL, "/") + "/api/v1/intel" + suffix
		if r.URL.RawQuery != "" {
			target += "?" + r.URL.RawQuery
		}
		proxyReq, err := http.NewRequestWithContext(r.Context(), r.Method, target, r.Body)
		if err != nil {
			http.Error(w, `{"error":"proxy request failed"}`, http.StatusInternalServerError)
			return
		}
		proxyReq.Header.Set("Content-Type", r.Header.Get("Content-Type"))
		proxyReq.Header.Set("X-Api-Key", apiKey)
		resp, err := http.DefaultClient.Do(proxyReq)
		if err != nil {
			http.Error(w, fmt.Sprintf(`{"error":"%s"}`, err.Error()), http.StatusBadGateway)
			return
		}
		defer resp.Body.Close()
		for k, vs := range resp.Header {
			for _, v := range vs {
				w.Header().Add(k, v)
			}
		}
		w.WriteHeader(resp.StatusCode)
		io.Copy(w, resp.Body)
	})
	// Full-traffic PCAP storage (written by the capture sidecar): stats,
	// segment listing, and per-IP extraction/download.
	mux.HandleFunc("/pcap/stats", pcapStatsHandler(cfg.PCAP.Dir))
	mux.HandleFunc("/pcap/files", pcapFilesHandler(cfg.PCAP.Dir))
	mux.HandleFunc("/pcap/extract", pcapExtractHandler(cfg.PCAP.Dir, cfg.PCAP.MaxExtractMB))
	// Determine which manifest backend to use for handlers.
	var manifestStore manifest.ManifestStore
	if pcapSQLiteManifest != nil {
		manifestStore = pcapSQLiteManifest
	} else {
		manifestStore = pcapManifest // may be nil — handlers handle nil gracefully
	}

	// Wire segment lookup for PCAP-P2: populate segment_ids on each flow
	// at write time so PCAP extraction can skip irrelevant segments.
	if manifestStore != nil {
		dispatcher.SetSegmentLookup(func(firstNs, lastNs int64) []uint32 {
			segs := manifestStore.SegmentsInRange(firstNs, lastNs)
			ids := make([]uint32, 0, len(segs))
			for _, s := range segs {
				ids = append(ids, s.ID)
			}
			return ids
		})
		slog.Info("segment_ids: lookup enabled for session_flows")
	}

	mux.HandleFunc("/pcap/session", pcapSessionHandler(cfg.PCAP.Dir, cfg.PCAP.MaxExtractMB, manifestStore))
	mux.HandleFunc("/pcap/sessions", pcapSessionsHandler(cfg.PCAP.Dir, cfg.PCAP.MaxExtractMB, manifestStore))
	mux.HandleFunc("/pcap/manifest", pcapManifestHandler(manifestStore))
	mux.HandleFunc("/pcap/session-index", pcapSessionIndexHandler(chQuery, manifestStore))
	// Multi-machine PCAP federation: peer-callable segment extraction +
	// coordinating handler that fans out to remote probes.
	var fed *pcapfederation.Federation
	if len(cfg.Peers) > 0 {
		peers := make([]pcapfederation.Peer, 0, len(cfg.Peers))
		for _, p := range cfg.Peers {
			peers = append(peers, pcapfederation.Peer{
				ProbeID:  p.ProbeID,
				Endpoint: p.Endpoint,
				Token:    p.Token,
			})
		}
		fed = pcapfederation.New(pcapfederation.Config{
			LocalProbeID: cfg.Agent.ProbeID,
			Peers:        peers,
		})
		slog.Info("pcap federation: enabled", "peers", len(peers))
	}
	mux.HandleFunc("/pcap/segment-extract", pcapSegmentExtractHandler(cfg.PCAP.Dir, manifestStore))
	mux.HandleFunc("/pcap/session-by-id", pcapSessionByIDHandler(cfg.PCAP.Dir, cfg.PCAP.MaxExtractMB, manifestStore, chQuery))
	mux.HandleFunc("/pcap/session-federated", pcapSessionFederatedHandler(
		cfg.PCAP.Dir, cfg.PCAP.MaxExtractMB, manifestStore, fed, chQuery, cfg.Agent.TenantID,
	))
	mux.HandleFunc("/api-docs", apiDocsHandler())
	mux.HandleFunc("/ndpi", ndpiHandler(stats))
	mux.HandleFunc("/ndpi/named", ndpiNamedHandler(stats))
	mux.HandleFunc("/api/vpn/detections", vpnDetectionsHandler())
	mux.HandleFunc("/api/vpn/stats", vpnStatsHandler())
	mux.HandleFunc("/api/ip/lookup", ipLookupHandler)
	mux.HandleFunc("/alert/limiter", alertLimiterHandler(limiter))
	mux.HandleFunc("/alert/rules", alertRulesHandler(ruleStore))
	var causalConn driver.Conn
	if chQuery != nil {
		causalConn = chQuery.Conn()
	}
	mux.HandleFunc("/causal/chain", causalChainHandler(causalConn, cfg.Agent.TenantID, cfg.Agent.ProbeID))
	mux.HandleFunc("/causal/patterns", causalPatternsHandler())
	mux.HandleFunc("/causal/match", causalMatchHandler(causalConn, cfg.Agent.TenantID, cfg.Agent.ProbeID))
	mux.HandleFunc("/api/config", func(w http.ResponseWriter, r *http.Request) {
		switch r.Method {
		case http.MethodGet:
			handleGetConfig(w, r)
		case http.MethodPost:
			handlePostConfig(w, r)
		default:
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		}
	})
	SetYAMLConfigPath(*configPath)
	mux.HandleFunc("/api/config/yaml", func(w http.ResponseWriter, r *http.Request) {
		switch r.Method {
		case http.MethodGet:
			handleGetYAMLConfig(w, r)
		case http.MethodPost:
			handlePostYAMLConfig(w, r)
		default:
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		}
	})

	// ─── AI Chat analysis ──────────────────────────────────────────────
	{
		ndpiSnapper := func() []map[string]any {
			hist := stats.SnapshotNdpiProtoCounts()
			rows := make([]map[string]any, 0, len(hist))
			for k, v := range hist {
				rows = append(rows, map[string]any{
					"master": uint16(k >> 16), "app": uint16(k & 0xffff),
					"master_name": intel.NdpiProto(uint16(k >> 16)),
					"app_name":    intel.NdpiProto(uint16(k & 0xffff)),
					"count":       v,
				})
			}
			return rows
		}
		getLLMConfig := func() llm.Config {
			// Uplink mode: deepshield.enabled or legacy llm.uplink_mode.
			// Route LLM calls through the server proxy; the server
			// injects the model alias before forwarding to the gateway.
			if cfg.DeepShield.Enabled || cfg.LLM.UplinkMode {
				endpoint := ""
				if uplinkManager != nil {
					endpoint = uplinkManager.LLMEndpoint()
				}
				if endpoint == "" && cfg.DeepShieldServerURL() != "" {
					endpoint = strings.TrimRight(cfg.DeepShieldServerURL(), "/") + "/api/v1/agent"
				}
				if endpoint != "" {
					return llm.Config{
						Endpoint: endpoint,
						Model:    "", // server decides the model
						APIKey:   cfg.DeepShield.APIKey,
						AuthMode: "apikey",
						AgentID:  cfg.Agent.ProbeID,
					}
				}
			}
			// Direct mode (no uplink) — agent talks to LLM directly
			return llm.Config{
				Endpoint: cfg.LLM.Endpoint,
				Model:    cfg.LLM.Model,
				APIKey:   cfg.LLM.APIKey,
			}
		}
		// Auto-detect tshark binary
		tsharkBin, _ := exec.LookPath("tshark")
		pcapCfg := pcapToolsConfig{
			PcapDir:     cfg.PCAP.Dir,
			TsharkBin:   tsharkBin,
			FlowfeatBin: cfg.Flowfeat.BinPath,
			ZeekBin:     cfg.Zeek.BinPath,
			ZeekScripts: cfg.Zeek.ScriptsDir,
		}
		chatP := chatParams{
			MaxRounds:       cfg.DeepShield.Chat.MaxRounds,
			MaxOutputChars:  cfg.DeepShield.Chat.MaxOutputChars,
			CodeTimeoutS:    cfg.DeepShield.Chat.CodeTimeoutS,
			SQLTimeoutS:     cfg.DeepShield.Chat.SQLTimeoutS,
			ToolTimeoutS:    cfg.DeepShield.Chat.ToolTimeoutS,
			QueryTimeoutS:   cfg.DeepShield.Chat.QueryTimeoutS,
			MaxSQLRows:      cfg.DeepShield.Chat.MaxSQLRows,
			StreamChunkSize: cfg.DeepShield.Chat.StreamChunkSize,
		}
		mux.HandleFunc("/api/chat", chatHandler(chQuery, func() statsSnap { return snapshotStats(stats) }, ndpiSnapper, getLLMConfig, pcapCfg, chatP))
		mux.HandleFunc("/api/chat/history", handleChatHistory)
		mux.HandleFunc("/api/chat/audit", handleChatAudit)
		mux.HandleFunc("/api/chat/pricing", handleChatPricing)
		SetChatHistoryDir(filepath.Join(filepath.Dir(*configPath), "chat-history"))
		SetAuditDir(filepath.Join(filepath.Dir(*configPath), "chat-audit"))
		// Pricing is pushed from DeepShield-Server via heartbeat/config_sync.
		// Defaults (100x DeepSeek) apply until server pushes an update.
	}

	// ─── DeepShield uplink control ────────────────────────────────────────
	mux.HandleFunc("/api/uplink/status", handleUplinkStatus)
	mux.HandleFunc("/api/uplink/connect", handleUplinkConnect)
	mux.HandleFunc("/api/uplink/disconnect", handleUplinkDisconnect)

	// ─── LLM config (大模型设置) ─────────────────────────────────────────
	mux.HandleFunc("/api/llm/test", handleLLMTest)
	mux.HandleFunc("/api/llm/models", handleLLMModels)
	mux.HandleFunc("/api/llm/config", func(w http.ResponseWriter, r *http.Request) {
		switch r.Method {
		case http.MethodGet:
			handleLLMGetConfig(w, r)
		case http.MethodPost:
			handleLLMSaveConfig(w, r)
		default:
			writeJSON(w, http.StatusMethodNotAllowed, map[string]string{"error": "method not allowed"})
		}
	})

	// ─── Config hot-update endpoints ──────────────────────────────────────
	if globalConfigSync != nil {
		mux.HandleFunc("/api/config/sync/status", configSyncStatusHandler(globalConfigSync))
		mux.HandleFunc("/api/config/sync/trigger", configSyncTriggerHandler(globalConfigSync))
		slog.Info("config sync: enabled", "server", cfg.DeepShieldServerURL())
	}

	// ─── Pull query endpoint (server queries agent's local data) ─────────
	if cfg.DeepShield.Pull.Enabled && chQuery != nil {
		pullHandler = uplink.NewPullHandler(uplink.PullConfig{
			Conn:     chQuery.Conn(),
			Database: cfg.Store.ClickHouse.Database,
			MaxRows:  cfg.DeepShield.Pull.MaxRows,
			APIKey:   cfg.DeepShield.APIKey,
		})
		mux.HandleFunc("/api/query", handlePullQuery)
		slog.Info("uplink: pull query endpoint enabled", "path", "/api/query")
	}

	// ─── 运维健康监控 ─────────────────────────────────────────────────────
	healthCollector := NewHealthCollector(stats, st, chQuery, cfg.Agent.Iface, cfg.Agent.TenantID, cfg.Agent.ProbeID)
	go healthCollector.Start(context.Background(), 5*time.Second)
	mux.HandleFunc("/ops/health", healthSnapshotHandler(healthCollector))
	mux.HandleFunc("/ops/health/history", healthHistoryHandler(healthCollector, chQuery))
	mux.HandleFunc("/ops/database", opsDbHealthHandler(chQuery))
	mux.HandleFunc("/ops/storage", opsStorageHealthHandler(cfg.PCAP.Dir))
	mux.HandleFunc("/storage/overview", storageOverviewHandler())
	mux.HandleFunc("/network/interfaces", networkInterfacesHandler())
	mux.HandleFunc("/system/check", systemCheckHandler(chQuery))
	mux.HandleFunc("/system/logs", systemLogsHandler("/tmp/agent.log"))

	// ─── NetVisor Controller proxy ────────────────────────────────────────
	// Forward /api/nv/* to the NetVisor controller backend.
	nvTarget := cfg.NetVisor.ControllerURL
	if nvTarget == "" {
		nvTarget = "http://127.0.0.1:9091"
	}
	nvProxy := netvisorProxy(nvTarget)
	mux.Handle("/api/nv/", nvProxy)
	slog.Info("netvisor proxy enabled", "target", nvTarget)

	// Optional: serve the built dashboard SPA at /ui/. We use HashHistory
	// in the SPA so no server-side fallback is needed — every browser URL
	// is /ui/index.html plus a #/route fragment that the SPA handles.
	if *uiDir != "" {
		fs := http.FileServer(http.Dir(*uiDir))
		mux.Handle("/ui/", http.StripPrefix("/ui/", fs))
		// Convenience: bare / redirects into the dashboard.
		mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path != "/" {
				http.NotFound(w, r)
				return
			}
			http.Redirect(w, r, "/ui/", http.StatusFound)
		})
		slog.Info("dashboard UI mounted at /ui/", "dir", *uiDir)

		// Serve documentation site (MkDocs output) at /site/ if available.
		// Auto-detect: <ui-dir>/../site or <repo-root>/site.
		for _, candidate := range []string{
			*uiDir + "/../../site",
			"site",
			"../../site",
		} {
			if info, err := os.Stat(candidate); err == nil && info.IsDir() {
				docsFS := http.FileServer(http.Dir(candidate))
				mux.Handle("/site/", http.StripPrefix("/site/", docsFS))
				slog.Info("documentation mounted at /site/", "dir", candidate)
				break
			}
		}
	}

	srv := &http.Server{
		Addr:              effListen,
		Handler:           withCORS(mux),
		ReadHeaderTimeout: 5 * time.Second,
	}

	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()

	// ─── 数据库行数保留（max_rows）后台 janitor ───────────────────────────
	// ClickHouse TTL 按时间裁剪；这里按"最多存储多少条目"裁剪：保留每张表最新
	// N 行，超出部分定期删除。仅在 ClickHouse 可用且 retention.enabled 时运行。
	if chQuery != nil && cfg.Store.Retention.Enabled && len(cfg.Store.Retention.MaxRows) > 0 {
		slog.Info("retention: enabled",
			"interval", cfg.retentionInterval(), "tables", len(cfg.Store.Retention.MaxRows))
		go chQuery.RunRetention(ctx, cfg.retentionInterval(), cfg.Store.Retention.MaxRows)
	}

	// ─── Results Syncer: 定期将 results 文件入库 + 文件保留清理 ─────────────
	if effDSN != "" && cfg.ResultsSync.Enabled {
		rsCfg := results.Config{
			Enabled:         true,
			IntervalSeconds: cfg.ResultsSync.IntervalSeconds,
			RetentionDays:   cfg.ResultsSync.RetentionDays,
			ResultsDir:      resultsDir,
			DSN:             effDSN,
			TenantID:        cfg.Agent.TenantID,
			ProbeID:         cfg.Agent.ProbeID,
		}
		rsSyncer := results.New(rsCfg, logger.With("component", "results_syncer"))
		go rsSyncer.Run(ctx)
		slog.Info("results_syncer: enabled",
			"interval_s", cfg.ResultsSync.IntervalSeconds,
			"retention_days", cfg.ResultsSync.RetentionDays)
	}

	// ─── flowfeat：lzprobe 流特征离线抽取 worker ───────────────────────────
	// 定时全量处理已封口的 PCAP 段，抽取每连接特征向量写入 flow_features。
	// 需要 ClickHouse + 已构建的 netsentry-flowfeat 二进制（flowfeat.bin_path）。
	if chQuery != nil && cfg.Flowfeat.Enabled && strings.TrimSpace(cfg.Flowfeat.BinPath) != "" {
		fw := &flowfeatWorker{
			cfg: flowfeatConfig{
				BinPath:        cfg.Flowfeat.BinPath,
				Interval:       cfg.flowfeatInterval(),
				WorkDir:        cfg.Flowfeat.WorkDir,
				MaxSegsPerTick: cfg.Flowfeat.MaxSegsPerTick,
				UDPTimeoutS:    cfg.Flowfeat.UDPTimeoutS,
				ConnTimeoutS:   cfg.Flowfeat.ConnTimeoutS,
				FFTTopN:        cfg.Flowfeat.FFTTopN,
			},
			pcapDir:  cfg.PCAP.Dir,
			store:    chQuery,
			tenantID: cfg.Agent.TenantID,
			probeID:  cfg.Agent.ProbeID,
			log:      logger.With("component", "flowfeat"),
			manifest: manifestStore,
		}
		go runFlowfeatWorker(ctx, fw)
	} else if cfg.Flowfeat.Enabled {
		slog.Warn("flowfeat: enabled but inactive (needs ClickHouse + flowfeat.bin_path)")
	}

	// ─── flowfeat online: real-time per-packet feature extraction ──────────
	if cfg.FlowfeatOnline.Enabled {
		ffCfg := flowfeat.Config{
			Enabled:       true,
			FFTTopN:       cfg.FlowfeatOnline.FFTTopN,
			MaxIATSamples: cfg.FlowfeatOnline.MaxIATSamples,
			MaxFlows:      cfg.FlowfeatOnline.MaxFlows,
			IdleTimeout:   time.Duration(cfg.FlowfeatOnline.IdleTimeoutS) * time.Second,
			TDigestComp:   cfg.FlowfeatOnline.TDigestComp,
		}
		// Apply defaults for zero-value config fields.
		if ffCfg.FFTTopN <= 0 {
			ffCfg.FFTTopN = 10
		}
		if ffCfg.MaxIATSamples <= 0 {
			ffCfg.MaxIATSamples = 10000
		}
		if ffCfg.MaxFlows <= 0 {
			ffCfg.MaxFlows = 500000
		}
		if ffCfg.IdleTimeout <= 0 {
			ffCfg.IdleTimeout = 120 * time.Second
		}
		if ffCfg.TDigestComp <= 0 {
			ffCfg.TDigestComp = 100
		}
		sweepInterval := time.Duration(cfg.FlowfeatOnline.SweepIntervalS) * time.Second
		if sweepInterval <= 0 {
			sweepInterval = 30 * time.Second
		}
		dispatcher.SetFlowFeatManagers(ffCfg, st, func(shard int) *slog.Logger {
			return logger.With("component", "flowfeat-online", "shard", shard)
		})
		dispatcher.RunFlowFeatSweepers(ctx, sweepInterval)
		slog.Info("flowfeat-online: enabled",
			"fft_top_n", ffCfg.FFTTopN,
			"max_iat_samples", ffCfg.MaxIATSamples,
			"max_flows", ffCfg.MaxFlows,
			"idle_timeout", ffCfg.IdleTimeout,
			"sweep_interval", sweepInterval,
			"shards", dispatcher.ShardCount())
	}

	// ─── Security Analysis Engine ─────────────────────────────────────────
	// Periodic anomaly detection (DNS, beaconing, TLS), domain risk scoring,
	// multi-source attack chain correlation, and daily security posture
	// reports. Results batch-persisted to dedicated ClickHouse tables.
	var analysisEngine *analysis.Engine
	if cfg.Analysis.Enabled && chQuery != nil {
		// Ensure ClickHouse tables exist
		if err := analysis.EnsureTables(ctx, chQuery.Conn()); err != nil {
			slog.Warn("analysis: table creation failed (non-fatal)", "err", err)
		}

		analysisCfg := analysis.Config{
			Enabled:  true,
			TenantID: cfg.Agent.TenantID,
			ProbeID:  cfg.Agent.ProbeID,
			DNSAnomaly: analysis.DNSAnomalyConfig{
				Enabled:              cfg.Analysis.DNSAnomaly.Enabled,
				IntervalSeconds:      cfg.Analysis.DNSAnomaly.IntervalSeconds,
				DGAThreshold:         cfg.Analysis.DNSAnomaly.DGAThreshold,
				DGAClusterMin:        cfg.Analysis.DNSAnomaly.DGAClusterMin,
				NXDomainRatioThresh:  cfg.Analysis.DNSAnomaly.NXDomainRatioThresh,
				NXDomainMinQueries:   cfg.Analysis.DNSAnomaly.NXDomainMinQueries,
				TunnelQueryThreshold: cfg.Analysis.DNSAnomaly.TunnelQueryThreshold,
				TunnelAvgLenThresh:   cfg.Analysis.DNSAnomaly.TunnelAvgLenThresh,
				MaxResults:           cfg.Analysis.DNSAnomaly.MaxResults,
				CriticalThreshold:    cfg.Analysis.DNSAnomaly.CriticalThreshold,
			},
			Beaconing: analysis.BeaconingConfig{
				Enabled:           cfg.Analysis.Beaconing.Enabled,
				IntervalSeconds:   cfg.Analysis.Beaconing.IntervalSeconds,
				MinConnections:    cfg.Analysis.Beaconing.MinConnections,
				MaxStddevSeconds:  cfg.Analysis.Beaconing.MaxStddevSeconds,
				MaxJitter:         cfg.Analysis.Beaconing.MaxJitter,
				MaxResults:        cfg.Analysis.Beaconing.MaxResults,
				MinGapSeconds:     cfg.Analysis.Beaconing.MinGapSeconds,
				MaxGapSeconds:     cfg.Analysis.Beaconing.MaxGapSeconds,
				EmitThreshold:     cfg.Analysis.Beaconing.EmitThreshold,
				CriticalThreshold: cfg.Analysis.Beaconing.CriticalThreshold,
			},
			DomainRisk: analysis.DomainRiskConfig{
				Enabled:          cfg.Analysis.DomainRisk.Enabled,
				IntervalSeconds:  cfg.Analysis.DomainRisk.IntervalSeconds,
				TopN:             cfg.Analysis.DomainRisk.TopN,
				MinRiskThreshold: cfg.Analysis.DomainRisk.MinRiskThreshold,
				WeightDGA:        cfg.Analysis.DomainRisk.WeightDGA,
				WeightIOC:        cfg.Analysis.DomainRisk.WeightIOC,
				WeightClient:     cfg.Analysis.DomainRisk.WeightClient,
				WeightNXDomain:   cfg.Analysis.DomainRisk.WeightNXDomain,
				WeightFrequency:  cfg.Analysis.DomainRisk.WeightFrequency,
				WeightLength:     cfg.Analysis.DomainRisk.WeightLength,
				FrequencyDivisor: cfg.Analysis.DomainRisk.FrequencyDivisor,
			},
			Correlator: analysis.CorrelatorConfig{
				Enabled:           cfg.Analysis.Correlator.Enabled,
				LookbackSeconds:   cfg.Analysis.Correlator.LookbackSeconds,
				MinStages:         cfg.Analysis.Correlator.MinStages,
				MaxAlerts:         cfg.Analysis.Correlator.MaxAlerts,
				MaxIOCHits:        cfg.Analysis.Correlator.MaxIOCHits,
				CriticalThreshold: cfg.Analysis.Correlator.CriticalThreshold,
				HighThreshold:     cfg.Analysis.Correlator.HighThreshold,
			},
			DailyReport: analysis.DailyReportConfig{
				Enabled:        cfg.Analysis.DailyReport.Enabled,
				Hour:           cfg.Analysis.DailyReport.Hour,
				OutputDir:      cfg.Analysis.DailyReport.OutputDir,
				TopN:           cfg.Analysis.DailyReport.TopN,
				WeightCritical: cfg.Analysis.DailyReport.WeightCritical,
				WeightWarning:  cfg.Analysis.DailyReport.WeightWarning,
				WeightIOC:      cfg.Analysis.DailyReport.WeightIOC,
				WeightSuricata: cfg.Analysis.DailyReport.WeightSuricata,
				MaxRiskScore:   cfg.Analysis.DailyReport.MaxRiskScore,
			},
		}

		conn := chQuery.Conn()
		analysisEngine = analysis.NewEngine(analysisCfg, conn,
			logger.With("component", "analysis"),
			func(ctx context.Context, events []*analysis.SecurityEvent) error {
				return analysis.FlushSecurityEvents(ctx, conn, events)
			},
			func(ctx context.Context, scores []*analysis.DomainRiskScore) error {
				return analysis.FlushDomainRiskScores(ctx, conn, scores)
			},
			func(ctx context.Context, chains []*analysis.IncidentChain) error {
				return analysis.FlushIncidentChains(ctx, conn, chains)
			},
			func(ctx context.Context, stats []*analysis.DailyStats) error {
				return analysis.FlushDailyStats(ctx, conn, stats)
			},
		)
		go analysisEngine.Run(ctx)
		analysisEngine.RegisterHandlers(mux)
		slog.Info("analysis engine: started",
			"dns_anomaly", cfg.Analysis.DNSAnomaly.Enabled,
			"beaconing", cfg.Analysis.Beaconing.Enabled,
			"domain_risk", cfg.Analysis.DomainRisk.Enabled,
			"correlator", cfg.Analysis.Correlator.Enabled,
			"daily_report", cfg.Analysis.DailyReport.Enabled)
	}

	// ─── Suricata IDS (managed subprocess) ─────────────────────────────
	// Runs Suricata as a child process with independent AF_PACKET socket,
	// ingests eve.json alerts into the unified alert pipeline.
	var suricataMgr *suricata.Manager
	if cfg.Suricata.Enabled {
		// Auto-detect Suricata mode from config or --capture-mode flag:
		// AF_XDP redirects packets to userspace, bypassing kernel AF_PACKET,
		// so Suricata must use TAP mode (capture mirrors to TAP device) or
		// pcap offline mode as fallback.
		suricataMode := cfg.Suricata.Mode
		if suricataMode == "" {
			if *captureMode == "af_xdp" {
				suricataMode = "tap" // prefer TAP (real-time, multi-threaded)
			} else {
				suricataMode = "af_packet"
			}
		}
		suricataCfg := suricata.Config{
			Enabled:         true,
			BinPath:         cfg.Suricata.BinPath,
			ConfigDir:       cfg.Suricata.ConfigDir,
			OutputDir:       filepath.Join(resultsDir, "suricata"),
			RulePath:        suricataRulesDir,
			Mode:            suricataMode,
			Iface:           cfg.Suricata.Iface,
			ClusterID:       cfg.Suricata.ClusterID,
			RuleUpdateHours: cfg.Suricata.RuleUpdateHours,
			HomeNet:         cfg.Suricata.HomeNet,
			MaxRestarts:     cfg.Suricata.MaxRestarts,
			RuleIDOffset:    cfg.Suricata.RuleIDOffset,
			PcapDir:         cfg.PCAP.Dir,
			IntervalSeconds: cfg.Suricata.IntervalSeconds,
			TapDevice:       cfg.Suricata.TapDevice,
		}
		suricataMgr = suricata.NewManager(suricataCfg, st, caches.Alerts, logger.With("component", "suricata"))
		// After suricata-update refreshes ET Open rules, merge DeepShield rules before reload
		if iocPuller != nil {
			suricataMgr.PostUpdateHook = func() {
				iocPuller.MergeRulesIntoSuricata()
			}
		}
		if err := suricataMgr.Start(ctx); err != nil {
			slog.Warn("suricata: failed to start", "err", err)
		}
	} else {
		slog.Info("suricata: disabled")
	}
	mux.HandleFunc("/suricata/status", suricataStatusHandler(suricataMgr))

	// ── ML inference client (M2) ──────────────────────────────────────
	// Connects to the netsentry-ml service for flow classification.
	// Nil-safe: when disabled, all calls are no-ops.
	var mlClient *ml.Client
	if cfg.ML.Enabled && cfg.ML.Endpoint != "" {
		mlClient = ml.NewClient(ml.Config{
			Endpoint:  cfg.ML.Endpoint,
			BatchSize: cfg.ML.BatchSize,
			Timeout:   time.Duration(cfg.ML.TimeoutS) * time.Second,
			Logger:    logger.With("component", "ml"),
		})
		flushInterval := time.Duration(cfg.ML.FlushIntervalS) * time.Second
		go mlClient.RunFlusher(ctx, flushInterval, func(result ml.InferenceResult) {
			logger.Debug("ml inference result",
				"flow_hash", result.FlowHash,
				"label", result.Label,
				"confidence", result.Confidence,
			)
		})
		slog.Info("ml inference client enabled",
			"endpoint", cfg.ML.Endpoint,
			"batch_size", cfg.ML.BatchSize,
			"flush_interval_s", cfg.ML.FlushIntervalS)
	}

	// 启动 IPC reader
	readerDone := make(chan error, 1)
	go func() { readerDone <- reader.Start(ctx) }()

	// 启动每个分片的 reassembly 后台 sweeper（清理 idle / FIN / RST 半流）
	reasmDone := dispatcher.RunReassembly(ctx)

	// 启动 alert limiter sweep（每 30s 清理过期 (flow,rule) 记录）
	go limiter.Run(ctx)

	// 启动 correlator sweep（每秒触发一次 DNS query 超时检查）
	go func() {
		t := time.NewTicker(1 * time.Second)
		defer t.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case now := <-t.C:
				dispatcher.SweepCorrelators(now)
			}
		}
	}()

	// 启动 HTTP
	go func() {
		slog.Info("HTTP listening", "addr", effListen)
		if err := srv.ListenAndServe(); err != nil && err != http.ErrServerClosed {
			slog.Error("HTTP server error", "err", err)
			os.Exit(1)
		}
	}()

	// Traffic stats GC (every 60s, prune stale online users).
	go func() {
		t := time.NewTicker(60 * time.Second)
		defer t.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-t.C:
				tsAgg.GC()
			}
		}
	}()

	// Persist per-minute traffic rollup rows to ClickHouse (traffic_metrics_1m)
	// for the NetVisor 系统信息 / 流量概况 日/周/月 charts. Aligns to wall-
	// clock minute boundaries so buckets stay stable across restarts.
	if chQuery != nil {
		go func() {
			// Sleep until the next minute boundary so subsequent ticks fall
			// on second-0 of each minute.
			now := time.Now()
			next := now.Truncate(time.Minute).Add(time.Minute)
			select {
			case <-ctx.Done():
				return
			case <-time.After(time.Until(next)):
			}
			t := time.NewTicker(time.Minute)
			defer t.Stop()
			persistOnce := func(tick time.Time) {
				metric := tsAgg.SnapshotMinute(tick.Add(-time.Minute).Truncate(time.Minute))
				row := store.TrafficMetric1mRow{
					Timestamp:   metric.Timestamp,
					AvgBps:      metric.AvgBps,
					MaxBps:      metric.MaxBps,
					AvgPps:      metric.AvgPps,
					MaxPps:      metric.MaxPps,
					NewConns:    metric.NewConns,
					OnlineUsers: metric.OnlineUsers,
				}
				pctx, cancel := context.WithTimeout(ctx, 5*time.Second)
				defer cancel()
				if err := chQuery.InsertTrafficMetric1m(pctx, cfg.Agent.TenantID, cfg.Agent.ProbeID, row); err != nil {
					slog.Warn("traffic_metrics_1m: persist failed", "err", err)
				}
			}
			persistOnce(next) // write the just-completed minute
			for {
				select {
				case <-ctx.Done():
					return
				case tick := <-t.C:
					persistOnce(tick)
				}
			}
		}()
		slog.Info("traffic_metrics_1m: minutely rollup persistence enabled")
	}

	// 周期 stats 日志
	go statsLogger(ctx, stats)

	<-ctx.Done()
	slog.Info("shutting down")

	shutdownCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := srv.Shutdown(shutdownCtx); err != nil {
		slog.Error("HTTP shutdown error", "err", err)
	}
	if err := <-readerDone; err != nil && err != context.Canceled {
		slog.Error("IPC reader error", "err", err)
	}
	if err := <-reasmDone; err != nil && err != context.Canceled {
		slog.Error("reassembly sweeper error", "err", err)
	}
	// Stop Suricata subprocess gracefully.
	if suricataMgr != nil {
		suricataMgr.Stop()
	}
	// Flush pending store batches (5s deadline so we don't hang on shutdown).
	flushCtx, flushCancel := context.WithTimeout(context.Background(), 5*time.Second)
	if err := st.Close(flushCtx); err != nil {
		slog.Error("store close error", "err", err)
	}
	flushCancel()
	slog.Info("stopped", "final_stats", fmt.Sprintf("%+v", snapshotStats(stats)))
}

// ───── stats / recent HTTP handlers ───────────────────────────────────────

type statsSnap struct {
	Packets          uint64 `json:"packets"`
	Bytes            uint64 `json:"bytes"`
	Flows            uint64 `json:"flows"`
	Heartbeats       uint64 `json:"heartbeats"`
	DNSParsed        uint64 `json:"dns_parsed"`
	HTTPParsed       uint64 `json:"http_parsed"`
	TLSParsed        uint64 `json:"tls_parsed"`
	SMTPParsed       uint64 `json:"smtp_parsed"`
	FTPParsed        uint64 `json:"ftp_parsed"`
	TelnetParsed     uint64 `json:"telnet_parsed"`
	DBParsed         uint64 `json:"db_parsed"`
	AuthParsed       uint64 `json:"auth_parsed"`
	ParseErrors      uint64 `json:"parse_errors"`
	DNSTxPaired      uint64 `json:"dns_tx_paired"`
	DNSTxTimeout     uint64 `json:"dns_tx_timeout"`
	HTTPTxPaired     uint64 `json:"http_tx_paired"`
	HTTPTxTimeout    uint64 `json:"http_tx_timeout"`
	NdpiClassified   uint64 `json:"ndpi_classified"`
	NdpiFinal        uint64 `json:"ndpi_final"`
	NdpiRiskFlagged  uint64 `json:"ndpi_risk_flagged"`
	AlertsEmitted    uint64 `json:"alerts_emitted"`
	AlertsSuppressed uint64 `json:"alerts_suppressed"`
	LastHbWorkerID   uint32 `json:"last_hb_worker_id"`
	LastHbRxPackets  uint64 `json:"last_hb_rx_packets"`

	// Capture-side aggregate stats (from all worker heartbeats).
	CaptureRxPackets uint64  `json:"capture_rx_packets"`
	CaptureRxBytes   uint64  `json:"capture_rx_bytes"`
	CaptureIpcPushed uint64  `json:"capture_ipc_pushed"`
	CaptureIpcDrops  uint64  `json:"capture_ipc_drops"`
	CaptureFlowCount uint64  `json:"capture_flow_count"`
	IpcDropRate      float64 `json:"ipc_drop_rate"` // capture_ipc_drops / (pushed+drops)

	// Per-protocol packet counters (from IPC-delivered packets).
	TCPPackets  uint64 `json:"tcp_packets"`
	UDPPackets  uint64 `json:"udp_packets"`
	ICMPPackets uint64 `json:"icmp_packets"`

	// TCP connection metrics.
	AvgLatency  float64 `json:"avg_latency"` // rolling avg TCP connect latency (ms)
	LossRate    float64 `json:"loss_rate"`   // IPC drop rate (0..1)
	SYNCount    uint64  `json:"syn_count"`
	SYNACKCount uint64  `json:"synack_count"`
}

func snapshotStats(s *pipeline.Stats) statsSnap {
	pushed := s.CaptureIpcPushed.Load()
	drops := s.CaptureIpcDrops.Load()
	var dropRate float64
	if total := pushed + drops; total > 0 {
		dropRate = float64(drops) / float64(total)
	}
	return statsSnap{
		Packets:          s.Packets.Load(),
		Bytes:            s.Bytes.Load(),
		Flows:            s.Flows.Load(),
		Heartbeats:       s.Heartbeats.Load(),
		DNSParsed:        s.DNSParsed.Load(),
		HTTPParsed:       s.HTTPParsed.Load(),
		TLSParsed:        s.TLSParsed.Load(),
		SMTPParsed:       s.SMTPParsed.Load(),
		FTPParsed:        s.FTPParsed.Load(),
		TelnetParsed:     s.TelnetParsed.Load(),
		DBParsed:         s.DBParsed.Load(),
		AuthParsed:       s.AuthParsed.Load(),
		ParseErrors:      s.ParseErrors.Load(),
		DNSTxPaired:      s.DNSTxPaired.Load(),
		DNSTxTimeout:     s.DNSTxTimeout.Load(),
		HTTPTxPaired:     s.HTTPTxPaired.Load(),
		HTTPTxTimeout:    s.HTTPTxTimeout.Load(),
		NdpiClassified:   s.NdpiClassified.Load(),
		NdpiFinal:        s.NdpiFinal.Load(),
		NdpiRiskFlagged:  s.NdpiRiskFlagged.Load(),
		AlertsEmitted:    s.AlertsEmitted.Load(),
		AlertsSuppressed: s.AlertsSuppressed.Load(),
		LastHbWorkerID:   s.LastHbWorker.Load(),
		LastHbRxPackets:  s.LastHbRxPkts.Load(),
		CaptureRxPackets: s.CaptureRxPackets.Load(),
		CaptureRxBytes:   s.CaptureRxBytes.Load(),
		CaptureIpcPushed: pushed,
		CaptureIpcDrops:  drops,
		CaptureFlowCount: s.CaptureFlowCount.Load(),
		IpcDropRate:      dropRate,
		TCPPackets:       s.TCPPackets.Load(),
		UDPPackets:       s.UDPPackets.Load(),
		ICMPPackets:      s.ICMPPackets.Load(),
		AvgLatency:       s.AvgLatencyMs(),
		LossRate:         dropRate,
		SYNCount:         s.SYNCount.Load(),
		SYNACKCount:      s.SYNACKCount.Load(),
	}
}

// alertLimiterHandler exposes the live alert rate-limiter counters so we
// can confirm suppression is doing its job without inspecting logs.
//
//	admitted   = alerts that were emitted (one per unique (flow,rule) per TTL)
//	suppressed = duplicates rejected by the limiter
//	swept      = expired entries garbage-collected so far
//	live       = current map size (≈ active (flow,rule) under suppression)
func alertLimiterHandler(l *alert.RateLimiter) http.HandlerFunc {
	return func(w http.ResponseWriter, _ *http.Request) {
		admitted, suppressed, swept, live := l.Stats()
		writeJSON(w, http.StatusOK, map[string]any{
			"admitted":   admitted,
			"suppressed": suppressed,
			"swept":      swept,
			"live":       live,
		})
	}
}

// alertRulesHandler exposes the server-pushed alert rules currently loaded
// in the RuleStore. Useful for verifying ConfigSync delivered rules.
func alertRulesHandler(rs *alert.RuleStore) http.HandlerFunc {
	return func(w http.ResponseWriter, _ *http.Request) {
		writeJSON(w, http.StatusOK, map[string]any{
			"total":   rs.Count(),
			"enabled": rs.EnabledCount(),
			"rules":   rs.All(),
		})
	}
}

// ndpiHandler exposes the per-(master,app) protocol histogram captured by
// the dispatcher. Helpful for verifying nDPI is producing classifications.
// Output: { "protocols": [ {"master":91, "app":124, "count":42}, ... ] }
func ndpiHandler(s *pipeline.Stats) http.HandlerFunc {
	type row struct {
		Master uint16 `json:"master"`
		App    uint16 `json:"app"`
		Count  uint64 `json:"count"`
	}
	return func(w http.ResponseWriter, _ *http.Request) {
		hist := s.SnapshotNdpiProtoCounts()
		rows := make([]row, 0, len(hist))
		for k, v := range hist {
			rows = append(rows, row{Master: uint16(k >> 16), App: uint16(k & 0xffff), Count: v})
		}
		writeJSON(w, http.StatusOK, map[string]any{"protocols": rows})
	}
}

// ndpiNamedHandler is the dashboard-friendly variant of /ndpi: each row
// includes resolved master/app/category names from the intel package, so
// the UI doesn't have to ship the 441-entry mapping table.
func ndpiNamedHandler(s *pipeline.Stats) http.HandlerFunc {
	type row struct {
		Master     uint16 `json:"master"`
		App        uint16 `json:"app"`
		MasterName string `json:"master_name"`
		AppName    string `json:"app_name"`
		Count      uint64 `json:"count"`
	}
	return func(w http.ResponseWriter, _ *http.Request) {
		hist := s.SnapshotNdpiProtoCounts()
		rows := make([]row, 0, len(hist))
		for k, v := range hist {
			master := uint16(k >> 16)
			app := uint16(k & 0xffff)
			rows = append(rows, row{
				Master:     master,
				App:        app,
				MasterName: intel.NdpiProto(master),
				AppName:    intel.NdpiProto(app),
				Count:      v,
			})
		}
		writeJSON(w, http.StatusOK, map[string]any{"protocols": rows})
	}
}

func statsHandler(s *pipeline.Stats) http.HandlerFunc {
	return func(w http.ResponseWriter, _ *http.Request) {
		writeJSON(w, http.StatusOK, snapshotStats(s))
	}
}

// storeStatsHandler exposes the persistence layer's counters for ops visibility:
// pushed (accepted into queue), dropped (overflow), inserted (successful rows),
// batch_ok / batch_fail, last_err.
func storeStatsHandler(st store.Store) http.HandlerFunc {
	return func(w http.ResponseWriter, _ *http.Request) {
		s := st.Stats()
		var lastErr string
		if p := s.LastErrMsg.Load(); p != nil {
			lastErr = *p
		}
		pushed := s.Pushed.Load()
		dropped := s.Dropped.Load()
		var dropRate float64
		if total := pushed + dropped; total > 0 {
			dropRate = float64(dropped) / float64(total) * 100
		}
		writeJSON(w, http.StatusOK, map[string]any{
			"pushed":            pushed,
			"dropped":           dropped,
			"drop_rate_pct":     dropRate,
			"inserted":          s.Inserted.Load(),
			"batch_ok":          s.BatchOK.Load(),
			"batch_fail":        s.BatchFail.Load(),
			"backpressure_hits": s.BackpressureHits.Load(),
			"last_err":          lastErr,
		})
	}
}

// recentHandler 暴露 cache ring 当前内容。?n=50 限制返回数量。
func recentHandler(ring interface {
	SnapshotLast(int) []*model.Session
	Len() int
}) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		n := 50
		if s := r.URL.Query().Get("n"); s != "" {
			if v, err := strconv.Atoi(s); err == nil && v > 0 && v <= 1000 {
				n = v
			}
		}
		items := ring.SnapshotLast(n)
		writeJSON(w, http.StatusOK, map[string]any{
			"count": len(items),
			"total": ring.Len(),
			"items": items,
		})
	}
}

// recentFlowsHandler exposes the in-memory ring of nDPI-classified flows.
// Each entry is one FlowSnapshot with master/app/category/risk attached.
// Used by the dashboard's "Flows" tab to surface protocols beyond the
// four the agent has dedicated parsers for.
func recentFlowsHandler(ring *cache.Ring[model.Flow]) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		n := 200
		if s := r.URL.Query().Get("n"); s != "" {
			if v, err := strconv.Atoi(s); err == nil && v > 0 && v <= 4000 {
				n = v
			}
		}
		items := ring.SnapshotLast(n)
		writeJSON(w, http.StatusOK, map[string]any{
			"count": len(items),
			"total": ring.Len(),
			"items": items,
		})
	}
}

// recentHTTPTxHandler exposes paired HTTP request+response transactions.
// Each entry is a model.HTTPTransaction with request/response timestamps,
// latency, method+path, status_code, and content-type.
func recentHTTPTxHandler(ring *cache.Ring[model.HTTPTransaction]) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		n := 200
		if s := r.URL.Query().Get("n"); s != "" {
			if v, err := strconv.Atoi(s); err == nil && v > 0 && v <= 4000 {
				n = v
			}
		}
		items := ring.SnapshotLast(n)
		writeJSON(w, http.StatusOK, map[string]any{
			"count": len(items),
			"total": ring.Len(),
			"items": items,
		})
	}
}

// recentDNSTxHandler exposes paired DNS query+response transactions
// from the in-memory ring. Each entry is a model.DNSTransaction with
// query/response timestamps, latency, rcode, and answer IPs.
func recentDNSTxHandler(ring *cache.Ring[model.DNSTransaction]) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		n := 200
		if s := r.URL.Query().Get("n"); s != "" {
			if v, err := strconv.Atoi(s); err == nil && v > 0 && v <= 4000 {
				n = v
			}
		}
		items := ring.SnapshotLast(n)
		writeJSON(w, http.StatusOK, map[string]any{
			"count": len(items),
			"total": ring.Len(),
			"items": items,
		})
	}
}

// recentAlertsHandler is the alert-typed counterpart of recentHandler.
// Returns the most recent alerts (newest last) from the in-memory ring.
func recentAlertsHandler(ring *cache.Ring[model.Alert]) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		n := 100
		if s := r.URL.Query().Get("n"); s != "" {
			if v, err := strconv.Atoi(s); err == nil && v > 0 && v <= 2000 {
				n = v
			}
		}
		items := ring.SnapshotLast(n)
		writeJSON(w, http.StatusOK, map[string]any{
			"count": len(items),
			"total": ring.Len(),
			"items": items,
		})
	}
}

// setupLogger builds the structured, leveled logger used everywhere via
// slog's default. `level` comes from agent.yaml's agent.log_level — one of
// debug / info / warn / error (unknown → info). Every record carries
// svc=netsentry-agent and a level tag, e.g.:
//
//	time=2026-… level=WARN svc=netsentry-agent msg="…" key=val
func setupLogger(level string) *slog.Logger {
	var lvl slog.Level
	switch strings.ToLower(strings.TrimSpace(level)) {
	case "debug":
		lvl = slog.LevelDebug
	case "warn", "warning":
		lvl = slog.LevelWarn
	case "error":
		lvl = slog.LevelError
	default:
		lvl = slog.LevelInfo
	}
	h := slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: lvl})
	return slog.New(h).With("svc", appName)
}

func statsLogger(ctx context.Context, s *pipeline.Stats) {
	ticker := time.NewTicker(10 * time.Second)
	defer ticker.Stop()
	var prev statsSnap
	prevTime := time.Now()
	for {
		select {
		case <-ctx.Done():
			return
		case now := <-ticker.C:
			cur := snapshotStats(s)
			dt := now.Sub(prevTime).Seconds()
			dp := float64(cur.Packets-prev.Packets) / dt
			dB := float64(cur.Bytes-prev.Bytes) / dt
			slog.Info("ipc throughput",
				"pkt", cur.Packets, "pps", int64(dp), "bytes", cur.Bytes, "mbps", dB/1e6,
				"dns", cur.DNSParsed, "http", cur.HTTPParsed, "tls", cur.TLSParsed,
				"errs", cur.ParseErrors,
				"flows", cur.Flows, "hbs", cur.Heartbeats)
			prev = cur
			prevTime = now
		}
	}
}

// ───── HTTP handlers ─────────────────────────────────────────────────────

type healthResp struct {
	Service string `json:"service"`
	Version string `json:"version"`
	Status  string `json:"status"`
	Uptime  string `json:"uptime"`
}

var startedAt = time.Now()

func handleHealth(w http.ResponseWriter, _ *http.Request) {
	resp := healthResp{
		Service: appName,
		Version: appVersion,
		Status:  "ok",
		Uptime:  time.Since(startedAt).Round(time.Second).String(),
	}
	writeJSON(w, http.StatusOK, resp)
}

func handleVersion(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, map[string]string{
		"service": appName,
		"version": appVersion,
	})
}

// withCORS is a permissive CORS middleware. It is purposely loose because
// the agent's HTTP surface is read-only observability: every endpoint is
// a GET that returns counters or recent sessions. There is nothing that
// CSRF could be used to abuse.
//
// In production deployments the dashboard is served by the agent itself
// at /ui/, so the browser is same-origin and these headers are no-ops.
// They matter only for the `npm run dev` workflow where the SPA runs at
// :5173 and talks to the agent at :7080.
func withCORS(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h := w.Header()
		h.Set("Access-Control-Allow-Origin", "*")
		h.Set("Access-Control-Allow-Methods", "GET, POST, OPTIONS")
		h.Set("Access-Control-Allow-Headers", "Content-Type, Accept")
		if r.Method == http.MethodOptions {
			w.WriteHeader(http.StatusNoContent)
			return
		}
		next.ServeHTTP(w, r)
	})
}

func writeJSON(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(v)
}

// enumerateLocalIPs returns every IPv4/IPv6 address assigned to the
// host's network interfaces. Used to determine session direction
// (inbound/outbound/internal). Errors during enumeration are logged
// and the function returns the IPs collected so far.
func enumerateLocalIPs() []string {
	ifaces, err := net.Interfaces()
	if err != nil {
		slog.Warn("enumerateLocalIPs failed", "err", err)
		return nil
	}
	var out []string
	for _, ifi := range ifaces {
		if ifi.Flags&net.FlagUp == 0 || ifi.Flags&net.FlagLoopback != 0 {
			continue // skip down or loopback
		}
		addrs, err := ifi.Addrs()
		if err != nil {
			continue
		}
		for _, a := range addrs {
			switch v := a.(type) {
			case *net.IPNet:
				ip := v.IP
				if ip.IsLoopback() || ip.IsMulticast() || ip.IsLinkLocalUnicast() {
					continue
				}
				out = append(out, ip.String())
			}
		}
	}
	return out
}
