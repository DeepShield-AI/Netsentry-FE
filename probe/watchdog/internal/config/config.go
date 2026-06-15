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
	cfg := &Config{
		CheckInterval: 5 * time.Second,
	}
	if err := yaml.Unmarshal(data, cfg); err != nil {
		return nil, err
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
	return cfg, nil
}
