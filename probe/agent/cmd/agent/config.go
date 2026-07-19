package main

// config.go — single source of truth for every agent hyperparameter.
//
// The agent reads configs/agent.yaml at startup (path via --config). Every
// tunable lives here: in-memory ring sizes, ClickHouse batch/queue knobs,
// row-count retention caps, IPC poll intervals, alert TTL, etc.
//
// Precedence: explicit CLI flag > agent.yaml value > built-in default.
// Flag overrides are applied in main() via flag.Visit so that only flags
// the user actually passed win over the file.

import (
	"fmt"
	"net/url"
	"os"
	"strings"
	"time"

	yaml "go.yaml.in/yaml/v3"
)

// AgentConfig mirrors configs/agent.yaml. Unknown YAML keys are ignored so
// the file can keep forward-looking sections (manager/ml/...) the agent
// doesn't consume yet.
type AgentConfig struct {
	Agent struct {
		Listen   string `yaml:"listen"`
		TenantID string `yaml:"tenant_id"`
		ProbeID  string `yaml:"probe_id"`
		LogLevel string `yaml:"log_level"`
		// Iface is the capture network interface; used to classify the
		// link MEDIA (ethernet/wifi/cellular/...). Empty = media unknown.
		Iface string `yaml:"iface"`
	} `yaml:"agent"`

	// LocalCIDRs defines local/internal network ranges for bandwidth
	// direction classification. Packets from local→external = upstream,
	// external→local = downstream. Parsed from network.local_cidrs.
	LocalCIDRs []string `yaml:"-"` // populated by loadUnifiedConfig

	IPC struct {
		ShmDir          string `yaml:"shm_dir"`
		PollIdleUs      int    `yaml:"poll_idle_us"`
		RescanIntervalS int    `yaml:"rescan_interval_s"`
	} `yaml:"ipc"`

	// ParseLevel controls L7 protocol parsing depth on the hot path:
	//   0 = none (rely solely on nDPI FlowSnapshot for all data)
	//   1 = DNS + TLS/JA3 only (security-essential parsing)
	//   2 = full (DNS + HTTP + TLS + QUIC) — default
	ParseLevel int `yaml:"parse_level"`

	// PCAP is the full-traffic storage read side. The capture sidecar
	// writes rotating PCAP segments here (see capture.toml [storage]); the
	// agent reads them to report stats and serve per-IP extraction/download.
	PCAP struct {
		Dir           string `yaml:"dir"`            // segment directory (shared with capture storage.dir)
		MaxExtractMB  int    `yaml:"max_extract_mb"` // cap on a single /pcap/extract download
		RetentionDays int    `yaml:"retention_days"` // auto-delete segments older than N days (0=disabled, default 3)
	} `yaml:"pcap"`

	// Peers lists other probe agents in the same tenant for multi-machine
	// PCAP extraction. When a session spans segments stored on multiple
	// probes, the coordinating probe fans out extraction requests to peers.
	// Each peer entry is a probe_id → endpoint mapping.
	Peers []PeerConfig `yaml:"peers"`

	// Flowfeat drives the lzprobe-based flow-feature extractor (probe/flowfeat/):
	// a timer-driven worker that full-batch processes sealed PCAP segments and
	// ingests per-connection feature vectors into the flow_features table.
	// All extractor hyperparameters are configurable here.
	Flowfeat struct {
		Enabled         bool   `yaml:"enabled"`               // off by default (needs the built binary + ClickHouse)
		BinPath         string `yaml:"bin_path"`              // path to the netsentry-flowfeat binary; empty disables
		IntervalSeconds int    `yaml:"interval_seconds"`      // full-batch cadence
		WorkDir         string `yaml:"work_dir"`              // scratch dir for per-segment conn.log + processed-state file
		MaxSegsPerTick  int    `yaml:"max_segments_per_tick"` // 0 = process every new sealed segment each tick
		// ── extractor hyperparameters (passed to the binary) ──────────────
		UDPTimeoutS  int `yaml:"udp_timeout_s"`  // UDP flow idle timeout
		ConnTimeoutS int `yaml:"conn_timeout_s"` // TCP/other connection cleanup timeout
		FFTTopN      int `yaml:"fft_top_n"`      // number of top IAT FFT frequency features
	} `yaml:"flowfeat"`

	// FlowfeatOnline enables real-time per-packet flow feature extraction
	// without PCAP dependency. Features are computed using Welford (stats),
	// t-digest (quantiles), and FFT (frequency), then emitted to ClickHouse
	// when flows close (FIN/RST) or idle-timeout.
	FlowfeatOnline struct {
		Enabled        bool `yaml:"enabled"`             // enable online extraction (default false)
		FFTTopN        int  `yaml:"fft_top_n"`           // top-N FFT frequency features (default 10)
		MaxIATSamples  int  `yaml:"max_iat_samples"`     // max IAT samples per direction per flow (default 10000)
		MaxFlows       int  `yaml:"max_flows"`           // max concurrent tracked flows (default 500000)
		IdleTimeoutS   int  `yaml:"idle_timeout_s"`      // flush flows after idle seconds (default 120)
		SweepIntervalS int  `yaml:"sweep_interval_s"`    // background sweep cadence (default 30)
		TDigestComp    int  `yaml:"tdigest_compression"` // t-digest compression factor (default 100)
	} `yaml:"flowfeat_online"`

	// ML controls the inference client that sends flow feature vectors to
	// the netsentry-ml service (Python FastAPI + ONNX Runtime).
	ML struct {
		Enabled        bool   `yaml:"enabled"`
		Endpoint       string `yaml:"endpoint"`         // e.g. "http://127.0.0.1:8500"
		BatchSize      int    `yaml:"batch_size"`       // max features per inference request
		FlushIntervalS int    `yaml:"flush_interval_s"` // periodic flush interval
		TimeoutS       int    `yaml:"timeout_s"`        // per-request timeout
	} `yaml:"ml"`

	// Cache holds the in-memory ring capacities (number of entries kept
	// for the live "since boot" views). Rounded up to a power of two.
	Cache struct {
		DNS      int `yaml:"dns"`
		HTTP     int `yaml:"http"`
		TLS      int `yaml:"tls"`
		Alerts   int `yaml:"alerts"`
		Flows    int `yaml:"flows"`
		L2Events int `yaml:"l2_events"`
		DNSTx    int `yaml:"dns_tx"`
		HTTPTx   int `yaml:"http_tx"`
	} `yaml:"cache"`

	Alert struct {
		TTLSeconds  int    `yaml:"ttl_seconds"`
		MinSeverity string `yaml:"min_severity"` // info|warning|critical — alerts below this level are not persisted to ClickHouse (still pushed to in-memory ring for dashboard)
	} `yaml:"alert"`

	FlowFilter struct {
		Enabled       bool  `yaml:"enabled"`
		TCPMinPackets int   `yaml:"tcp_min_packets"`
		TCPMinBytes   int   `yaml:"tcp_min_bytes"`
		IgnorePorts   []int `yaml:"ignore_ports"`
	} `yaml:"flow_filter"`

	// DeepShield controls the uplink to the DeepShield Server.
	// When Enabled is true, the agent registers with the server, sends
	// periodic heartbeats, and uploads data according to upload_policy.
	// Chat hyperparameters (previously in the llm section) are under Chat.
	DeepShield struct {
		Enabled            bool              `yaml:"enabled"`
		Server             string            `yaml:"server"`
		Port               int               `yaml:"port"`
		APIKey             string            `yaml:"api_key"`
		OrgID              uint16            `yaml:"org_id"`
		BatchRows          int               `yaml:"batch_rows"`
		FlushIntervalS     int               `yaml:"flush_interval_s"`
		HeartbeatIntervalS int               `yaml:"heartbeat_interval_s"`
		Gzip               bool              `yaml:"gzip"`
		UploadPolicy       map[string]string `yaml:"upload_policy"`
		SummaryWindowS     int               `yaml:"summary_window_s"`
		Pull               struct {
			Enabled      bool   `yaml:"enabled"`
			MaxTimeRange string `yaml:"max_time_range"`
			MaxRows      int    `yaml:"max_rows"`
		} `yaml:"pull"`
		Chat struct {
			MaxRounds       int `yaml:"max_rounds"`
			MaxOutputChars  int `yaml:"max_output_chars"`
			CodeTimeoutS    int `yaml:"code_timeout_s"`
			SQLTimeoutS     int `yaml:"sql_timeout_s"`
			ToolTimeoutS    int `yaml:"tool_timeout_s"`
			QueryTimeoutS   int `yaml:"query_timeout_s"`
			MaxSQLRows      int `yaml:"max_sql_rows"`
			StreamChunkSize int `yaml:"stream_chunk_size"`
		} `yaml:"chat"`
	} `yaml:"deepshield"`

	// Zeek drives offline PCAP analysis via the Zeek engine.
	Zeek struct {
		Enabled    bool   `yaml:"enabled"`
		BinPath    string `yaml:"bin_path"`
		ScriptsDir string `yaml:"scripts_dir"`
	} `yaml:"zeek"`

	// Suricata drives IDS signature detection.
	// Two modes:
	//   "af_packet" (default) — Suricata runs live with its own AF_PACKET socket.
	//   "pcap"                — Suricata processes sealed PCAP segments offline
	//                           (required when capture_mode is af_xdp).
	Suricata struct {
		Enabled         bool   `yaml:"enabled"`
		BinPath         string `yaml:"bin_path"`
		ConfigDir       string `yaml:"config_dir"`
		Mode            string `yaml:"mode"` // "af_packet", "pcap", or "tap"
		Iface           string `yaml:"iface"`
		ClusterID       int    `yaml:"cluster_id"`
		RuleUpdateHours int    `yaml:"rule_update_hours"`
		HomeNet         string `yaml:"home_net"`
		MaxRestarts     int    `yaml:"max_restarts"`
		RuleIDOffset    uint64 `yaml:"rule_id_offset"`
		IntervalSeconds int    `yaml:"interval_seconds"` // pcap mode poll interval (default 15)
		TapDevice       string `yaml:"tap_device"`       // TAP device name for mode=tap (default: nstap0)
	} `yaml:"suricata"`

	// LLM is deprecated — chat hyperparameters moved to DeepShield.Chat.
	// Kept for backward-compat: if present, values are merged into DeepShield.Chat.
	LLM struct {
		Endpoint   string `yaml:"endpoint"`
		Model      string `yaml:"model"`
		APIKey     string `yaml:"api_key"`
		AuthMode   string `yaml:"auth_mode"`
		UplinkMode bool   `yaml:"uplink_mode"`

		MaxRounds       int `yaml:"max_rounds"`
		MaxOutputChars  int `yaml:"max_output_chars"`
		CodeTimeoutS    int `yaml:"code_timeout_s"`
		SQLTimeoutS     int `yaml:"sql_timeout_s"`
		ToolTimeoutS    int `yaml:"tool_timeout_s"`
		QueryTimeoutS   int `yaml:"query_timeout_s"`
		MaxSQLRows      int `yaml:"max_sql_rows"`
		StreamChunkSize int `yaml:"stream_chunk_size"`
	} `yaml:"llm"`

	Store struct {
		L2Frames   bool `yaml:"l2_frames"`
		ClickHouse struct {
			Endpoint        string `yaml:"endpoint"`
			Database        string `yaml:"database"`
			Username        string `yaml:"username"`
			Password        string `yaml:"password"`
			QueueCap        int    `yaml:"queue_cap"`
			QueueCapHigh    int    `yaml:"queue_cap_high"`
			QueueCapNormal  int    `yaml:"queue_cap_normal"`
			QueueCapLow     int    `yaml:"queue_cap_low"`
			BatchRows       int    `yaml:"batch_rows"`
			FlushIntervalMs int    `yaml:"flush_interval_ms"`
			DialTimeoutS    int    `yaml:"dial_timeout_s"`
			BackpressureMs  int    `yaml:"backpressure_ms"`
			FlushConns      int    `yaml:"flush_conns"`
		} `yaml:"clickhouse"`
		// Retention enforces a per-table maximum row count (newest rows
		// kept, oldest pruned). 0 / missing = unlimited for that table.
		Retention struct {
			Enabled         bool           `yaml:"enabled"`
			IntervalSeconds int            `yaml:"interval_seconds"`
			MaxRows         map[string]int `yaml:"max_rows"`
		} `yaml:"retention"`
	} `yaml:"store"`

	// ResultsSync periodically ingests results files (IOC hits, Suricata events)
	// into ClickHouse and cleans up old files beyond retention.
	ResultsSync struct {
		Enabled         bool `yaml:"enabled"`
		IntervalSeconds int  `yaml:"interval_seconds"` // sync interval (default 60)
		RetentionDays   int  `yaml:"retention_days"`   // keep files for N days (default 5)
	} `yaml:"results_sync"`

	// NetVisor integrates the NetVisor controller dashboard.
	NetVisor struct {
		ControllerURL string `yaml:"controller_url"` // e.g. "http://127.0.0.1:9091"
	} `yaml:"netvisor"`

	// Analysis is the security analysis engine: periodic anomaly detection,
	// domain risk scoring, beaconing detection, attack chain correlation,
	// and daily security posture reports. Results are batch-persisted to
	// dedicated ClickHouse tables (security_events, domain_risk_scores,
	// incident_chains, security_daily_stats).
	Analysis struct {
		Enabled    bool `yaml:"enabled"`
		DNSAnomaly struct {
			Enabled              bool    `yaml:"enabled"`
			IntervalSeconds      int     `yaml:"interval_seconds"`
			DGAThreshold         float64 `yaml:"dga_threshold"`
			DGAClusterMin        int     `yaml:"dga_cluster_min"`
			NXDomainRatioThresh  float64 `yaml:"nxdomain_ratio_threshold"`
			NXDomainMinQueries   int     `yaml:"nxdomain_min_queries"`
			TunnelQueryThreshold int     `yaml:"tunnel_query_threshold"`
			TunnelAvgLenThresh   float64 `yaml:"tunnel_avg_len_threshold"`
			MaxResults           int     `yaml:"max_results"`
			CriticalThreshold    float64 `yaml:"critical_threshold"`
		} `yaml:"dns_anomaly"`
		Beaconing struct {
			Enabled           bool    `yaml:"enabled"`
			IntervalSeconds   int     `yaml:"interval_seconds"`
			MinConnections    int     `yaml:"min_connections"`
			MaxStddevSeconds  float64 `yaml:"max_stddev_seconds"`
			MaxJitter         float64 `yaml:"max_jitter"`
			MaxResults        int     `yaml:"max_results"`
			MinGapSeconds     float64 `yaml:"min_gap_seconds"`
			MaxGapSeconds     float64 `yaml:"max_gap_seconds"`
			EmitThreshold     float64 `yaml:"emit_threshold"`
			CriticalThreshold float64 `yaml:"critical_threshold"`
		} `yaml:"beaconing"`
		DomainRisk struct {
			Enabled          bool    `yaml:"enabled"`
			IntervalSeconds  int     `yaml:"interval_seconds"`
			TopN             int     `yaml:"top_n"`
			MinRiskThreshold float64 `yaml:"min_risk_threshold"`
			WeightDGA        float64 `yaml:"weight_dga"`
			WeightIOC        float64 `yaml:"weight_ioc"`
			WeightClient     float64 `yaml:"weight_client"`
			WeightNXDomain   float64 `yaml:"weight_nxdomain"`
			WeightFrequency  float64 `yaml:"weight_frequency"`
			WeightLength     float64 `yaml:"weight_length"`
			FrequencyDivisor float64 `yaml:"frequency_divisor"`
		} `yaml:"domain_risk"`
		Correlator struct {
			Enabled           bool    `yaml:"enabled"`
			LookbackSeconds   int     `yaml:"lookback_seconds"`
			MinStages         int     `yaml:"min_stages"`
			MaxAlerts         int     `yaml:"max_alerts"`
			MaxIOCHits        int     `yaml:"max_ioc_hits"`
			CriticalThreshold float64 `yaml:"critical_threshold"`
			HighThreshold     float64 `yaml:"high_threshold"`
		} `yaml:"correlator"`
		DailyReport struct {
			Enabled        bool    `yaml:"enabled"`
			Hour           int     `yaml:"hour"`
			OutputDir      string  `yaml:"output_dir"`
			TopN           int     `yaml:"top_n"`
			WeightCritical float32 `yaml:"weight_critical"`
			WeightWarning  float32 `yaml:"weight_warning"`
			WeightIOC      float32 `yaml:"weight_ioc"`
			WeightSuricata float32 `yaml:"weight_suricata"`
			MaxRiskScore   float32 `yaml:"max_risk_score"`
		} `yaml:"daily_report"`
	} `yaml:"analysis"`
}

