package config

import (
	"os"
	"time"

	"gopkg.in/yaml.v3"
)

type Config struct {
	Processes     map[string]ProcessConfig `yaml:"processes"`
	Sysmon        SysmonConfig             `yaml:"sysmon"`
	ClickHouse    CHConfig                 `yaml:"clickhouse"`
	Alerting      AlertConfig              `yaml:"alerting"`
	CheckInterval time.Duration            `yaml:"check_interval"`
	AgentURL      string                   `yaml:"agent_url"` // e.g. "http://127.0.0.1:7080"
	LogDir        string                   `yaml:"log_dir"`
	LogLevel      string                   `yaml:"log_level"`
}

type ProcessConfig struct {
	Name          string   `yaml:"name"`
	Cmd           string   `yaml:"cmd"`
	Args          []string `yaml:"args"`
	Check         string   `yaml:"check"` // process_name / http / pid_file / systemd
	HTTPUrl       string   `yaml:"http_url"`
	SystemdUnit   string   `yaml:"systemd_unit"` // for check=systemd, e.g. "clickhouse-server"
	FailThreshold int      `yaml:"fail_threshold"`
	MaxRestarts   int      `yaml:"max_restarts"`
	RestartDelay  int      `yaml:"restart_delay"` // seconds
}

type SysmonConfig struct {
	Interval       time.Duration `yaml:"interval"`
	Iface          string        `yaml:"iface"`
	PcapDir        string        `yaml:"pcap_dir"`
	DiskWarnGB     int           `yaml:"disk_warn_gb"`
	DiskCriticalMB int           `yaml:"disk_critical_mb"`
}

type CHConfig struct {
	DSN      string `yaml:"dsn"`
	TenantID string `yaml:"tenant_id"`
	ProbeID  string `yaml:"probe_id"`
}

type AlertConfig struct {
	LogFile         string        `yaml:"log_file"`
	WebhookURL      string        `yaml:"webhook_url"`
	SilenceDuration time.Duration `yaml:"silence_duration"`
}

func Load(path string) (*Config, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}

	// Try unified config format first (has top-level "global:" key)
	var probe struct {
		Global struct {
			TenantID string `yaml:"tenant_id"`
			ProbeID  string `yaml:"probe_id"`
			LogDir   string `yaml:"log_dir"`
		} `yaml:"global"`
		Network struct {
			Iface          string `yaml:"iface"`
			AgentListen    string `yaml:"agent_listen"`
			WatchdogListen string `yaml:"watchdog_listen"`
		} `yaml:"network"`
		PCAP struct {
			Dir string `yaml:"dir"`
		} `yaml:"pcap"`
		ClickHouse struct {
			Endpoint string `yaml:"endpoint"`
			Database string `yaml:"database"`
			Username string `yaml:"username"`
			Password string `yaml:"password"`
		} `yaml:"clickhouse"`
		Watchdog struct {
			CheckIntervalS int                       `yaml:"check_interval_s"`
			Processes      map[string]unifiedProcCfg `yaml:"processes"`
			Sysmon         struct {
				DiskWarnGB     int `yaml:"disk_warn_gb"`
				DiskCriticalMB int `yaml:"disk_critical_mb"`
			} `yaml:"sysmon"`
			Alerting struct {
				WebhookURL       string `yaml:"webhook_url"`
				SilenceDurationS int    `yaml:"silence_duration_s"`
			} `yaml:"alerting"`
		} `yaml:"watchdog"`
	}

	if err := yaml.Unmarshal(data, &probe); err == nil && probe.Watchdog.CheckIntervalS > 0 {
		// Unified format detected
		return fromUnified(&probe, data)
	}

	// Fallback: legacy watchdog.yaml format
	cfg := &Config{
		CheckInterval: 5 * time.Second,
	}
	if err := yaml.Unmarshal(data, cfg); err != nil {
		return nil, err
	}
	applyDefaults(cfg)
	return cfg, nil
}

type unifiedProcCfg struct {
	Check         string `yaml:"check"`
	HTTPUrl       string `yaml:"http_url"`
	SystemdUnit   string `yaml:"systemd_unit"`
	FailThreshold int    `yaml:"fail_threshold"`
	MaxRestarts   int    `yaml:"max_restarts"`
	RestartDelayS int    `yaml:"restart_delay_s"`
}

