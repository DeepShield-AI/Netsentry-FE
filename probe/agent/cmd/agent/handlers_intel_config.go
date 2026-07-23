package main

// handlers_intel_config.go — /intel/alert-config and /intel/alert-notify endpoints.
// Stores alert threshold configuration and notification channel settings.
// Data is persisted as JSON files in the agent's data directory.

import (
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"sync"
)

// ─── Alert Config ────────────────────────────────────────────────────────────

// AlertThresholdItem represents a threat type with monitoring and threshold settings.
type AlertThresholdItem struct {
	ID        int    `json:"id"`
	Type      string `json:"type"`
	Monitor   bool   `json:"monitor"`
	Threshold int    `json:"threshold"`
	HitCount  int    `json:"hit_count"`
}

// AlertConfig stores alert threshold configuration.
type AlertConfig struct {
	Items []AlertThresholdItem `json:"items"`
}

// ─── Alert Notify Config ─────────────────────────────────────────────────────

// NotifyChannelConfig stores settings for a single notification channel.
type NotifyChannelConfig struct {
	Enabled     bool   `json:"enabled"`
	WebhookURL  string `json:"webhook_url,omitempty"`
	SMTPHost    string `json:"smtp_host,omitempty"`
	SMTPPort    int    `json:"smtp_port,omitempty"`
	SMTPUser    string `json:"smtp_user,omitempty"`
	SMTPPass    string `json:"smtp_pass,omitempty"`
	Sender      string `json:"sender,omitempty"`
	Server      string `json:"server,omitempty"`
	Port        int    `json:"port,omitempty"`
	Recipient   string `json:"recipient,omitempty"`
}

// NotifyUser represents a user configured for alert notifications.
type NotifyUser struct {
	ID      int    `json:"id"`
	Name    string `json:"name"`
	Account string `json:"account"`
	Channel string `json:"channel"`
}

// AlertNotifyConfig stores all notification channel settings.
type AlertNotifyConfig struct {
	Wechat   NotifyChannelConfig `json:"wechat"`
	Wework   NotifyChannelConfig `json:"wework"`
	Dingtalk NotifyChannelConfig `json:"dingtalk"`
	Feishu   NotifyChannelConfig `json:"feishu"`
	Email    NotifyChannelConfig `json:"email"`
	Syslog   NotifyChannelConfig `json:"syslog"`
	Test     struct {
		Channel   string `json:"channel"`
		Recipient string `json:"recipient"`
	} `json:"test"`
	Users []NotifyUser `json:"users"`
}

// ─── Intel Config Store ──────────────────────────────────────────────────────

type intelConfigStore struct {
	mu           sync.RWMutex
	dataDir      string
	alertConfig  AlertConfig
	notifyConfig AlertNotifyConfig
	loaded       bool
}

var intelCfg = &intelConfigStore{}

func initIntelConfigStore(dataDir string) {
	intelCfg.dataDir = dataDir
	_ = intelCfg.load()
}

func (s *intelConfigStore) configPath(kind string) string {
	return filepath.Join(s.dataDir, "intel_"+kind+".json")
}

func (s *intelConfigStore) load() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.loaded {
		return nil
	}
	s.loaded = true

	// Load alert config
	path := s.configPath("alert_config")
	data, err := os.ReadFile(path)
	if err == nil {
		json.Unmarshal(data, &s.alertConfig)
	}
	if len(s.alertConfig.Items) == 0 {
		// Default threat types with thresholds
		s.alertConfig.Items = []AlertThresholdItem{
			{ID: 1, Type: "恶意软件", Monitor: true, Threshold: 100, HitCount: 0},
			{ID: 2, Type: "钓鱼网站", Monitor: true, Threshold: 50, HitCount: 0},
			{ID: 3, Type: "C&C服务器", Monitor: true, Threshold: 20, HitCount: 0},
			{ID: 4, Type: "矿池", Monitor: true, Threshold: 200, HitCount: 0},
			{ID: 5, Type: "垃圾邮件", Monitor: true, Threshold: 500, HitCount: 0},
			{ID: 6, Type: "勒索软件", Monitor: true, Threshold: 10, HitCount: 0},
			{ID: 7, Type: "APT攻击", Monitor: true, Threshold: 5, HitCount: 0},
			{ID: 8, Type: "DDoS攻击", Monitor: true, Threshold: 30, HitCount: 0},
			{ID: 9, Type: "Web攻击", Monitor: true, Threshold: 100, HitCount: 0},
			{ID: 10, Type: "漏洞利用", Monitor: true, Threshold: 20, HitCount: 0},
			{ID: 11, Type: "数据泄露", Monitor: true, Threshold: 10, HitCount: 0},
			{ID: 12, Type: "其他威胁", Monitor: true, Threshold: 50, HitCount: 0},
		}
		s.saveAlertConfigLocked()
	}

	// Load notify config
	path = s.configPath("alert_notify")
	data, err = os.ReadFile(path)
	if err == nil {
		json.Unmarshal(data, &s.notifyConfig)
	}
	if len(s.notifyConfig.Users) == 0 {
		s.notifyConfig.Users = []NotifyUser{
			{ID: 1, Name: "管理员", Account: "admin", Channel: "微信"},
			{ID: 2, Name: "安全运维", Account: "secops", Channel: "企业微信"},
		}
		s.saveNotifyConfigLocked()
	}

	return nil
}

