// Package config provides the unified configuration loader for all SiteGuard
// components. It reads config/config.yaml (single source of truth) and exposes
// typed structs to agent, watchdog, and any future Go services.
package config

import (
	"fmt"
	"os"
	"time"

	"gopkg.in/yaml.v3"
)

// Config is the top-level unified configuration.
type Config struct {
	Global     GlobalConfig     `yaml:"global"`
	Network    NetworkConfig    `yaml:"network"`
	Capture    CaptureConfig    `yaml:"capture"`
	IPC        IPCConfig        `yaml:"ipc"`
	PCAP       PCAPConfig       `yaml:"pcap"`
	ClickHouse ClickHouseConfig `yaml:"clickhouse"`
	Agent      AgentConfig      `yaml:"agent"`
	FlowFeat   FlowFeatConfig   `yaml:"flowfeat"`
	Watchdog   WatchdogConfig   `yaml:"watchdog"`
	Dashboard  DashboardConfig  `yaml:"dashboard"`
	Manager    ManagerConfig    `yaml:"manager"`
	ML         MLConfig         `yaml:"ml"`
}

type GlobalConfig struct {
	TenantID string `yaml:"tenant_id"`
	ProbeID  string `yaml:"probe_id"`
	LogLevel string `yaml:"log_level"`
	LogDir   string `yaml:"log_dir"`
	DataDir  string `yaml:"data_dir"`
}

type NetworkConfig struct {
	Iface          string `yaml:"iface"`
	AgentListen    string `yaml:"agent_listen"`
	WatchdogListen string `yaml:"watchdog_listen"`
}

type CaptureConfig struct {
	BinPath                  string `yaml:"bin_path"`
	FanoutID                 int    `yaml:"fanout_id"`
	BlockSize                int    `yaml:"block_size"`
	BlockCount               int    `yaml:"block_count"`
	FrameSize                int    `yaml:"frame_size"`
	BlockTimeoutMs           int    `yaml:"block_timeout_ms"`
	Snaplen                  int    `yaml:"snaplen"`
	Workers                  string `yaml:"workers"`
	FlowTableSizePerCore     int    `yaml:"flow_table_size_per_core"`
	FlowExpireSeconds        int    `yaml:"flow_expire_seconds"`
	FlowSnapshotIntervalMs   int    `yaml:"flow_snapshot_interval_ms"`
	SampleStrategy           string `yaml:"sample_strategy"`
	SampleFirstN             int    `yaml:"sample_first_n"`
	SamplePeriodicEvery      int    `yaml:"sample_periodic_every"`
	ControlSocket            string `yaml:"control_socket"`
	PrometheusPort           int    `yaml:"prometheus_port"`
	IpcBackpressureThreshold int    `yaml:"ipc_backpressure_threshold"`
	MaxWorkerRestarts        int    `yaml:"max_worker_restarts"`
}

type IPCConfig struct {
	ShmDir          string `yaml:"shm_dir"`
	RingCapacity    int    `yaml:"ring_capacity"`
	RingSlotSize    int    `yaml:"ring_slot_size"`
	PollIdleUs      int    `yaml:"poll_idle_us"`
	RescanIntervalS int    `yaml:"rescan_interval_s"`
}

type PCAPConfig struct {
	Enabled          bool   `yaml:"enabled"`
	Dir              string `yaml:"dir"`
	MaxDiskMB        int    `yaml:"max_disk_mb"`
	RetentionSeconds int    `yaml:"retention_seconds"`
	SegmentMB        int    `yaml:"segment_mb"`
	SegmentSeconds   int    `yaml:"segment_seconds"`
	Snaplen          int    `yaml:"snaplen"`
	MaxExtractMB     int    `yaml:"max_extract_mb"`
}

