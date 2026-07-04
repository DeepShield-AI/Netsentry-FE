package main

import (
	"encoding/json"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"sync"
	"time"
)

// ───── Token Usage Audit ─────────────────────────────────────────────────────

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
}

// UserSummary aggregates token usage per user.
type UserSummary struct {
	Username    string `json:"username"`
	Requests    int    `json:"requests"`
	TotalTokens int    `json:"total_tokens"`
}

// AuditStats aggregates token usage over time.
type AuditStats struct {
	TotalRequests   int           `json:"total_requests"`
	TotalPrompt     int           `json:"total_prompt_tokens"`
	TotalCompletion int           `json:"total_completion_tokens"`
	TotalTokens     int           `json:"total_tokens"`
	APIKeyDisplay   string        `json:"api_key_display"`
	ByUser          []UserSummary `json:"by_user"`
	Entries         []AuditEntry  `json:"entries"`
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
	entry := AuditEntry{
		Timestamp:        time.Now(),
		Username:         username,
		APIKeyPrefix:     maskAPIKey(apiKey),
		Question:         question,
		Rounds:           rounds,
		PromptTokens:     promptTokens,
		CompletionTokens: completionTokens,
		TotalTokens:      totalTokens,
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

// handleChatAudit serves GET /api/chat/audit — returns token usage stats.
// Optional query: ?user=xxx to filter by username.
func handleChatAudit(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}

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
		us, ok := userMap[e.Username]
		if !ok {
			us = &UserSummary{Username: e.Username}
			userMap[e.Username] = us
		}
		us.Requests++
		us.TotalTokens += e.TotalTokens
		if e.APIKeyPrefix != "" {
			lastKey = e.APIKeyPrefix
		}
	}
	for _, us := range userMap {
		stats.ByUser = append(stats.ByUser, *us)
	}
	stats.APIKeyDisplay = lastKey

	// Return last 50 entries for display
	if len(entries) > 50 {
		entries = entries[len(entries)-50:]
	}
	stats.Entries = entries

	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(stats)
}