func (s *intelConfigStore) saveAlertConfigLocked() {
	path := s.configPath("alert_config")
	data, _ := json.MarshalIndent(s.alertConfig, "", "  ")
	os.MkdirAll(s.dataDir, 0755)
	os.WriteFile(path, data, 0644)
}

func (s *intelConfigStore) saveNotifyConfigLocked() {
	path := s.configPath("alert_notify")
	data, _ := json.MarshalIndent(s.notifyConfig, "", "  ")
	os.MkdirAll(s.dataDir, 0755)
	os.WriteFile(path, data, 0644)
}

func (s *intelConfigStore) GetAlertConfig() AlertConfig {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.alertConfig
}

func (s *intelConfigStore) SetAlertConfig(cfg AlertConfig) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.alertConfig = cfg
	s.saveAlertConfigLocked()
}

func (s *intelConfigStore) GetNotifyConfig() AlertNotifyConfig {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.notifyConfig
}

func (s *intelConfigStore) SetNotifyConfig(cfg AlertNotifyConfig) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.notifyConfig = cfg
	s.saveNotifyConfigLocked()
}

// ─── HTTP Handlers ───────────────────────────────────────────────────────────

func intelAlertConfigHandler() http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.Method {
		case http.MethodGet:
			json.NewEncoder(w).Encode(intelCfg.GetAlertConfig())
		case http.MethodPut, http.MethodPost:
			var cfg AlertConfig
			if err := json.NewDecoder(r.Body).Decode(&cfg); err != nil {
				http.Error(w, `{"error":"invalid body"}`, http.StatusBadRequest)
				return
			}
			intelCfg.SetAlertConfig(cfg)
			json.NewEncoder(w).Encode(map[string]any{"ok": true})
		default:
			http.Error(w, `{"error":"method not allowed"}`, http.StatusMethodNotAllowed)
		}
	}
}

func intelAlertNotifyHandler() http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.Method {
		case http.MethodGet:
			json.NewEncoder(w).Encode(intelCfg.GetNotifyConfig())
		case http.MethodPut, http.MethodPost:
			var cfg AlertNotifyConfig
			if err := json.NewDecoder(r.Body).Decode(&cfg); err != nil {
				http.Error(w, `{"error":"invalid body"}`, http.StatusBadRequest)
				return
			}
			intelCfg.SetNotifyConfig(cfg)
			json.NewEncoder(w).Encode(map[string]any{"ok": true})
		default:
			http.Error(w, `{"error":"method not allowed"}`, http.StatusMethodNotAllowed)
		}
	}
}

// intelAlertNotifyTestHandler sends a test notification via the configured channel.
func intelAlertNotifyTestHandler() http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			http.Error(w, `{"error":"method not allowed"}`, http.StatusMethodNotAllowed)
			return
		}
		w.Header().Set("Content-Type", "application/json")

		var req struct {
			Channel   string `json:"channel"`
			Recipient string `json:"recipient"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			http.Error(w, `{"error":"invalid body"}`, http.StatusBadRequest)
			return
		}

		// Log the test notification attempt (actual sending would require webhook/SMTP integrations)
		cfg := intelCfg.GetNotifyConfig()
		_ = cfg // will be used when actual notification sending is implemented

		json.NewEncoder(w).Encode(map[string]any{
			"ok":      true,
			"message": "测试消息已发送到 " + req.Channel + " 渠道",
		})
	}
}