// DeepShieldServerURL constructs the full HTTP URL from Server + Port.
// Supports IP addresses and DNS hostnames.
func (c *AgentConfig) DeepShieldServerURL() string {
	if c.DeepShield.Server == "" {
		return ""
	}
	port := c.DeepShield.Port
	if port <= 0 {
		port = 30034
	}
	return fmt.Sprintf("http://%s:%d", c.DeepShield.Server, port)
}

// PeerConfig identifies a remote probe agent endpoint for multi-machine
// PCAP extraction fan-out.
type PeerConfig struct {
	ProbeID  string `yaml:"probe_id"` // matches pcap_segments.probe_id
	Endpoint string `yaml:"endpoint"` // e.g. "http://10.0.1.2:7080"
	// Token is an optional bearer token for peer authentication.
	Token string `yaml:"token,omitempty"`
}

// DefaultAgentConfig returns the built-in defaults used when agent.yaml is
// missing a value (or the file itself is absent).
func DefaultAgentConfig() AgentConfig {
	var c AgentConfig
	c.Agent.Listen = ":7080"
	c.Agent.TenantID = "default"
	c.Agent.ProbeID = "" // resolved to probe-<hostname> at use site
	c.Agent.LogLevel = "info"

	c.IPC.ShmDir = "/dev/shm/netsentry"
	c.IPC.PollIdleUs = 100
	c.IPC.RescanIntervalS = 5

	c.PCAP.Dir = "/var/lib/netsentry/pcap"
	c.PCAP.MaxExtractMB = 200
	c.PCAP.RetentionDays = 3

	c.Flowfeat.Enabled = false
	c.Flowfeat.BinPath = ""
	c.Flowfeat.IntervalSeconds = 300
	c.Flowfeat.WorkDir = "/var/lib/netsentry/flowfeat"
	c.Flowfeat.MaxSegsPerTick = 0
	c.Flowfeat.UDPTimeoutS = 30
	c.Flowfeat.ConnTimeoutS = 3600
	c.Flowfeat.FFTTopN = 10

	c.Suricata.Enabled = false
	c.Suricata.BinPath = "/opt/suricata/bin/suricata"
	c.Suricata.ConfigDir = "/var/lib/netsentry/suricata"
	c.Suricata.ClusterID = 99
	c.Suricata.RuleUpdateHours = 24
	c.Suricata.MaxRestarts = 5
	c.Suricata.RuleIDOffset = 10_000_000

	c.ML.Enabled = false
	c.ML.Endpoint = ""
	c.ML.BatchSize = 64
	c.ML.FlushIntervalS = 30
	c.ML.TimeoutS = 5

	c.Cache.DNS = 2048
	c.Cache.HTTP = 2048
	c.Cache.TLS = 2048
	c.Cache.Alerts = 1024
	c.Cache.Flows = 4096
	c.Cache.L2Events = 512
	c.Cache.DNSTx = 2048
	c.Cache.HTTPTx = 2048

	c.Alert.TTLSeconds = 60
	c.Alert.MinSeverity = "warning"

	c.FlowFilter.Enabled = true
	c.FlowFilter.TCPMinPackets = 3
	c.FlowFilter.TCPMinBytes = 0

	c.LLM.AuthMode = "bearer"
	c.LLM.MaxRounds = 8
	c.LLM.MaxOutputChars = 16384
	c.LLM.CodeTimeoutS = 30
	c.LLM.SQLTimeoutS = 10
	c.LLM.ToolTimeoutS = 60
	c.LLM.QueryTimeoutS = 15
	c.LLM.MaxSQLRows = 200
	c.LLM.StreamChunkSize = 80

	c.DeepShield.Enabled = false
	c.DeepShield.Server = ""
	c.DeepShield.Port = 30034
	c.DeepShield.APIKey = ""
	c.DeepShield.OrgID = 1
	c.DeepShield.BatchRows = 500
	c.DeepShield.FlushIntervalS = 5
	c.DeepShield.HeartbeatIntervalS = 30
	c.DeepShield.Gzip = true

	c.Store.L2Frames = true
	c.Store.ClickHouse.Endpoint = "tcp://127.0.0.1:9000"
	c.Store.ClickHouse.Database = "netsentry"
	c.Store.ClickHouse.Username = "default"
	c.Store.ClickHouse.Password = ""
	c.Store.ClickHouse.QueueCap = 4096
	c.Store.ClickHouse.QueueCapHigh = 65536
	c.Store.ClickHouse.QueueCapNormal = 16384
	c.Store.ClickHouse.QueueCapLow = 4096
	c.Store.ClickHouse.BatchRows = 5000
	c.Store.ClickHouse.FlushIntervalMs = 1000
	c.Store.ClickHouse.DialTimeoutS = 5
	c.Store.ClickHouse.BackpressureMs = 100
	c.Store.ClickHouse.FlushConns = 3

	c.Store.Retention.Enabled = true
	c.Store.Retention.IntervalSeconds = 300
	c.Store.Retention.MaxRows = map[string]int{
		"session_flows":     5_000_000,
		"l2_frames":         2_000_000,
		"tls_sessions":      1_000_000,
		"dns_transactions":  2_000_000,
		"http_transactions": 2_000_000,
		"alert_logs":        1_000_000,
	}

	c.ResultsSync.Enabled = true
	c.ResultsSync.IntervalSeconds = 60
	c.ResultsSync.RetentionDays = 5

	return c
}

