package main

import (
	"encoding/json"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"sync"
	"time"
)

// ───── Token Usage Audit ─────────────────────────────────────────────────────

// Token pricing — pushed from DeepShield-Server via heartbeat.
// Default: 10x DeepSeek base rate (input ¥10/M, output ¥20/M).
var (
	priceInputPerToken  = 0.00001 // ¥ per input token
	priceOutputPerToken = 0.00002 // ¥ per output token
	pricingMultiplier   = 10
	pricingBaseInputM   = 1.0
	pricingBaseOutputM  = 2.0
	pricingBaseCacheM   = 0.1
)

// SetPricing configures token pricing from the config file.
// multiplier: how many times over the base rate (e.g. 100)
// baseInputPerM / baseOutputPerM: provider base rate in ¥ per million tokens
func SetPricing(multiplier int, baseInputPerM, baseOutputPerM, baseCacheHitPerM float64) {
	if multiplier <= 0 {
		multiplier = 100
	}
	if baseInputPerM <= 0 {
		baseInputPerM = 1.0
	}
	if baseOutputPerM <= 0 {
		baseOutputPerM = 2.0
	}
	if baseCacheHitPerM <= 0 {
		baseCacheHitPerM = 0.1
	}
	pricingMultiplier = multiplier
	pricingBaseInputM = baseInputPerM
	pricingBaseOutputM = baseOutputPerM
	pricingBaseCacheM = baseCacheHitPerM
	// price per token = (base_per_M * multiplier) / 1_000_000
	priceInputPerToken = (baseInputPerM * float64(multiplier)) / 1_000_000
	priceOutputPerToken = (baseOutputPerM * float64(multiplier)) / 1_000_000
}

// CalcCost returns cost in ¥ for a given prompt/completion token count.
func CalcCost(promptTokens, completionTokens int) float64 {
	return float64(promptTokens)*priceInputPerToken + float64(completionTokens)*priceOutputPerToken
}

// AuditEntry records a single chat request's token consumption.
type AuditEntry struct {
	Timestamp        time.Time `json:"timestamp"`
	Username         string    `json:"username"`
	APIKeyPrefix     string    `json:"api_key_prefix"`
	Question         string    `json:"question"`
	Rounds           int       `json:"rounds"`
	PromptTokens     int       `json:"prompt_tokens"`
	CompletionTokens int       `json:"completion_tokens"`
	TotalTokens      int       `json:"total_tokens"`
	CostYuan         float64   `json:"cost_yuan"`
}

// UserSummary aggregates token usage per user.
type UserSummary struct {
	Username    string  `json:"username"`
	Requests    int     `json:"requests"`
	TotalTokens int     `json:"total_tokens"`
	CostYuan    float64 `json:"cost_yuan"`
}

// AuditStats aggregates token usage over time.
type AuditStats struct {
	TotalRequests   int           `json:"total_requests"`
	TotalPrompt     int           `json:"total_prompt_tokens"`
	TotalCompletion int           `json:"total_completion_tokens"`
	TotalTokens     int           `json:"total_tokens"`
	TotalCostYuan   float64       `json:"total_cost_yuan"`
	APIKeyDisplay   string        `json:"api_key_display"`
	Pricing         PricingInfo   `json:"pricing"`
	ByUser          []UserSummary `json:"by_user"`
	Entries         []AuditEntry  `json:"entries"`
}

// PricingInfo exposes the current pricing model.
type PricingInfo struct {
	InputPricePerMillion  float64 `json:"input_price_per_million"`
	OutputPricePerMillion float64 `json:"output_price_per_million"`
	Currency              string  `json:"currency"`
	Multiplier            int     `json:"multiplier_vs_deepseek"`
}

var (
	auditMu      sync.Mutex
	auditEntries []AuditEntry
	auditDir     string
)

// SetAuditDir sets the directory where audit logs are persisted.
func SetAuditDir(dir string) {
	auditDir = dir
	os.MkdirAll(dir, 0755)
	// Load existing entries
	loadAuditEntries()
}

func loadAuditEntries() {
	path := filepath.Join(auditDir, "token_audit.json")
	data, err := os.ReadFile(path)
	if err != nil {
		return
	}
	auditMu.Lock()
	defer auditMu.Unlock()
	json.Unmarshal(data, &auditEntries)
	// Recalculate cost for entries that have zero cost (legacy or pricing was unset).
	for i := range auditEntries {
		if auditEntries[i].CostYuan == 0 && auditEntries[i].TotalTokens > 0 {
			auditEntries[i].CostYuan = CalcCost(auditEntries[i].PromptTokens, auditEntries[i].CompletionTokens)
		}
	}
}

func saveAuditEntries() {
	if auditDir == "" {
		return
	}
	path := filepath.Join(auditDir, "token_audit.json")
	auditMu.Lock()
	data, _ := json.Marshal(auditEntries)
	auditMu.Unlock()
	os.WriteFile(path, data, 0644)
}

// maskAPIKey returns a display-safe version: show first 8 + last 4 chars.
func maskAPIKey(key string) string {
	if len(key) <= 12 {
		if len(key) > 4 {
			return key[:2] + "****" + key[len(key)-4:]
		}
		return "****"
	}
	return key[:8] + "****" + key[len(key)-4:]
}