type ClickHouseConfig struct {
	Endpoint        string          `yaml:"endpoint"`
	Database        string          `yaml:"database"`
	Username        string          `yaml:"username"`
	Password        string          `yaml:"password"`
	QueueCap        int             `yaml:"queue_cap"`
	BatchRows       int             `yaml:"batch_rows"`
	FlushIntervalMs int             `yaml:"flush_interval_ms"`
	DialTimeoutS    int             `yaml:"dial_timeout_s"`
	L2Frames        bool            `yaml:"l2_frames"`
	Retention       RetentionConfig `yaml:"retention"`
}

type RetentionConfig struct {
	Enabled         bool           `yaml:"enabled"`
	IntervalSeconds int            `yaml:"interval_seconds"`
	MaxRows         map[string]int `yaml:"max_rows"`
}

type AgentConfig struct {
	Cache           CacheConfig      `yaml:"cache"`
	AlertTTLSeconds int              `yaml:"alert_ttl_seconds"`
	FlowFilter      FlowFilterConfig `yaml:"flow_filter"`
}

// FlowFilterConfig controls filtering of incomplete TCP flows (SYN scans etc.)
// from being written to session_flows. UDP/ICMP are never filtered.
type FlowFilterConfig struct {
	Enabled       bool  `yaml:"enabled"`
	TCPMinPackets int   `yaml:"tcp_min_packets"` // TCP flows below this packet count are dropped (default 3)
	TCPMinBytes   int   `yaml:"tcp_min_bytes"`   // TCP flows below this byte count are dropped (0=disabled)
	IgnorePorts   []int `yaml:"ignore_ports"`    // Flows with dst_port in this list are always dropped
}

type CacheConfig struct {
	DNS      int `yaml:"dns"`
	HTTP     int `yaml:"http"`
	ICMP     int `yaml:"icmp"`
	TLS      int `yaml:"tls"`
	Alerts   int `yaml:"alerts"`
	Flows    int `yaml:"flows"`
	L2Events int `yaml:"l2_events"`
	DNSTX    int `yaml:"dns_tx"`
	HTTPTX   int `yaml:"http_tx"`
}

type FlowFeatConfig struct {
	Enabled            bool   `yaml:"enabled"`
	BinPath            string `yaml:"bin_path"`
	IntervalSeconds    int    `yaml:"interval_seconds"`
	WorkDir            string `yaml:"work_dir"`
	MaxSegmentsPerTick int    `yaml:"max_segments_per_tick"`
	UDPTimeoutS        int    `yaml:"udp_timeout_s"`
	ConnTimeoutS       int    `yaml:"conn_timeout_s"`
	FFTTopN            int    `yaml:"fft_top_n"`
}

type WatchdogConfig struct {
	BinPath        string                   `yaml:"bin_path"`
	CheckIntervalS int                      `yaml:"check_interval_s"`
	Processes      map[string]ProcessConfig `yaml:"processes"`
	Sysmon         SysmonConfig             `yaml:"sysmon"`
	Alerting       AlertingConfig           `yaml:"alerting"`
}

type ProcessConfig struct {
	Check         string `yaml:"check"`
	HTTPUrl       string `yaml:"http_url"`
	SystemdUnit   string `yaml:"systemd_unit"`
	FailThreshold int    `yaml:"fail_threshold"`
	MaxRestarts   int    `yaml:"max_restarts"`
	RestartDelayS int    `yaml:"restart_delay_s"`
}

type SysmonConfig struct {
	DiskWarnGB     int `yaml:"disk_warn_gb"`
	DiskCriticalMB int `yaml:"disk_critical_mb"`
}

type AlertingConfig struct {
	WebhookURL       string `yaml:"webhook_url"`
	SilenceDurationS int    `yaml:"silence_duration_s"`
}

type DashboardConfig struct {
	DistDir string `yaml:"dist_dir"`
}

type ManagerConfig struct {
	Endpoint           string `yaml:"endpoint"`
	Token              string `yaml:"token"`
	HeartbeatIntervalS int    `yaml:"heartbeat_interval_s"`
}

type MLConfig struct {
	Endpoint string `yaml:"endpoint"`
	Enabled  bool   `yaml:"enabled"`
}

