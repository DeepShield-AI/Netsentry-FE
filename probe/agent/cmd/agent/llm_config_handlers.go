package main

import (
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"time"

	yaml "go.yaml.in/yaml/v3"
)

// handleLLMTest handles POST /api/llm/test
// Verifies connectivity to deepshield-server-v2 by checking its /health endpoint.
// The server manages its own LLM config internally.
func handleLLMTest(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeJSON(w, http.StatusMethodNotAllowed, map[string]string{"error": "method not allowed"})
		return
	}

	var req struct {
		URL    string `json:"url"`
		APIKey string `json:"api_key"`
	}
	body, err := io.ReadAll(io.LimitReader(r.Body, 4096))
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "read body: " + err.Error()})
		return
	}
	if err := json.Unmarshal(body, &req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid JSON: " + err.Error()})
		return
	}
	if req.URL == "" || req.APIKey == "" {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "url and api_key are required"})
		return
	}

	client := &http.Client{Timeout: 10 * time.Second}

	// Parse URL to extract base
	parsed, parseErr := url.Parse(req.URL)
	if parseErr != nil {
		writeJSON(w, http.StatusOK, map[string]interface{}{"success": false, "error": "无效的地址: " + parseErr.Error()})
		return
	}
	baseURL := parsed.Scheme + "://" + parsed.Host

	// Step 1: check /health
	healthReq, _ := http.NewRequest("GET", baseURL+"/health", nil)
	healthResp, healthErr := client.Do(healthReq)
	if healthErr != nil {
		writeJSON(w, http.StatusOK, map[string]interface{}{
			"success": false,
			"error":   "连接失败: " + healthErr.Error(),
		})
		return
	}
	healthResp.Body.Close()
	if healthResp.StatusCode != http.StatusOK {
		writeJSON(w, http.StatusOK, map[string]interface{}{
			"success": false,
			"error":   fmt.Sprintf("服务器返回 HTTP %d", healthResp.StatusCode),
		})
		return
	}

	// Step 2: verify API key via /api/v1/agent/time (uses X-API-Key auth)
	authReq, _ := http.NewRequest("GET", baseURL+"/api/v1/agent/time", nil)
	authReq.Header.Set("X-API-Key", req.APIKey)
	authResp, authErr := client.Do(authReq)
	if authErr != nil {
		// Server reachable but auth endpoint unreachable — still OK
		slog.Info("llm test: server reachable, auth check skipped", "err", authErr)
		writeJSON(w, http.StatusOK, map[string]interface{}{
			"success": true,
			"message": "服务器连接成功",
			"server":  baseURL,
		})
		return
	}
	defer authResp.Body.Close()

	if authResp.StatusCode == http.StatusUnauthorized || authResp.StatusCode == http.StatusForbidden {
		writeJSON(w, http.StatusOK, map[string]interface{}{
			"success": false,
			"error":   "API-KEY 验证失败，请检查密钥",
		})
		return
	}

	slog.Info("llm test: server connected", "server", baseURL)
	writeJSON(w, http.StatusOK, map[string]interface{}{
		"success": true,
		"message": "服务器连接成功",
		"server":  baseURL,
	})
}