// loadAgentConfig reads `path` and overlays it on the defaults. A missing
// file is not an error — defaults are used and a notice is logged by the
// caller. Zero-valued fields in the YAML fall back to defaults via merge.
// Supports both the legacy agent.yaml format and the unified config/config.yaml.
func loadAgentConfig(path string) (AgentConfig, error) {
	cfg := DefaultAgentConfig()
	data, err := os.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			return cfg, os.ErrNotExist
		}
		return cfg, err
	}

	// Detect unified config format (has top-level "global:" key)
	var detect struct {
		Global struct {
			TenantID string `yaml:"tenant_id"`
			LogLevel string `yaml:"log_level"`
		} `yaml:"global"`
		Network struct {
			AgentListen string `yaml:"agent_listen"`
			Iface       string `yaml:"iface"`
		} `yaml:"network"`
	}
	if err := yaml.Unmarshal(data, &detect); err == nil && detect.Network.AgentListen != "" {
		return loadUnifiedConfig(data, cfg)
	}

	// Legacy agent.yaml format
	var file AgentConfig
	if err := yaml.Unmarshal(data, &file); err != nil {
		return cfg, fmt.Errorf("parse %s: %w", path, err)
	}
	mergeAgentConfig(&cfg, &file)

	// Booleans need an absent-vs-explicit-false distinction that the merged
	// scalar struct can't express; decode them through a pointer overlay.
	var b struct {
		Store struct {
			L2Frames  *bool `yaml:"l2_frames"`
			Retention struct {
				Enabled *bool `yaml:"enabled"`
			} `yaml:"retention"`
		} `yaml:"store"`
		Flowfeat struct {
			Enabled *bool `yaml:"enabled"`
		} `yaml:"flowfeat"`
		Suricata struct {
			Enabled *bool `yaml:"enabled"`
		} `yaml:"suricata"`
		DeepShield struct {
			Enabled *bool `yaml:"enabled"`
			Gzip    *bool `yaml:"gzip"`
		} `yaml:"deepshield"`
	}
	if err := yaml.Unmarshal(data, &b); err == nil {
		if b.Store.L2Frames != nil {
			cfg.Store.L2Frames = *b.Store.L2Frames
		}
		if b.Store.Retention.Enabled != nil {
			cfg.Store.Retention.Enabled = *b.Store.Retention.Enabled
		}
		if b.Flowfeat.Enabled != nil {
			cfg.Flowfeat.Enabled = *b.Flowfeat.Enabled
		}
		if b.Suricata.Enabled != nil {
			cfg.Suricata.Enabled = *b.Suricata.Enabled
		}
		if b.DeepShield.Enabled != nil {
			cfg.DeepShield.Enabled = *b.DeepShield.Enabled
		}
		if b.DeepShield.Gzip != nil {
			cfg.DeepShield.Gzip = *b.DeepShield.Gzip
		}
	}
	return cfg, nil
}