// DefaultConfigPath is the default location for the unified config.
const DefaultConfigPath = "/root/SiteGuard/config/config.yaml"

// Load reads and parses the unified config file.
func Load(path string) (*Config, error) {
	if path == "" {
		path = DefaultConfigPath
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("config: read %s: %w", path, err)
	}
	cfg := &Config{}
	if err := yaml.Unmarshal(data, cfg); err != nil {
		return nil, fmt.Errorf("config: parse %s: %w", path, err)
	}
	applyDefaults(cfg)
	return cfg, nil
}

func applyDefaults(c *Config) {
	if c.Global.LogLevel == "" {
		c.Global.LogLevel = "info"
	}
	if c.Global.LogDir == "" {
		c.Global.LogDir = "/root/SiteGuard/log"
	}
	if c.Global.DataDir == "" {
		c.Global.DataDir = "/var/lib/siteguard"
	}
	if c.Global.TenantID == "" {
		c.Global.TenantID = "default"
	}
	if c.Network.AgentListen == "" {
		c.Network.AgentListen = ":7080"
	}
	if c.Network.WatchdogListen == "" {
		c.Network.WatchdogListen = ":7090"
	}
	if c.Network.Iface == "" {
		c.Network.Iface = "eth0"
	}
	if c.IPC.ShmDir == "" {
		c.IPC.ShmDir = "/dev/shm/siteguard"
	}
	if c.IPC.RingCapacity == 0 {
		c.IPC.RingCapacity = 4096
	}
	if c.IPC.RingSlotSize == 0 {
		c.IPC.RingSlotSize = 2048
	}
	if c.IPC.PollIdleUs == 0 {
		c.IPC.PollIdleUs = 100
	}
	if c.IPC.RescanIntervalS == 0 {
		c.IPC.RescanIntervalS = 5
	}
	if c.ClickHouse.Database == "" {
		c.ClickHouse.Database = "siteguard"
	}
	if c.ClickHouse.Username == "" {
		c.ClickHouse.Username = "default"
	}
	if c.ClickHouse.QueueCap == 0 {
		c.ClickHouse.QueueCap = 4096
	}
	if c.ClickHouse.BatchRows == 0 {
		c.ClickHouse.BatchRows = 5000
	}
	if c.ClickHouse.FlushIntervalMs == 0 {
		c.ClickHouse.FlushIntervalMs = 1000
	}
	if c.ClickHouse.DialTimeoutS == 0 {
		c.ClickHouse.DialTimeoutS = 5
	}
	if c.Agent.AlertTTLSeconds == 0 {
		c.Agent.AlertTTLSeconds = 60
	}
	if c.Watchdog.CheckIntervalS == 0 {
		c.Watchdog.CheckIntervalS = 5
	}
	if c.Watchdog.Alerting.SilenceDurationS == 0 {
		c.Watchdog.Alerting.SilenceDurationS = 60
	}
}

// DSN constructs a ClickHouse DSN from config.
func (c *ClickHouseConfig) DSN() string {
	if c.Endpoint == "" {
		return ""
	}
	hostport := c.Endpoint
	// Strip tcp:// prefix if present
	if len(hostport) > 6 && hostport[:6] == "tcp://" {
		hostport = hostport[6:]
	}
	return fmt.Sprintf("clickhouse://%s:%s@%s/%s", c.Username, c.Password, hostport, c.Database)
}

// CheckInterval returns the watchdog check interval as time.Duration.
func (c *WatchdogConfig) CheckInterval() time.Duration {
	if c.CheckIntervalS <= 0 {
		return 5 * time.Second
	}
	return time.Duration(c.CheckIntervalS) * time.Second
}

// AlertTTL returns the alert dedup window as time.Duration.
func (c *AgentConfig) AlertTTL() time.Duration {
	if c.AlertTTLSeconds <= 0 {
		return 60 * time.Second
	}
	return time.Duration(c.AlertTTLSeconds) * time.Second
}