// RecordTokenUsage appends a new audit entry.
func RecordTokenUsage(username, apiKey, question string, rounds, promptTokens, completionTokens, totalTokens int) {
	cost := CalcCost(promptTokens, completionTokens)
	entry := AuditEntry{
		Timestamp:        time.Now(),
		Username:         username,
		APIKeyPrefix:     maskAPIKey(apiKey),
		Question:         question,
		Rounds:           rounds,
		PromptTokens:     promptTokens,
		CompletionTokens: completionTokens,
		TotalTokens:      totalTokens,
		CostYuan:         cost,
	}
	auditMu.Lock()
	auditEntries = append(auditEntries, entry)
	// Keep last 1000 entries in memory
	if len(auditEntries) > 1000 {
		auditEntries = auditEntries[len(auditEntries)-1000:]
	}
	auditMu.Unlock()
	go saveAuditEntries()
	slog.Info("token audit", "user", username, "key", entry.APIKeyPrefix, "prompt", promptTokens, "completion", completionTokens, "total", totalTokens, "rounds", rounds)
}

// refreshPricingFromServer fetches the latest pricing from DeepShield-Server
// so the dashboard always shows current pricing on page refresh.
func refreshPricingFromServer() {
	if uplinkManager == nil {
		return
	}
	p, err := uplinkManager.FetchPricing()
	if err != nil {
		// Non-fatal: fall back to cached pricing from last heartbeat.
		return
	}
	if p.Multiplier > 0 {
		SetPricing(p.Multiplier, p.BaseInputPerM, p.BaseOutputPerM, p.BaseCacheHitPerM)
	}
}

// handleChatAudit serves GET /api/chat/audit — returns token usage stats.
// Optional query: ?user=xxx to filter by username.
func handleChatAudit(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	// Pull fresh pricing from server so admin changes are immediately visible.
	refreshPricingFromServer()

	filterUser := r.URL.Query().Get("user")

	auditMu.Lock()
	all := make([]AuditEntry, len(auditEntries))
	copy(all, auditEntries)
	auditMu.Unlock()

	// Filter by user if specified
	var entries []AuditEntry
	if filterUser != "" {
		for _, e := range all {
			if e.Username == filterUser {
				entries = append(entries, e)
			}
		}
	} else {
		entries = all
	}

	// Compute aggregates and per-user breakdown
	stats := AuditStats{
		TotalRequests: len(entries),
	}
	userMap := make(map[string]*UserSummary)
	var lastKey string
	for _, e := range entries {
		stats.TotalPrompt += e.PromptTokens
		stats.TotalCompletion += e.CompletionTokens
		stats.TotalTokens += e.TotalTokens
		stats.TotalCostYuan += e.CostYuan
		us, ok := userMap[e.Username]
		if !ok {
			us = &UserSummary{Username: e.Username}
			userMap[e.Username] = us
		}
		us.Requests++
		us.TotalTokens += e.TotalTokens
		us.CostYuan += e.CostYuan
		if e.APIKeyPrefix != "" {
			lastKey = e.APIKeyPrefix
		}
	}
	for _, us := range userMap {
		stats.ByUser = append(stats.ByUser, *us)
	}
	stats.APIKeyDisplay = lastKey
	stats.Pricing = PricingInfo{
		InputPricePerMillion:  pricingBaseInputM * float64(pricingMultiplier),
		OutputPricePerMillion: pricingBaseOutputM * float64(pricingMultiplier),
		Currency:              "CNY",
		Multiplier:            pricingMultiplier,
	}

	// Return last 50 entries for display
	if len(entries) > 50 {
		entries = entries[len(entries)-50:]
	}
	stats.Entries = entries

	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(stats)
}

// handleChatPricing serves GET /api/chat/pricing — returns current token pricing.
func handleChatPricing(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	// Pull fresh pricing from server.
	refreshPricingFromServer()
	inputPerM := pricingBaseInputM * float64(pricingMultiplier)
	outputPerM := pricingBaseOutputM * float64(pricingMultiplier)
	pricing := map[string]any{
		"pricing": PricingInfo{
			InputPricePerMillion:  inputPerM,
			OutputPricePerMillion: outputPerM,
			Currency:              "CNY",
			Multiplier:            pricingMultiplier,
		},
		"description": fmt.Sprintf("Token 定价 = DeepSeek 原始价格 × %d", pricingMultiplier),
		"base_reference": map[string]any{
			"provider":              "DeepSeek-V3",
			"input_per_million":     pricingBaseInputM,
			"output_per_million":    pricingBaseOutputM,
			"cache_hit_per_million": pricingBaseCacheM,
		},
		"our_rate": map[string]any{
			"input_per_million":  inputPerM,
			"output_per_million": outputPerM,
			"input_per_token":    priceInputPerToken,
			"output_per_token":   priceOutputPerToken,
		},
		"examples": []map[string]any{
			{"scenario": "简单查询 (1轮, ~2K tokens)", "estimated_cost_yuan": CalcCost(1500, 500)},
			{"scenario": "多轮工具调用 (4轮, ~8K tokens)", "estimated_cost_yuan": CalcCost(6000, 2000)},
			{"scenario": "深度分析 (8轮, ~20K tokens)", "estimated_cost_yuan": CalcCost(15000, 5000)},
		},
	}
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(pricing)
}