// mergeAgentConfig overlays non-zero values from `f` onto `c` (the defaults).
func mergeAgentConfig(c, f *AgentConfig) {
	str := func(dst *string, v string) {
		if strings.TrimSpace(v) != "" {
			*dst = v
		}
	}
	pos := func(dst *int, v int) {
		if v > 0 {
			*dst = v
		}
	}

	str(&c.Agent.Listen, f.Agent.Listen)
	str(&c.Agent.TenantID, f.Agent.TenantID)
	str(&c.Agent.ProbeID, f.Agent.ProbeID)
	str(&c.Agent.LogLevel, f.Agent.LogLevel)
	str(&c.Agent.Iface, f.Agent.Iface)

	str(&c.IPC.ShmDir, f.IPC.ShmDir)
	pos(&c.IPC.PollIdleUs, f.IPC.PollIdleUs)
	pos(&c.IPC.RescanIntervalS, f.IPC.RescanIntervalS)

	str(&c.PCAP.Dir, f.PCAP.Dir)
	pos(&c.PCAP.MaxExtractMB, f.PCAP.MaxExtractMB)
	if f.PCAP.RetentionDays > 0 {
		c.PCAP.RetentionDays = f.PCAP.RetentionDays
	}

	// Flowfeat.Enabled (bool) handled via pointer overlay in loadAgentConfig.
	str(&c.Flowfeat.BinPath, f.Flowfeat.BinPath)
	pos(&c.Flowfeat.IntervalSeconds, f.Flowfeat.IntervalSeconds)
	str(&c.Flowfeat.WorkDir, f.Flowfeat.WorkDir)
	pos(&c.Flowfeat.MaxSegsPerTick, f.Flowfeat.MaxSegsPerTick)
	pos(&c.Flowfeat.UDPTimeoutS, f.Flowfeat.UDPTimeoutS)
	pos(&c.Flowfeat.ConnTimeoutS, f.Flowfeat.ConnTimeoutS)
	pos(&c.Flowfeat.FFTTopN, f.Flowfeat.FFTTopN)

	// Suricata.Enabled (bool) handled via pointer overlay in loadAgentConfig.
	str(&c.Suricata.BinPath, f.Suricata.BinPath)
	str(&c.Suricata.ConfigDir, f.Suricata.ConfigDir)
	str(&c.Suricata.Iface, f.Suricata.Iface)
	pos(&c.Suricata.ClusterID, f.Suricata.ClusterID)
	pos(&c.Suricata.RuleUpdateHours, f.Suricata.RuleUpdateHours)
	str(&c.Suricata.HomeNet, f.Suricata.HomeNet)
	pos(&c.Suricata.MaxRestarts, f.Suricata.MaxRestarts)
	if f.Suricata.RuleIDOffset > 0 {
		c.Suricata.RuleIDOffset = f.Suricata.RuleIDOffset
	}

	pos(&c.Cache.DNS, f.Cache.DNS)
	pos(&c.Cache.HTTP, f.Cache.HTTP)
	pos(&c.Cache.TLS, f.Cache.TLS)
	pos(&c.Cache.Alerts, f.Cache.Alerts)
	pos(&c.Cache.Flows, f.Cache.Flows)
	pos(&c.Cache.L2Events, f.Cache.L2Events)
	pos(&c.Cache.DNSTx, f.Cache.DNSTx)
	pos(&c.Cache.HTTPTx, f.Cache.HTTPTx)

	pos(&c.Alert.TTLSeconds, f.Alert.TTLSeconds)
	if f.Alert.MinSeverity != "" {
		c.Alert.MinSeverity = f.Alert.MinSeverity
	}

	// store.l2_frames and store.retention.enabled (bools) are handled
	// separately via a pointer overlay in loadAgentConfig.

	// DeepShield uplink
	if f.DeepShield.Server != "" {
		c.DeepShield.Server = f.DeepShield.Server
	}
	if f.DeepShield.Port > 0 {
		c.DeepShield.Port = f.DeepShield.Port
	}
	if f.DeepShield.APIKey != "" {
		c.DeepShield.APIKey = f.DeepShield.APIKey
	}
	if f.DeepShield.OrgID > 0 {
		c.DeepShield.OrgID = f.DeepShield.OrgID
	}
	if f.DeepShield.BatchRows > 0 {
		c.DeepShield.BatchRows = f.DeepShield.BatchRows
	}
	if f.DeepShield.FlushIntervalS > 0 {
		c.DeepShield.FlushIntervalS = f.DeepShield.FlushIntervalS
	}
	if f.DeepShield.HeartbeatIntervalS > 0 {
		c.DeepShield.HeartbeatIntervalS = f.DeepShield.HeartbeatIntervalS
	}

	str(&c.Store.ClickHouse.Endpoint, f.Store.ClickHouse.Endpoint)
	str(&c.Store.ClickHouse.Database, f.Store.ClickHouse.Database)
	str(&c.Store.ClickHouse.Username, f.Store.ClickHouse.Username)
	if f.Store.ClickHouse.Password != "" {
		c.Store.ClickHouse.Password = f.Store.ClickHouse.Password
	}
	pos(&c.Store.ClickHouse.QueueCap, f.Store.ClickHouse.QueueCap)
	pos(&c.Store.ClickHouse.QueueCapHigh, f.Store.ClickHouse.QueueCapHigh)
	pos(&c.Store.ClickHouse.QueueCapNormal, f.Store.ClickHouse.QueueCapNormal)
	pos(&c.Store.ClickHouse.QueueCapLow, f.Store.ClickHouse.QueueCapLow)
	pos(&c.Store.ClickHouse.BatchRows, f.Store.ClickHouse.BatchRows)
	pos(&c.Store.ClickHouse.FlushIntervalMs, f.Store.ClickHouse.FlushIntervalMs)
	pos(&c.Store.ClickHouse.DialTimeoutS, f.Store.ClickHouse.DialTimeoutS)
	pos(&c.Store.ClickHouse.BackpressureMs, f.Store.ClickHouse.BackpressureMs)
	pos(&c.Store.ClickHouse.FlushConns, f.Store.ClickHouse.FlushConns)

	// Retention.Enabled handled via pointer overlay in loadAgentConfig.
	pos(&c.Store.Retention.IntervalSeconds, f.Store.Retention.IntervalSeconds)
	if len(f.Store.Retention.MaxRows) > 0 {
		c.Store.Retention.MaxRows = f.Store.Retention.MaxRows
	}

	// LLM (deprecated → merge into DeepShield.Chat)
	str(&c.LLM.Endpoint, f.LLM.Endpoint)
	str(&c.LLM.Model, f.LLM.Model)
	str(&c.LLM.APIKey, f.LLM.APIKey)
	if f.LLM.UplinkMode {
		c.LLM.UplinkMode = true
	}

	// Migrate legacy llm chat params → deepshield.chat (llm wins if both set)
	migrate := func(dst *int, llmVal, dsVal int) {
		if llmVal > 0 {
			*dst = llmVal
		} else if dsVal > 0 {
			*dst = dsVal
		}
	}
	migrate(&c.DeepShield.Chat.MaxRounds, c.LLM.MaxRounds, f.DeepShield.Chat.MaxRounds)
	migrate(&c.DeepShield.Chat.MaxOutputChars, c.LLM.MaxOutputChars, f.DeepShield.Chat.MaxOutputChars)
	migrate(&c.DeepShield.Chat.CodeTimeoutS, c.LLM.CodeTimeoutS, f.DeepShield.Chat.CodeTimeoutS)
	migrate(&c.DeepShield.Chat.SQLTimeoutS, c.LLM.SQLTimeoutS, f.DeepShield.Chat.SQLTimeoutS)
	migrate(&c.DeepShield.Chat.ToolTimeoutS, c.LLM.ToolTimeoutS, f.DeepShield.Chat.ToolTimeoutS)
	migrate(&c.DeepShield.Chat.QueryTimeoutS, c.LLM.QueryTimeoutS, f.DeepShield.Chat.QueryTimeoutS)
	migrate(&c.DeepShield.Chat.MaxSQLRows, c.LLM.MaxSQLRows, f.DeepShield.Chat.MaxSQLRows)
	migrate(&c.DeepShield.Chat.StreamChunkSize, c.LLM.StreamChunkSize, f.DeepShield.Chat.StreamChunkSize)
}

// dsn builds a clickhouse:// DSN from the store.clickhouse section. Returns
// "" when no endpoint is configured (→ persistence disabled).
func (c AgentConfig) dsn() string {
	ep := strings.TrimSpace(c.Store.ClickHouse.Endpoint)
	if ep == "" {
		return ""
	}
	// endpoint is "tcp://host:port" (or "host:port"); strip any scheme.
	hostport := ep
	if i := strings.Index(hostport, "://"); i >= 0 {
		hostport = hostport[i+3:]
	}
	user := c.Store.ClickHouse.Username
	if user == "" {
		user = "default"
	}
	db := c.Store.ClickHouse.Database
	if db == "" {
		db = "netsentry"
	}
	pass := url.QueryEscape(c.Store.ClickHouse.Password)
	return fmt.Sprintf("clickhouse://%s:%s@%s/%s", url.QueryEscape(user), pass, hostport, db)
}

