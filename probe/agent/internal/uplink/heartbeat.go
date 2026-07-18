package uplink

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"os"
	"sync"
	"time"
)

// HeartbeatConfig controls the registration + heartbeat lifecycle.
type HeartbeatConfig struct {
	ServerURL    string        // e.g. "http://172.19.108.186:30417"
	APIKey       string        // X-Api-Key header
	ProbeID      string        // local probe identifier
	RegisterType int           // VTAP_TYPE_NETSENTRY = 100
	Interval     time.Duration // heartbeat interval (default 30s)
}

// Heartbeat manages the agent's lifecycle with the server: registration on
// startup, then periodic heartbeats. It updates the Client's AgentID once
// registration succeeds so subsequent data uploads are attributed correctly.
type Heartbeat struct {
	cfg         HeartbeatConfig
	client      *Client
	agentID     uint32
	http        *http.Client
	llmEndpoint string // server-pushed LLM proxy URL
	lastSuccess time.Time
	lastError   string
	mu          sync.Mutex
	// configSync is called when the server signals ConfigChanged=true.
	// If nil, the flag is logged but no action is taken.
	configSync *ConfigSync
	// OnPricing is called when the server pushes pricing config via heartbeat.
	OnPricing func(PricingConfig)
	// OnRegistered is called once after successful registration. Used to
	// signal the Batcher that agent_id is now available for WAL replay.
	OnRegistered func()
}

// NewHeartbeat creates a heartbeat manager linked to the given uplink Client.
// The Client's AgentID is updated after successful registration.
func NewHeartbeat(cfg HeartbeatConfig, client *Client) *Heartbeat {
	if cfg.Interval <= 0 {
		cfg.Interval = 30 * time.Second
	}
	if cfg.RegisterType == 0 {
		cfg.RegisterType = 100 // VTAP_TYPE_NETSENTRY
	}
	return &Heartbeat{
		cfg:    cfg,
		client: client,
		http:   &http.Client{Timeout: 10 * time.Second},
	}
}

// SetConfigSync attaches a ConfigSync that will be triggered when the server
// signals ConfigChanged=true in heartbeat responses.
func (h *Heartbeat) SetConfigSync(cs *ConfigSync) {
	h.mu.Lock()
	h.configSync = cs
	h.mu.Unlock()
}

// registerRequest is the body for /api/v1/agent/register.
type registerRequest struct {
	Hostname string `json:"hostname"`
	CtrlIP   string `json:"ctrl_ip"`
	CtrlMac  string `json:"ctrl_mac"`
	Type     int    `json:"type"`
	Model    string `json:"model"`
}

type registerResponse struct {
	AgentID uint32 `json:"agent_id"`
	Name    string `json:"name"`
	Lcuuid  string `json:"lcuuid"`
}

type heartbeatRequest struct {
	AgentID uint32 `json:"agent_id"`
	State   int    `json:"state"`
}

// PricingConfig is the token pricing pushed from the server.
type PricingConfig struct {
	Multiplier       int     `json:"multiplier"`           // e.g. 100 (100x DeepSeek base)
	BaseInputPerM    float64 `json:"base_input_per_m"`     // provider base input ¥/M tokens
	BaseOutputPerM   float64 `json:"base_output_per_m"`    // provider base output ¥/M tokens
	BaseCacheHitPerM float64 `json:"base_cache_hit_per_m"` // provider cache hit ¥/M tokens
}

type heartbeatResponse struct {
	ServerTime    int64          `json:"server_time"`
	ConfigChanged bool           `json:"config_changed"`
	LLMEndpoint   string         `json:"llm_endpoint,omitempty"`
	Pricing       *PricingConfig `json:"pricing,omitempty"`
}

// Register performs the initial registration with the server. On success,
// the returned agent_id is stored and propagated to the uplink Client.
func (h *Heartbeat) Register(ctx context.Context) error {
	hostname, _ := os.Hostname()
	ctrlIP := h.detectCtrlIP()
	ctrlMac := h.detectCtrlMac(ctrlIP)

	req := registerRequest{
		Hostname: hostname,
		CtrlIP:   ctrlIP,
		CtrlMac:  ctrlMac,
		Type:     h.cfg.RegisterType,
		Model:    "NetSentry",
	}

	body, _ := json.Marshal(req)
	url := h.cfg.ServerURL + "/api/v1/agent/register"

	httpReq, err := http.NewRequestWithContext(ctx, "POST", url, bytes.NewReader(body))
	if err != nil {
		return fmt.Errorf("register: new request: %w", err)
	}
	httpReq.Header.Set("Content-Type", "application/json")
	httpReq.Header.Set("X-Api-Key", h.cfg.APIKey)

	resp, err := h.http.Do(httpReq)
	if err != nil {
		return fmt.Errorf("register: http: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode >= 300 {
		respBody, _ := io.ReadAll(resp.Body)
		return fmt.Errorf("register: server returned %d: %s", resp.StatusCode, string(respBody))
	}

	var regResp registerResponse
	if err := json.NewDecoder(resp.Body).Decode(&regResp); err != nil {
		return fmt.Errorf("register: decode: %w", err)
	}

	h.agentID = regResp.AgentID
	h.client.SetAgentID(regResp.AgentID)
	slog.Info("uplink: registered with server",
		"agent_id", regResp.AgentID, "name", regResp.Name, "ctrl_ip", ctrlIP)
	if h.OnRegistered != nil {
		h.OnRegistered()
	}
	return nil
}

// Run starts the heartbeat loop. It first registers, then sends periodic
// heartbeats. Stops when ctx is cancelled.
func (h *Heartbeat) Run(ctx context.Context) {
	// Initial registration with retries.
	for i := 0; i < 5; i++ {
		if err := h.Register(ctx); err != nil {
			slog.Warn("uplink: registration failed, retrying", "attempt", i+1, "err", err)
			h.setLastError(fmt.Sprintf("registration: %v", err))
			select {
			case <-ctx.Done():
				return
			case <-time.After(5 * time.Second):
			}
			continue
		}
		break
	}

	if h.agentID == 0 {
		slog.Error("uplink: registration failed after retries; heartbeats disabled")
		h.setLastError("registration failed after retries")
		return
	}

	ticker := time.NewTicker(h.cfg.Interval)
	defer ticker.Stop()

	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			h.sendHeartbeat(ctx)
		}
	}
}

