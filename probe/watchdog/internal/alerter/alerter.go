package alerter

import (
	"bytes"
	"encoding/json"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"sync"
	"time"
)

// Alert represents one alert event.
type Alert struct {
	Time    time.Time `json:"time"`
	Level   string    `json:"level"` // info / warning / error / critical
	Message string    `json:"message"`
}

// Alerter dispatches alerts to log file and optional webhook.
type Alerter struct {
	mu       sync.Mutex
	logFile  *os.File
	webhook  string
	silence  time.Duration
	lastSent map[string]time.Time // key=message, prevents spam
}

func New(logPath, webhookURL string, silence time.Duration) (*Alerter, error) {
	var f *os.File
	if logPath != "" {
		var err error
		f, err = os.OpenFile(logPath, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0644)
		if err != nil {
			return nil, fmt.Errorf("alerter: open log: %w", err)
		}
	}
	return &Alerter{
		logFile:  f,
		webhook:  webhookURL,
		silence:  silence,
		lastSent: make(map[string]time.Time),
	}, nil
}

// Send dispatches an alert. Silences duplicate messages within silence window.
func (a *Alerter) Send(level, msg string) {
	a.mu.Lock()
	defer a.mu.Unlock()

	// Silence check
	if last, ok := a.lastSent[msg]; ok && time.Since(last) < a.silence {
		return
	}
	a.lastSent[msg] = time.Now()

	alert := Alert{
		Time:    time.Now(),
		Level:   level,
		Message: msg,
	}

	// Log to file
	if a.logFile != nil {
		line := fmt.Sprintf("[%s] [%s] %s\n",
			alert.Time.Format("2006-01-02 15:04:05"), level, msg)
		a.logFile.WriteString(line)
	}

	// Structured log
	switch level {
	case "critical", "error":
		slog.Error(msg, "level", level)
	case "warning":
		slog.Warn(msg, "level", level)
	default:
		slog.Info(msg, "level", level)
	}

	// Webhook (async, best-effort)
	if a.webhook != "" {
		go a.sendWebhook(alert)
	}
}

func (a *Alerter) sendWebhook(alert Alert) {
	body, _ := json.Marshal(alert)
	resp, err := http.Post(a.webhook, "application/json", bytes.NewReader(body))
	if err != nil {
		slog.Warn("webhook send failed", "err", err)
		return
	}
	resp.Body.Close()
}

func (a *Alerter) Close() {
	if a.logFile != nil {
		a.logFile.Close()
	}
}