func (c AgentConfig) flushInterval() time.Duration {
	return time.Duration(c.Store.ClickHouse.FlushIntervalMs) * time.Millisecond
}
func (c AgentConfig) dialTimeout() time.Duration {
	return time.Duration(c.Store.ClickHouse.DialTimeoutS) * time.Second
}
func (c AgentConfig) backpressureTimeout() time.Duration {
	return time.Duration(c.Store.ClickHouse.BackpressureMs) * time.Millisecond
}
func (c AgentConfig) pollIdle() time.Duration {
	return time.Duration(c.IPC.PollIdleUs) * time.Microsecond
}
func (c AgentConfig) rescanInterval() time.Duration {
	return time.Duration(c.IPC.RescanIntervalS) * time.Second
}
func (c AgentConfig) alertTTL() time.Duration {
	return time.Duration(c.Alert.TTLSeconds) * time.Second
}
func (c AgentConfig) retentionInterval() time.Duration {
	return time.Duration(c.Store.Retention.IntervalSeconds) * time.Second
}
func (c AgentConfig) flowfeatInterval() time.Duration {
	return time.Duration(c.Flowfeat.IntervalSeconds) * time.Second
}

// loadUnifiedConfig maps the unified config/config.yaml into the agent's AgentConfig.
func loadUnifiedConfig(data []byte, cfg AgentConfig) (AgentConfig, error) {
	var u struct {
		Global struct {
			TenantID string `yaml:"tenant_id"`
			ProbeID  string `yaml:"probe_id"`
			LogLevel string `yaml:"log_level"`
			LogDir   string `yaml:"log_dir"`
			DataDir  string `yaml:"data_dir"`
		} `yaml:"global"`
		Network struct {
			Iface       string   `yaml:"iface"`
			AgentListen string   `yaml:"agent_listen"`
			LocalCIDRs  []string `yaml:"local_cidrs"`
		} `yaml:"network"`
		IPC struct {
			ShmDir          string `yaml:"shm_dir"`
			PollIdleUs      int    `yaml:"poll_idle_us"`
			RescanIntervalS int    `yaml:"rescan_interval_s"`
		} `yaml:"ipc"`
		PCAP struct {
			Enabled       bool   `yaml:"enabled"`
			Dir           string `yaml:"dir"`
			MaxExtractMB  int    `yaml:"max_extract_mb"`
			RetentionDays int    `yaml:"retention_days"`
		} `yaml:"pcap"`
		ClickHouse struct {
			Endpoint        string `yaml:"endpoint"`
			Database        string `yaml:"database"`
			Username        string `yaml:"username"`
			Password        string `yaml:"password"`
			QueueCap        int    `yaml:"queue_cap"`
			QueueCapHigh    int    `yaml:"queue_cap_high"`
			QueueCapNormal  int    `yaml:"queue_cap_normal"`
			QueueCapLow     int    `yaml:"queue_cap_low"`
			BatchRows       int    `yaml:"batch_rows"`
			FlushIntervalMs int    `yaml:"flush_interval_ms"`
			DialTimeoutS    int    `yaml:"dial_timeout_s"`
			BackpressureMs  int    `yaml:"backpressure_ms"`
			FlushConns      int    `yaml:"flush_conns"`
			L2Frames        bool   `yaml:"l2_frames"`
			Retention       struct {
				Enabled         bool           `yaml:"enabled"`
				IntervalSeconds int            `yaml:"interval_seconds"`
				MaxRows         map[string]int `yaml:"max_rows"`
			} `yaml:"retention"`
		} `yaml:"clickhouse"`
		Agent struct {
			Cache struct {
				DNS      int `yaml:"dns"`
				HTTP     int `yaml:"http"`
				TLS      int `yaml:"tls"`
				Alerts   int `yaml:"alerts"`
				Flows    int `yaml:"flows"`
				L2Events int `yaml:"l2_events"`
				DNSTX    int `yaml:"dns_tx"`
				HTTPTX   int `yaml:"http_tx"`
			} `yaml:"cache"`
			AlertTTLSeconds  int    `yaml:"alert_ttl_seconds"`
			AlertMinSeverity string `yaml:"alert_min_severity"`
			FlowFilter       struct {
				Enabled       bool  `yaml:"enabled"`
				TCPMinPackets int   `yaml:"tcp_min_packets"`
				TCPMinBytes   int   `yaml:"tcp_min_bytes"`
				IgnorePorts   []int `yaml:"ignore_ports"`
			} `yaml:"flow_filter"`
		} `yaml:"agent"`
		FlowFeat struct {
			Enabled         bool   `yaml:"enabled"`
			BinPath         string `yaml:"bin_path"`
			IntervalSeconds int    `yaml:"interval_seconds"`
			WorkDir         string `yaml:"work_dir"`
			MaxSegsPerTick  int    `yaml:"max_segments_per_tick"`
			UDPTimeoutS     int    `yaml:"udp_timeout_s"`
			ConnTimeoutS    int    `yaml:"conn_timeout_s"`
			FFTTopN         int    `yaml:"fft_top_n"`
		} `yaml:"flowfeat"`
		Suricata struct {
			Enabled         bool   `yaml:"enabled"`
			BinPath         string `yaml:"bin_path"`
			ConfigDir       string `yaml:"config_dir"`
			Iface           string `yaml:"iface"`
			ClusterID       int    `yaml:"cluster_id"`
			RuleUpdateHours int    `yaml:"rule_update_hours"`
			HomeNet         string `yaml:"home_net"`
			MaxRestarts     int    `yaml:"max_restarts"`
			RuleIDOffset    uint64 `yaml:"rule_id_offset"`
		} `yaml:"suricata"`
		Dashboard struct {
			DistDir string `yaml:"dist_dir"`
		} `yaml:"dashboard"`
		DeepShield struct {
			Enabled            bool              `yaml:"enabled"`
			Server             string            `yaml:"server"`
			Port               int               `yaml:"port"`
			APIKey             string            `yaml:"api_key"`
			OrgID              uint16            `yaml:"org_id"`
			BatchRows          int               `yaml:"batch_rows"`
			FlushIntervalS     int               `yaml:"flush_interval_s"`
			HeartbeatIntervalS int               `yaml:"heartbeat_interval_s"`
			Gzip               bool              `yaml:"gzip"`
			UploadPolicy       map[string]string `yaml:"upload_policy"`
			SummaryWindowS     int               `yaml:"summary_window_s"`
			Pull               struct {
				Enabled      bool   `yaml:"enabled"`
				MaxTimeRange string `yaml:"max_time_range"`
				MaxRows      int    `yaml:"max_rows"`
			} `yaml:"pull"`
			Chat struct {
				MaxRounds       int `yaml:"max_rounds"`
				MaxOutputChars  int `yaml:"max_output_chars"`
				CodeTimeoutS    int `yaml:"code_timeout_s"`
				SQLTimeoutS     int `yaml:"sql_timeout_s"`
				ToolTimeoutS    int `yaml:"tool_timeout_s"`
				QueryTimeoutS   int `yaml:"query_timeout_s"`
				MaxSQLRows      int `yaml:"max_sql_rows"`
				StreamChunkSize int `yaml:"stream_chunk_size"`
			} `yaml:"chat"`
		} `yaml:"deepshield"`
		LLM struct {
			Endpoint   string `yaml:"endpoint"`
			Model      string `yaml:"model"`
			APIKey     string `yaml:"api_key"`
			UplinkMode bool   `yaml:"uplink_mode"`
		} `yaml:"llm"`
		ResultsSync struct {
			Enabled         bool `yaml:"enabled"`
			IntervalSeconds int  `yaml:"interval_seconds"`
			RetentionDays   int  `yaml:"retention_days"`
		} `yaml:"results_sync"`
		Analysis struct {
			Enabled    bool `yaml:"enabled"`
			DNSAnomaly struct {
				Enabled              bool    `yaml:"enabled"`
				IntervalSeconds      int     `yaml:"interval_seconds"`
				DGAThreshold         float64 `yaml:"dga_threshold"`
				DGAClusterMin        int     `yaml:"dga_cluster_min"`
				NXDomainRatioThresh  float64 `yaml:"nxdomain_ratio_threshold"`
				NXDomainMinQueries   int     `yaml:"nxdomain_min_queries"`
				TunnelQueryThreshold int     `yaml:"tunnel_query_threshold"`
				TunnelAvgLenThresh   float64 `yaml:"tunnel_avg_len_threshold"`
				MaxResults           int     `yaml:"max_results"`
				CriticalThreshold    float64 `yaml:"critical_threshold"`
			} `yaml:"dns_anomaly"`
			Beaconing struct {
				Enabled           bool    `yaml:"enabled"`
				IntervalSeconds   int     `yaml:"interval_seconds"`
				MinConnections    int     `yaml:"min_connections"`
				MaxStddevSeconds  float64 `yaml:"max_stddev_seconds"`
				MaxJitter         float64 `yaml:"max_jitter"`
				MaxResults        int     `yaml:"max_results"`
				MinGapSeconds     float64 `yaml:"min_gap_seconds"`
				MaxGapSeconds     float64 `yaml:"max_gap_seconds"`
				EmitThreshold     float64 `yaml:"emit_threshold"`
				CriticalThreshold float64 `yaml:"critical_threshold"`
			} `yaml:"beaconing"`
			DomainRisk struct {
				Enabled          bool    `yaml:"enabled"`
				IntervalSeconds  int     `yaml:"interval_seconds"`
				TopN             int     `yaml:"top_n"`
				MinRiskThreshold float64 `yaml:"min_risk_threshold"`
				WeightDGA        float64 `yaml:"weight_dga"`
				WeightIOC        float64 `yaml:"weight_ioc"`
				WeightClient     float64 `yaml:"weight_client"`
				WeightNXDomain   float64 `yaml:"weight_nxdomain"`
				WeightFrequency  float64 `yaml:"weight_frequency"`
				WeightLength     float64 `yaml:"weight_length"`
				FrequencyDivisor float64 `yaml:"frequency_divisor"`
			} `yaml:"domain_risk"`
			Correlator struct {
				Enabled           bool    `yaml:"enabled"`
				LookbackSeconds   int     `yaml:"lookback_seconds"`
				MinStages         int     `yaml:"min_stages"`
				MaxAlerts         int     `yaml:"max_alerts"`
				MaxIOCHits        int     `yaml:"max_ioc_hits"`
				CriticalThreshold float64 `yaml:"critical_threshold"`
				HighThreshold     float64 `yaml:"high_threshold"`
			} `yaml:"correlator"`
			DailyReport struct {
				Enabled        bool    `yaml:"enabled"`
				Hour           int     `yaml:"hour"`
				OutputDir      string  `yaml:"output_dir"`
				TopN           int     `yaml:"top_n"`
				WeightCritical float32 `yaml:"weight_critical"`
				WeightWarning  float32 `yaml:"weight_warning"`
				WeightIOC      float32 `yaml:"weight_ioc"`
				WeightSuricata float32 `yaml:"weight_suricata"`
				MaxRiskScore   float32 `yaml:"max_risk_score"`
			} `yaml:"daily_report"`
		} `yaml:"analysis"`
	}
	if err := yaml.Unmarshal(data, &u); err != nil {
		return cfg, fmt.Errorf("parse unified config: %w", err)
	}

	// Map to AgentConfig
	if u.Network.AgentListen != "" {
		cfg.Agent.Listen = u.Network.AgentListen
	}
	if u.Global.TenantID != "" {
		cfg.Agent.TenantID = u.Global.TenantID
	}
	if u.Global.ProbeID != "" {
		cfg.Agent.ProbeID = u.Global.ProbeID
	}
	if u.Global.LogLevel != "" {
		cfg.Agent.LogLevel = u.Global.LogLevel
	}
	if u.Network.Iface != "" {
		cfg.Agent.Iface = u.Network.Iface
	}
	if len(u.Network.LocalCIDRs) > 0 {
		cfg.LocalCIDRs = u.Network.LocalCIDRs
	}
	if u.IPC.ShmDir != "" {
		cfg.IPC.ShmDir = u.IPC.ShmDir
	}
	if u.IPC.PollIdleUs > 0 {
		cfg.IPC.PollIdleUs = u.IPC.PollIdleUs
	}
	if u.IPC.RescanIntervalS > 0 {
		cfg.IPC.RescanIntervalS = u.IPC.RescanIntervalS
	}
	if u.PCAP.Dir != "" {
		cfg.PCAP.Dir = u.PCAP.Dir
	}
	if u.PCAP.MaxExtractMB > 0 {
		cfg.PCAP.MaxExtractMB = u.PCAP.MaxExtractMB
	}
	if u.ClickHouse.Endpoint != "" {
		cfg.Store.ClickHouse.Endpoint = u.ClickHouse.Endpoint
	}
	if u.ClickHouse.Database != "" {
		cfg.Store.ClickHouse.Database = u.ClickHouse.Database
	}
	if u.ClickHouse.Username != "" {
		cfg.Store.ClickHouse.Username = u.ClickHouse.Username
	}
	cfg.Store.ClickHouse.Password = u.ClickHouse.Password
	if u.ClickHouse.QueueCap > 0 {
		cfg.Store.ClickHouse.QueueCap = u.ClickHouse.QueueCap
	}
	if u.ClickHouse.QueueCapHigh > 0 {
		cfg.Store.ClickHouse.QueueCapHigh = u.ClickHouse.QueueCapHigh
	}
	if u.ClickHouse.QueueCapNormal > 0 {
		cfg.Store.ClickHouse.QueueCapNormal = u.ClickHouse.QueueCapNormal
	}
	if u.ClickHouse.QueueCapLow > 0 {
		cfg.Store.ClickHouse.QueueCapLow = u.ClickHouse.QueueCapLow
	}
	if u.ClickHouse.BatchRows > 0 {
		cfg.Store.ClickHouse.BatchRows = u.ClickHouse.BatchRows
	}
	if u.ClickHouse.FlushIntervalMs > 0 {
		cfg.Store.ClickHouse.FlushIntervalMs = u.ClickHouse.FlushIntervalMs
	}
	if u.ClickHouse.DialTimeoutS > 0 {
		cfg.Store.ClickHouse.DialTimeoutS = u.ClickHouse.DialTimeoutS
	}
	if u.ClickHouse.BackpressureMs > 0 {
		cfg.Store.ClickHouse.BackpressureMs = u.ClickHouse.BackpressureMs
	}
	if u.ClickHouse.FlushConns > 0 {
		cfg.Store.ClickHouse.FlushConns = u.ClickHouse.FlushConns
	}
	cfg.Store.L2Frames = u.ClickHouse.L2Frames
	cfg.Store.Retention.Enabled = u.ClickHouse.Retention.Enabled
	if u.ClickHouse.Retention.IntervalSeconds > 0 {
		cfg.Store.Retention.IntervalSeconds = u.ClickHouse.Retention.IntervalSeconds
	}
	if len(u.ClickHouse.Retention.MaxRows) > 0 {
		cfg.Store.Retention.MaxRows = u.ClickHouse.Retention.MaxRows
	}
	// Cache
	if u.Agent.Cache.DNS > 0 {
		cfg.Cache.DNS = u.Agent.Cache.DNS
	}
	if u.Agent.Cache.HTTP > 0 {
		cfg.Cache.HTTP = u.Agent.Cache.HTTP
	}
	if u.Agent.Cache.TLS > 0 {
		cfg.Cache.TLS = u.Agent.Cache.TLS
	}
	if u.Agent.Cache.Alerts > 0 {
		cfg.Cache.Alerts = u.Agent.Cache.Alerts
	}
	if u.Agent.Cache.Flows > 0 {
		cfg.Cache.Flows = u.Agent.Cache.Flows
	}
	if u.Agent.Cache.L2Events > 0 {
		cfg.Cache.L2Events = u.Agent.Cache.L2Events
	}
	if u.Agent.Cache.DNSTX > 0 {
		cfg.Cache.DNSTx = u.Agent.Cache.DNSTX
	}
	if u.Agent.Cache.HTTPTX > 0 {
		cfg.Cache.HTTPTx = u.Agent.Cache.HTTPTX
	}
	if u.Agent.AlertTTLSeconds > 0 {
		cfg.Alert.TTLSeconds = u.Agent.AlertTTLSeconds
	}
	if u.Agent.AlertMinSeverity != "" {
		cfg.Alert.MinSeverity = u.Agent.AlertMinSeverity
	}
	// FlowFilter
	cfg.FlowFilter.Enabled = u.Agent.FlowFilter.Enabled
	if u.Agent.FlowFilter.TCPMinPackets > 0 {
		cfg.FlowFilter.TCPMinPackets = u.Agent.FlowFilter.TCPMinPackets
	}
	if u.Agent.FlowFilter.TCPMinBytes > 0 {
		cfg.FlowFilter.TCPMinBytes = u.Agent.FlowFilter.TCPMinBytes
	}
	if len(u.Agent.FlowFilter.IgnorePorts) > 0 {
		cfg.FlowFilter.IgnorePorts = u.Agent.FlowFilter.IgnorePorts
	}
	// Flowfeat
	cfg.Flowfeat.Enabled = u.FlowFeat.Enabled
	if u.FlowFeat.BinPath != "" {
		cfg.Flowfeat.BinPath = u.FlowFeat.BinPath
	}
	if u.FlowFeat.IntervalSeconds > 0 {
		cfg.Flowfeat.IntervalSeconds = u.FlowFeat.IntervalSeconds
	}
	if u.FlowFeat.WorkDir != "" {
		cfg.Flowfeat.WorkDir = u.FlowFeat.WorkDir
	}
	if u.FlowFeat.UDPTimeoutS > 0 {
		cfg.Flowfeat.UDPTimeoutS = u.FlowFeat.UDPTimeoutS
	}
	if u.FlowFeat.ConnTimeoutS > 0 {
		cfg.Flowfeat.ConnTimeoutS = u.FlowFeat.ConnTimeoutS
	}
	if u.FlowFeat.FFTTopN > 0 {
		cfg.Flowfeat.FFTTopN = u.FlowFeat.FFTTopN
	}
	// Suricata
	cfg.Suricata.Enabled = u.Suricata.Enabled
	if u.Suricata.BinPath != "" {
		cfg.Suricata.BinPath = u.Suricata.BinPath
	}
	if u.Suricata.ConfigDir != "" {
		cfg.Suricata.ConfigDir = u.Suricata.ConfigDir
	}
	if u.Suricata.Iface != "" {
		cfg.Suricata.Iface = u.Suricata.Iface
	}
	if u.Suricata.ClusterID > 0 {
		cfg.Suricata.ClusterID = u.Suricata.ClusterID
	}
	if u.Suricata.RuleUpdateHours > 0 {
		cfg.Suricata.RuleUpdateHours = u.Suricata.RuleUpdateHours
	}
	if u.Suricata.HomeNet != "" {
		cfg.Suricata.HomeNet = u.Suricata.HomeNet
	}
	if u.Suricata.MaxRestarts > 0 {
		cfg.Suricata.MaxRestarts = u.Suricata.MaxRestarts
	}
	if u.Suricata.RuleIDOffset > 0 {
		cfg.Suricata.RuleIDOffset = u.Suricata.RuleIDOffset
	}
	// If suricata.iface not set, inherit from network.iface
	if cfg.Suricata.Iface == "" {
		cfg.Suricata.Iface = cfg.Agent.Iface
	}
	// DeepShield uplink
	cfg.DeepShield.Enabled = u.DeepShield.Enabled
	if u.DeepShield.Server != "" {
		cfg.DeepShield.Server = u.DeepShield.Server
	}
	if u.DeepShield.Port > 0 {
		cfg.DeepShield.Port = u.DeepShield.Port
	}
	if u.DeepShield.APIKey != "" {
		cfg.DeepShield.APIKey = u.DeepShield.APIKey
	}
	if u.DeepShield.OrgID > 0 {
		cfg.DeepShield.OrgID = u.DeepShield.OrgID
	}
	if u.DeepShield.BatchRows > 0 {
		cfg.DeepShield.BatchRows = u.DeepShield.BatchRows
	}
	if u.DeepShield.FlushIntervalS > 0 {
		cfg.DeepShield.FlushIntervalS = u.DeepShield.FlushIntervalS
	}
	if u.DeepShield.HeartbeatIntervalS > 0 {
		cfg.DeepShield.HeartbeatIntervalS = u.DeepShield.HeartbeatIntervalS
	}
	cfg.DeepShield.Gzip = u.DeepShield.Gzip
	if len(u.DeepShield.UploadPolicy) > 0 {
		cfg.DeepShield.UploadPolicy = u.DeepShield.UploadPolicy
	}
	if u.DeepShield.SummaryWindowS > 0 {
		cfg.DeepShield.SummaryWindowS = u.DeepShield.SummaryWindowS
	}
	cfg.DeepShield.Pull.Enabled = u.DeepShield.Pull.Enabled
	if u.DeepShield.Pull.MaxTimeRange != "" {
		cfg.DeepShield.Pull.MaxTimeRange = u.DeepShield.Pull.MaxTimeRange
	}
	if u.DeepShield.Pull.MaxRows > 0 {
		cfg.DeepShield.Pull.MaxRows = u.DeepShield.Pull.MaxRows
	}
	// LLM
	if u.LLM.Endpoint != "" {
		cfg.LLM.Endpoint = u.LLM.Endpoint
	}
	if u.LLM.Model != "" {
		cfg.LLM.Model = u.LLM.Model
	}
	if u.LLM.APIKey != "" {
		cfg.LLM.APIKey = u.LLM.APIKey
	}
	if u.LLM.UplinkMode {
		cfg.LLM.UplinkMode = true
	}
	// DeepShield Chat params (tool loop config)
	if u.DeepShield.Chat.MaxRounds > 0 {
		cfg.DeepShield.Chat.MaxRounds = u.DeepShield.Chat.MaxRounds
	}
	if u.DeepShield.Chat.MaxOutputChars > 0 {
		cfg.DeepShield.Chat.MaxOutputChars = u.DeepShield.Chat.MaxOutputChars
	}
	if u.DeepShield.Chat.CodeTimeoutS > 0 {
		cfg.DeepShield.Chat.CodeTimeoutS = u.DeepShield.Chat.CodeTimeoutS
	}
	if u.DeepShield.Chat.SQLTimeoutS > 0 {
		cfg.DeepShield.Chat.SQLTimeoutS = u.DeepShield.Chat.SQLTimeoutS
	}
	if u.DeepShield.Chat.ToolTimeoutS > 0 {
		cfg.DeepShield.Chat.ToolTimeoutS = u.DeepShield.Chat.ToolTimeoutS
	}
	if u.DeepShield.Chat.QueryTimeoutS > 0 {
		cfg.DeepShield.Chat.QueryTimeoutS = u.DeepShield.Chat.QueryTimeoutS
	}
	if u.DeepShield.Chat.MaxSQLRows > 0 {
		cfg.DeepShield.Chat.MaxSQLRows = u.DeepShield.Chat.MaxSQLRows
	}
	if u.DeepShield.Chat.StreamChunkSize > 0 {
		cfg.DeepShield.Chat.StreamChunkSize = u.DeepShield.Chat.StreamChunkSize
	}
	// Fallback: if chat params still zero, apply defaults from LLM section
	if cfg.DeepShield.Chat.MaxRounds == 0 {
		cfg.DeepShield.Chat.MaxRounds = 8
	}
	if cfg.DeepShield.Chat.MaxOutputChars == 0 {
		cfg.DeepShield.Chat.MaxOutputChars = 16384
	}
	if cfg.DeepShield.Chat.CodeTimeoutS == 0 {
		cfg.DeepShield.Chat.CodeTimeoutS = 30
	}
	if cfg.DeepShield.Chat.SQLTimeoutS == 0 {
		cfg.DeepShield.Chat.SQLTimeoutS = 10
	}
	if cfg.DeepShield.Chat.ToolTimeoutS == 0 {
		cfg.DeepShield.Chat.ToolTimeoutS = 60
	}
	if cfg.DeepShield.Chat.QueryTimeoutS == 0 {
		cfg.DeepShield.Chat.QueryTimeoutS = 15
	}
	if cfg.DeepShield.Chat.MaxSQLRows == 0 {
		cfg.DeepShield.Chat.MaxSQLRows = 200
	}
	if cfg.DeepShield.Chat.StreamChunkSize == 0 {
		cfg.DeepShield.Chat.StreamChunkSize = 80
	}
	// Analysis engine
	cfg.Analysis.Enabled = u.Analysis.Enabled
	cfg.Analysis.DNSAnomaly.Enabled = u.Analysis.DNSAnomaly.Enabled
	if u.Analysis.DNSAnomaly.IntervalSeconds > 0 {
		cfg.Analysis.DNSAnomaly.IntervalSeconds = u.Analysis.DNSAnomaly.IntervalSeconds
	}
	if u.Analysis.DNSAnomaly.DGAThreshold > 0 {
		cfg.Analysis.DNSAnomaly.DGAThreshold = u.Analysis.DNSAnomaly.DGAThreshold
	}
	if u.Analysis.DNSAnomaly.DGAClusterMin > 0 {
		cfg.Analysis.DNSAnomaly.DGAClusterMin = u.Analysis.DNSAnomaly.DGAClusterMin
	}
	if u.Analysis.DNSAnomaly.NXDomainRatioThresh > 0 {
		cfg.Analysis.DNSAnomaly.NXDomainRatioThresh = u.Analysis.DNSAnomaly.NXDomainRatioThresh
	}
	if u.Analysis.DNSAnomaly.NXDomainMinQueries > 0 {
		cfg.Analysis.DNSAnomaly.NXDomainMinQueries = u.Analysis.DNSAnomaly.NXDomainMinQueries
	}
	if u.Analysis.DNSAnomaly.TunnelQueryThreshold > 0 {
		cfg.Analysis.DNSAnomaly.TunnelQueryThreshold = u.Analysis.DNSAnomaly.TunnelQueryThreshold
	}
	if u.Analysis.DNSAnomaly.TunnelAvgLenThresh > 0 {
		cfg.Analysis.DNSAnomaly.TunnelAvgLenThresh = u.Analysis.DNSAnomaly.TunnelAvgLenThresh
	}
	if u.Analysis.DNSAnomaly.MaxResults > 0 {
		cfg.Analysis.DNSAnomaly.MaxResults = u.Analysis.DNSAnomaly.MaxResults
	}
	if u.Analysis.DNSAnomaly.CriticalThreshold > 0 {
		cfg.Analysis.DNSAnomaly.CriticalThreshold = u.Analysis.DNSAnomaly.CriticalThreshold
	}
	cfg.Analysis.Beaconing.Enabled = u.Analysis.Beaconing.Enabled
	if u.Analysis.Beaconing.IntervalSeconds > 0 {
		cfg.Analysis.Beaconing.IntervalSeconds = u.Analysis.Beaconing.IntervalSeconds
	}
	if u.Analysis.Beaconing.MinConnections > 0 {
		cfg.Analysis.Beaconing.MinConnections = u.Analysis.Beaconing.MinConnections
	}
	if u.Analysis.Beaconing.MaxStddevSeconds > 0 {
		cfg.Analysis.Beaconing.MaxStddevSeconds = u.Analysis.Beaconing.MaxStddevSeconds
	}
	if u.Analysis.Beaconing.MaxJitter > 0 {
		cfg.Analysis.Beaconing.MaxJitter = u.Analysis.Beaconing.MaxJitter
	}
	if u.Analysis.Beaconing.MaxResults > 0 {
		cfg.Analysis.Beaconing.MaxResults = u.Analysis.Beaconing.MaxResults
	}
	if u.Analysis.Beaconing.MinGapSeconds > 0 {
		cfg.Analysis.Beaconing.MinGapSeconds = u.Analysis.Beaconing.MinGapSeconds
	}
	if u.Analysis.Beaconing.MaxGapSeconds > 0 {
		cfg.Analysis.Beaconing.MaxGapSeconds = u.Analysis.Beaconing.MaxGapSeconds
	}
	if u.Analysis.Beaconing.EmitThreshold > 0 {
		cfg.Analysis.Beaconing.EmitThreshold = u.Analysis.Beaconing.EmitThreshold
	}
	if u.Analysis.Beaconing.CriticalThreshold > 0 {
		cfg.Analysis.Beaconing.CriticalThreshold = u.Analysis.Beaconing.CriticalThreshold
	}
	cfg.Analysis.DomainRisk.Enabled = u.Analysis.DomainRisk.Enabled
	if u.Analysis.DomainRisk.IntervalSeconds > 0 {
		cfg.Analysis.DomainRisk.IntervalSeconds = u.Analysis.DomainRisk.IntervalSeconds
	}
	if u.Analysis.DomainRisk.TopN > 0 {
		cfg.Analysis.DomainRisk.TopN = u.Analysis.DomainRisk.TopN
	}
	if u.Analysis.DomainRisk.MinRiskThreshold > 0 {
		cfg.Analysis.DomainRisk.MinRiskThreshold = u.Analysis.DomainRisk.MinRiskThreshold
	}
	if u.Analysis.DomainRisk.WeightDGA > 0 {
		cfg.Analysis.DomainRisk.WeightDGA = u.Analysis.DomainRisk.WeightDGA
	}
	if u.Analysis.DomainRisk.WeightIOC > 0 {
		cfg.Analysis.DomainRisk.WeightIOC = u.Analysis.DomainRisk.WeightIOC
	}
	if u.Analysis.DomainRisk.WeightClient > 0 {
		cfg.Analysis.DomainRisk.WeightClient = u.Analysis.DomainRisk.WeightClient
	}
	if u.Analysis.DomainRisk.WeightNXDomain > 0 {
		cfg.Analysis.DomainRisk.WeightNXDomain = u.Analysis.DomainRisk.WeightNXDomain
	}
	if u.Analysis.DomainRisk.WeightFrequency > 0 {
		cfg.Analysis.DomainRisk.WeightFrequency = u.Analysis.DomainRisk.WeightFrequency
	}
	if u.Analysis.DomainRisk.WeightLength > 0 {
		cfg.Analysis.DomainRisk.WeightLength = u.Analysis.DomainRisk.WeightLength
	}
	if u.Analysis.DomainRisk.FrequencyDivisor > 0 {
		cfg.Analysis.DomainRisk.FrequencyDivisor = u.Analysis.DomainRisk.FrequencyDivisor
	}
	cfg.Analysis.Correlator.Enabled = u.Analysis.Correlator.Enabled
	if u.Analysis.Correlator.LookbackSeconds > 0 {
		cfg.Analysis.Correlator.LookbackSeconds = u.Analysis.Correlator.LookbackSeconds
	}
	if u.Analysis.Correlator.MinStages > 0 {
		cfg.Analysis.Correlator.MinStages = u.Analysis.Correlator.MinStages
	}
	if u.Analysis.Correlator.MaxAlerts > 0 {
		cfg.Analysis.Correlator.MaxAlerts = u.Analysis.Correlator.MaxAlerts
	}
	if u.Analysis.Correlator.MaxIOCHits > 0 {
		cfg.Analysis.Correlator.MaxIOCHits = u.Analysis.Correlator.MaxIOCHits
	}
	if u.Analysis.Correlator.CriticalThreshold > 0 {
		cfg.Analysis.Correlator.CriticalThreshold = u.Analysis.Correlator.CriticalThreshold
	}
	if u.Analysis.Correlator.HighThreshold > 0 {
		cfg.Analysis.Correlator.HighThreshold = u.Analysis.Correlator.HighThreshold
	}
	cfg.Analysis.DailyReport.Enabled = u.Analysis.DailyReport.Enabled
	if u.Analysis.DailyReport.Hour > 0 {
		cfg.Analysis.DailyReport.Hour = u.Analysis.DailyReport.Hour
	}
	if u.Analysis.DailyReport.OutputDir != "" {
		cfg.Analysis.DailyReport.OutputDir = u.Analysis.DailyReport.OutputDir
	}
	if u.Analysis.DailyReport.TopN > 0 {
		cfg.Analysis.DailyReport.TopN = u.Analysis.DailyReport.TopN
	}
	if u.Analysis.DailyReport.WeightCritical > 0 {
		cfg.Analysis.DailyReport.WeightCritical = u.Analysis.DailyReport.WeightCritical
	}
	if u.Analysis.DailyReport.WeightWarning > 0 {
		cfg.Analysis.DailyReport.WeightWarning = u.Analysis.DailyReport.WeightWarning
	}
	if u.Analysis.DailyReport.WeightIOC > 0 {
		cfg.Analysis.DailyReport.WeightIOC = u.Analysis.DailyReport.WeightIOC
	}
	if u.Analysis.DailyReport.WeightSuricata > 0 {
		cfg.Analysis.DailyReport.WeightSuricata = u.Analysis.DailyReport.WeightSuricata
	}
	if u.Analysis.DailyReport.MaxRiskScore > 0 {
		cfg.Analysis.DailyReport.MaxRiskScore = u.Analysis.DailyReport.MaxRiskScore
	}
	// ResultsSync
	cfg.ResultsSync.Enabled = u.ResultsSync.Enabled
	if u.ResultsSync.IntervalSeconds > 0 {
		cfg.ResultsSync.IntervalSeconds = u.ResultsSync.IntervalSeconds
	}
	if u.ResultsSync.RetentionDays > 0 {
		cfg.ResultsSync.RetentionDays = u.ResultsSync.RetentionDays
	}
	return cfg, nil
}