func fromUnified(p interface { /* opaque */
}, raw []byte) (*Config, error) {
	// Re-parse into the unified struct
	var u struct {
		Global struct {
			TenantID string `yaml:"tenant_id"`
			ProbeID  string `yaml:"probe_id"`
			LogLevel string `yaml:"log_level"`
			LogDir   string `yaml:"log_dir"`
		} `yaml:"global"`
		Network struct {
			Iface          string `yaml:"iface"`
			AgentListen    string `yaml:"agent_listen"`
			WatchdogListen string `yaml:"watchdog_listen"`
		} `yaml:"network"`
		Capture struct {
			BinPath string `yaml:"bin_path"`
		} `yaml:"capture"`
		PCAP struct {
			Dir string `yaml:"dir"`
		} `yaml:"pcap"`
		ClickHouse struct {
			Endpoint string `yaml:"endpoint"`
			Database string `yaml:"database"`
			Username string `yaml:"username"`
			Password string `yaml:"password"`
		} `yaml:"clickhouse"`
		Watchdog struct {
			CheckIntervalS int                       `yaml:"check_interval_s"`
			Processes      map[string]unifiedProcCfg `yaml:"processes"`
			Sysmon         struct {
				DiskWarnGB     int `yaml:"disk_warn_gb"`
				DiskCriticalMB int `yaml:"disk_critical_mb"`
			} `yaml:"sysmon"`
			Alerting struct {
				WebhookURL       string `yaml:"webhook_url"`
				SilenceDurationS int    `yaml:"silence_duration_s"`
			} `yaml:"alerting"`
		} `yaml:"watchdog"`
	}
	if err := yaml.Unmarshal(raw, &u); err != nil {
		return nil, err
	}

	// Build DSN
	dsn := ""
	if u.ClickHouse.Endpoint != "" {
		hostport := u.ClickHouse.Endpoint
		if len(hostport) > 6 && hostport[:6] == "tcp://" {
			hostport = hostport[6:]
		}
		db := u.ClickHouse.Database
		if db == "" {
			db = "siteguard"
		}
		user := u.ClickHouse.Username
		if user == "" {
			user = "default"
		}
		dsn = "clickhouse://" + user + ":" + u.ClickHouse.Password + "@" + hostport + "/" + db
	}

	// Build processes map
	procs := make(map[string]ProcessConfig, len(u.Watchdog.Processes))
	for k, pc := range u.Watchdog.Processes {
		procs[k] = ProcessConfig{
			Name:          k,
			Cmd:           u.Capture.BinPath,
			Check:         pc.Check,
			HTTPUrl:       pc.HTTPUrl,
			SystemdUnit:   pc.SystemdUnit,
			FailThreshold: pc.FailThreshold,
			MaxRestarts:   pc.MaxRestarts,
			RestartDelay:  pc.RestartDelayS,
		}
	}

	// Agent listen for scrape URL
	agentListen := u.Network.AgentListen
	if agentListen == "" {
		agentListen = ":7080"
	}
	agentURL := "http://127.0.0.1" + agentListen

	cfg := &Config{
		Processes:     procs,
		CheckInterval: time.Duration(u.Watchdog.CheckIntervalS) * time.Second,
		AgentURL:      agentURL,
		LogDir:        u.Global.LogDir,
		LogLevel:      u.Global.LogLevel,
		Sysmon: SysmonConfig{
			Interval:       time.Duration(u.Watchdog.CheckIntervalS) * time.Second,
			Iface:          u.Network.Iface,
			PcapDir:        u.PCAP.Dir,
			DiskWarnGB:     u.Watchdog.Sysmon.DiskWarnGB,
			DiskCriticalMB: u.Watchdog.Sysmon.DiskCriticalMB,
		},
		ClickHouse: CHConfig{
			DSN:      dsn,
			TenantID: u.Global.TenantID,
			ProbeID:  u.Global.ProbeID,
		},
		Alerting: AlertConfig{
			LogFile:         u.Global.LogDir + "/watchdog-alert.log",
			WebhookURL:      u.Watchdog.Alerting.WebhookURL,
			SilenceDuration: time.Duration(u.Watchdog.Alerting.SilenceDurationS) * time.Second,
		},
	}
	applyDefaults(cfg)
	return cfg, nil
}

func applyDefaults(cfg *Config) {
	if cfg.CheckInterval == 0 {
		cfg.CheckInterval = 5 * time.Second
	}
	if cfg.Sysmon.Interval == 0 {
		cfg.Sysmon.Interval = 5 * time.Second
	}
	if cfg.Alerting.SilenceDuration == 0 {
		cfg.Alerting.SilenceDuration = 60 * time.Second
	}
	for k, p := range cfg.Processes {
		if p.FailThreshold <= 0 {
			p.FailThreshold = 3
		}
		if p.MaxRestarts <= 0 {
			p.MaxRestarts = 10
		}
		if p.RestartDelay <= 0 {
			p.RestartDelay = 2
		}
		cfg.Processes[k] = p
	}
}