func (h *Heartbeat) sendHeartbeat(ctx context.Context) {
	if h.agentID == 0 {
		return
	}

	req := heartbeatRequest{
		AgentID: h.agentID,
		State:   1, // running
	}
	body, _ := json.Marshal(req)
	url := h.cfg.ServerURL + "/api/v1/agent/heartbeat"

	httpReq, err := http.NewRequestWithContext(ctx, "POST", url, bytes.NewReader(body))
	if err != nil {
		slog.Warn("uplink: heartbeat request error", "err", err)
		h.setLastError(fmt.Sprintf("request: %v", err))
		return
	}
	httpReq.Header.Set("Content-Type", "application/json")
	httpReq.Header.Set("X-Api-Key", h.cfg.APIKey)

	resp, err := h.http.Do(httpReq)
	if err != nil {
		slog.Warn("uplink: heartbeat failed", "err", err)
		h.setLastError(fmt.Sprintf("http: %v", err))
		return
	}
	defer resp.Body.Close()

	if resp.StatusCode >= 300 {
		slog.Warn("uplink: heartbeat server error", "status", resp.StatusCode)
		h.setLastError(fmt.Sprintf("server returned %d", resp.StatusCode))
		return
	}

	h.mu.Lock()
	h.lastSuccess = time.Now()
	h.lastError = ""
	h.mu.Unlock()

	var hbResp heartbeatResponse
	if err := json.NewDecoder(resp.Body).Decode(&hbResp); err == nil {
		// Store server-pushed LLM endpoint for auto-discovery
		if hbResp.LLMEndpoint != "" {
			h.mu.Lock()
			if h.llmEndpoint != hbResp.LLMEndpoint {
				slog.Info("uplink: LLM endpoint updated", "endpoint", hbResp.LLMEndpoint)
				h.llmEndpoint = hbResp.LLMEndpoint
			}
			h.mu.Unlock()
		}

		// Apply server-pushed pricing
		if hbResp.Pricing != nil && hbResp.Pricing.Multiplier > 0 {
			h.mu.Lock()
			cb := h.OnPricing
			h.mu.Unlock()
			if cb != nil {
				slog.Info("uplink: pricing received from server",
					"multiplier", hbResp.Pricing.Multiplier,
					"input_per_m", hbResp.Pricing.BaseInputPerM,
					"output_per_m", hbResp.Pricing.BaseOutputPerM)
				cb(*hbResp.Pricing)
			}
		}

		if hbResp.ConfigChanged {
			slog.Info("uplink: config changed flag received", "server_time", hbResp.ServerTime)
			// Trigger hot config update if ConfigSync is attached.
			h.mu.Lock()
			cs := h.configSync
			h.mu.Unlock()
			if cs != nil {
				go func() {
					ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
					defer cancel()
					if err := cs.FetchAndApply(ctx, h.agentID); err != nil {
						slog.Warn("uplink: config sync failed", "err", err)
					}
				}()
			}
		}
	}
}

// AgentID returns the allocated agent ID (0 until registration succeeds).
func (h *Heartbeat) AgentID() uint32 { return h.agentID }

// LLMEndpoint returns the server-pushed LLM proxy URL, or empty if not yet received.
func (h *Heartbeat) LLMEndpoint() string {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.llmEndpoint
}

// LastSuccess returns the time of the last successful heartbeat.
func (h *Heartbeat) LastSuccess() time.Time {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.lastSuccess
}

// LastError returns the last heartbeat error string, or empty if none.
func (h *Heartbeat) LastError() string {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.lastError
}

func (h *Heartbeat) setLastError(msg string) {
	h.mu.Lock()
	h.lastError = msg
	h.mu.Unlock()
}

// detectCtrlIP returns the first non-loopback IPv4 address of the host.
func (h *Heartbeat) detectCtrlIP() string {
	addrs, err := net.InterfaceAddrs()
	if err != nil {
		return "0.0.0.0"
	}
	for _, addr := range addrs {
		if ipNet, ok := addr.(*net.IPNet); ok && !ipNet.IP.IsLoopback() {
			if ip4 := ipNet.IP.To4(); ip4 != nil {
				return ip4.String()
			}
		}
	}
	return "0.0.0.0"
}

// detectCtrlMac returns the MAC address of the interface with the given IP.
func (h *Heartbeat) detectCtrlMac(ip string) string {
	if ip == "0.0.0.0" || ip == "" {
		return "00:00:00:00:00:00"
	}
	interfaces, err := net.Interfaces()
	if err != nil {
		return "00:00:00:00:00:00"
	}
	for _, iface := range interfaces {
		addrs, err := iface.Addrs()
		if err != nil {
			continue
		}
		for _, addr := range addrs {
			if ipNet, ok := addr.(*net.IPNet); ok && ipNet.IP.String() == ip {
				mac := iface.HardwareAddr.String()
				if mac == "" {
					return "00:00:00:00:00:00"
				}
				return mac
			}
		}
	}
	return "00:00:00:00:00:00"
}