// handleLLMGetConfig handles GET /api/llm/config
// Reads the current LLM section from config.yaml and returns it (with masked key).
func handleLLMGetConfig(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeJSON(w, http.StatusMethodNotAllowed, map[string]string{"error": "method not allowed"})
		return
	}

	data, err := os.ReadFile(yamlConfigPath)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "read config: " + err.Error()})
		return
	}
	var raw map[string]interface{}
	if err := yaml.Unmarshal(data, &raw); err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "parse config: " + err.Error()})
		return
	}

	var serverURL, model, apiKeyMasked string
	var configured bool
	var uplinkMode bool

	if llmRaw, ok := raw["llm"].(map[string]interface{}); ok {
		if v, ok := llmRaw["endpoint"].(string); ok && v != "" {
			serverURL = v
		}
		if v, ok := llmRaw["model"].(string); ok {
			model = v
		}
		if v, ok := llmRaw["uplink_mode"].(bool); ok {
			uplinkMode = v
		}
		if v, ok := llmRaw["api_key"].(string); ok && v != "" {
			if len(v) > 8 {
				apiKeyMasked = v[:4] + "****" + v[len(v)-4:]
			} else {
				apiKeyMasked = "****"
			}
		}
	}

	// If uplink mode, get server URL from deepshield section
	if uplinkMode {
		if dsRaw, ok := raw["deepshield"].(map[string]interface{}); ok {
			if v, ok := dsRaw["server_url"].(string); ok && v != "" {
				serverURL = v
			}
			if v, ok := dsRaw["api_key"].(string); ok && v != "" && apiKeyMasked == "" {
				if len(v) > 8 {
					apiKeyMasked = v[:4] + "****" + v[len(v)-4:]
				} else {
					apiKeyMasked = "****"
				}
			}
		}
	}
	configured = serverURL != ""

	// Also check uplink status for server-proxied LLM
	uplinkConnected := false
	uplinkURL := ""
	if uplinkManager != nil {
		status := uplinkManager.Status()
		uplinkConnected = status.Connected
		uplinkURL = status.ServerURL
	}

	writeJSON(w, http.StatusOK, map[string]interface{}{
		"url":              serverURL,
		"model":            model,
		"api_key_masked":   apiKeyMasked,
		"configured":       configured,
		"uplink_connected": uplinkConnected,
		"uplink_url":       uplinkURL,
	})
}

// handleLLMSaveConfig handles POST /api/llm/config
// Updates the llm section in config.yaml and triggers a restart.
func handleLLMSaveConfig(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeJSON(w, http.StatusMethodNotAllowed, map[string]string{"error": "method not allowed"})
		return
	}

	var req struct {
		URL    string `json:"url"`
		Model  string `json:"model"`
		APIKey string `json:"api_key"`
	}
	body, err := io.ReadAll(io.LimitReader(r.Body, 4096))
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "read body: " + err.Error()})
		return
	}
	if err := json.Unmarshal(body, &req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid JSON: " + err.Error()})
		return
	}
	if req.URL == "" || req.APIKey == "" {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "url and api_key are required"})
		return
	}

	// Read current config
	data, err := os.ReadFile(yamlConfigPath)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "read config: " + err.Error()})
		return
	}
	var raw map[string]interface{}
	if err := yaml.Unmarshal(data, &raw); err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "parse config: " + err.Error()})
		return
	}

	// Update the llm section to use uplink_mode (server proxies LLM calls)
	llmSection, _ := raw["llm"].(map[string]interface{})
	if llmSection == nil {
		llmSection = map[string]interface{}{}
	}
	llmSection["uplink_mode"] = true
	llmSection["api_key"] = req.APIKey
	// Clear direct endpoint — the server handles routing
	delete(llmSection, "endpoint")
	delete(llmSection, "model")
	raw["llm"] = llmSection

	// Set the deepshield server URL so uplink manager can connect
	dsSection, _ := raw["deepshield"].(map[string]interface{})
	if dsSection == nil {
		dsSection = map[string]interface{}{}
	}
	dsSection["enabled"] = true
	dsSection["server_url"] = req.URL // base URL e.g. http://127.0.0.1:30033
	dsSection["api_key"] = req.APIKey
	raw["deepshield"] = dsSection

	// Back up before overwriting
	backupPath := yamlConfigPath + ".bak"
	_ = os.WriteFile(backupPath, data, 0644)

	// Write back
	out, err := yaml.Marshal(raw)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "marshal config: " + err.Error()})
		return
	}
	if err := os.WriteFile(yamlConfigPath, out, 0644); err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "write config: " + err.Error()})
		return
	}

	slog.Info("llm config saved via API", "url", req.URL, "path", yamlConfigPath)
	writeJSON(w, http.StatusOK, map[string]interface{}{
		"status":  "ok",
		"message": "大模型配置已保存，系统正在重启…",
	})

	// Trigger restart so the agent picks up the new uplink_mode config
	go func() {
		time.Sleep(1 * time.Second)
		slog.Warn("requesting restart via sentinel (LLM config change)", "sentinel", restartSentinel)
		_ = os.MkdirAll(filepath.Dir(restartSentinel), 0755)
		_ = os.WriteFile(restartSentinel, []byte("llm-config-change"), 0644)
		slog.Info("exiting for restart (LLM config change)")
		os.Exit(0)
	}()
}
