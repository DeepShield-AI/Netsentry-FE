// Package logging provides structured logging with daily rotation.
// Logs are written to: <log_dir>/YYYY-MM-DD/<component>-HHMMSS.log
// A new file is created each day (or on process restart).
package logging

import (
	"fmt"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

// Logger wraps slog with file rotation.
type Logger struct {
	mu       sync.Mutex
	logDir   string
	component string
	curDate  string
	file     *os.File
}

// Setup initializes the global slog logger with daily file rotation.
// component: "agent", "watchdog", "capture", etc.
// Returns a cleanup function to close the log file.
func Setup(logDir, component, level string) (cleanup func(), err error) {
	l, err := newLogger(logDir, component)
	if err != nil {
		return nil, err
	}

	// Parse level
	var lvl slog.Level
	switch strings.ToLower(level) {
	case "debug":
		lvl = slog.LevelDebug
	case "warn", "warning":
		lvl = slog.LevelWarn
	case "error":
		lvl = slog.LevelError
	default:
		lvl = slog.LevelInfo
	}

	handler := slog.NewJSONHandler(io.MultiWriter(l, os.Stderr), &slog.HandlerOptions{
		Level: lvl,
	})
	slog.SetDefault(slog.New(handler))

	return func() { l.Close() }, nil
}

func newLogger(logDir, component string) (*Logger, error) {
	l := &Logger{
		logDir:    logDir,
		component: component,
	}
	if err := l.rotate(); err != nil {
		return nil, err
	}
	return l, nil
}

// Write implements io.Writer for slog output.
func (l *Logger) Write(p []byte) (n int, err error) {
	l.mu.Lock()
	defer l.mu.Unlock()

	today := time.Now().Format("2006-01-02")
	if today != l.curDate {
		// Day changed, rotate
		if err := l.rotateUnlocked(); err != nil {
			// fallback: keep writing to old file
			_ = err
		}
	}
	if l.file == nil {
		return 0, fmt.Errorf("log file not open")
	}
	return l.file.Write(p)
}

func (l *Logger) rotate() error {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.rotateUnlocked()
}

func (l *Logger) rotateUnlocked() error {
	if l.file != nil {
		l.file.Close()
		l.file = nil
	}

	now := time.Now()
	l.curDate = now.Format("2006-01-02")

	// Create daily directory
	dayDir := filepath.Join(l.logDir, l.curDate)
	if err := os.MkdirAll(dayDir, 0755); err != nil {
		return fmt.Errorf("logging: mkdir %s: %w", dayDir, err)
	}

	// File name: component-HHMMSS.log
	filename := fmt.Sprintf("%s-%s.log", l.component, now.Format("150405"))
	path := filepath.Join(dayDir, filename)

	f, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0644)
	if err != nil {
		return fmt.Errorf("logging: open %s: %w", path, err)
	}
	l.file = f
	return nil
}

// Close closes the underlying log file.
func (l *Logger) Close() {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.file != nil {
		l.file.Close()
		l.file = nil
	}
}

// LogPath returns the current log file path (for diagnostic output).
func (l *Logger) LogPath() string {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.file != nil {
		return l.file.Name()
	}
	return ""
}
