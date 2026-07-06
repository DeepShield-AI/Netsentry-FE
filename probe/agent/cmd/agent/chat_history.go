package main

import (
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"sync"
)

// Chat history storage: simple JSON files per user in a data directory.

var (
	chatHistoryDir  string
	chatHistoryOnce sync.Once
)

func getChatHistoryDir() string {
	chatHistoryOnce.Do(func() {
		chatHistoryDir = filepath.Join(os.TempDir(), "netsentry-chat-history")
		os.MkdirAll(chatHistoryDir, 0755)
	})
	return chatHistoryDir
}

// SetChatHistoryDir allows overriding the history storage path.
func SetChatHistoryDir(dir string) {
	chatHistoryDir = dir
	os.MkdirAll(chatHistoryDir, 0755)
}

type chatHistoryMessage struct {
	Role          string `json:"role"`
	Content       string `json:"content"`
	ThinkingSteps []struct {
		Text string `json:"text"`
		Type string `json:"type"`
	} `json:"thinkingSteps,omitempty"`
}

type chatSession struct {
	ID       string               `json:"id"`
	Title    string               `json:"title"`
	Messages []chatHistoryMessage `json:"messages"`
	Updated  int64                `json:"updated"`
}

type userHistory struct {
	Username string        `json:"username"`
	Sessions []chatSession `json:"sessions"`
}

func userHistoryPath(username string) string {
	return filepath.Join(getChatHistoryDir(), username+".json")
}

func loadUserHistory(username string) (*userHistory, error) {
	path := userHistoryPath(username)
	data, err := os.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			return &userHistory{Username: username, Sessions: []chatSession{}}, nil
		}
		return nil, err
	}
	var h userHistory
	if err := json.Unmarshal(data, &h); err != nil {
		return &userHistory{Username: username, Sessions: []chatSession{}}, nil
	}
	return &h, nil
}

func saveUserHistory(h *userHistory) error {
	data, err := json.Marshal(h)
	if err != nil {
		return err
	}
	return os.WriteFile(userHistoryPath(h.Username), data, 0644)
}

// handleChatHistory handles GET/POST/DELETE for /api/chat/history?user=xxx
func handleChatHistory(w http.ResponseWriter, r *http.Request) {
	username := r.URL.Query().Get("user")
	if username == "" {
		username = "default"
	}

	switch r.Method {
	case http.MethodGet:
		// Load user history
		h, err := loadUserHistory(username)
		if err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
			return
		}
		writeJSON(w, http.StatusOK, h)

	case http.MethodPost:
		// Save/update user history
		var req struct {
			Sessions []chatSession `json:"sessions"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid JSON: " + err.Error()})
			return
		}
		h := &userHistory{Username: username, Sessions: req.Sessions}
		if err := saveUserHistory(h); err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
			return
		}
		writeJSON(w, http.StatusOK, map[string]string{"status": "ok"})

	case http.MethodDelete:
		// Clear user history
		sessionID := r.URL.Query().Get("session")
		if sessionID == "" {
			// Delete all
			os.Remove(userHistoryPath(username))
			writeJSON(w, http.StatusOK, map[string]string{"status": "cleared"})
		} else {
			// Delete specific session
			h, _ := loadUserHistory(username)
			filtered := make([]chatSession, 0)
			for _, s := range h.Sessions {
				if s.ID != sessionID {
					filtered = append(filtered, s)
				}
			}
			h.Sessions = filtered
			saveUserHistory(h)
			writeJSON(w, http.StatusOK, map[string]string{"status": "deleted"})
		}

	default:
		writeJSON(w, http.StatusMethodNotAllowed, map[string]string{"error": "method not allowed"})
	}
}
