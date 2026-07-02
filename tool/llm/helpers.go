package llm

// helpers.go — Shared utility functions for tool argument parsing.

import (
	"fmt"
	"strings"
	"time"
)

// ParseFlexTime parses ISO8601 or relative time strings like "-1h", "-7d", "-30m".
func ParseFlexTime(s string) time.Time {
	s = strings.TrimSpace(s)
	if s == "" {
		return time.Time{}
	}
	// Relative time like -1h, -24h, -7d
	if strings.HasPrefix(s, "-") {
		suffix := s[len(s)-1]
		numStr := s[1 : len(s)-1]
		var n float64
		fmt.Sscanf(numStr, "%f", &n)
		switch suffix {
		case 'h':
			return time.Now().Add(-time.Duration(n) * time.Hour)
		case 'd':
			return time.Now().Add(-time.Duration(n) * 24 * time.Hour)
		case 'm':
			return time.Now().Add(-time.Duration(n) * time.Minute)
		}
	}
	// Try RFC3339
	if t, err := time.Parse(time.RFC3339, s); err == nil {
		return t
	}
	// Try date only
	if t, err := time.Parse("2006-01-02", s); err == nil {
		return t
	}
	return time.Time{}
}

// IntArg extracts an integer argument from a parsed JSON args map.
func IntArg(args map[string]any, key string, def int) int {
	if v, ok := args[key].(float64); ok && v > 0 {
		return int(v)
	}
	return def
}

// StringArg extracts a string argument from a parsed JSON args map.
func StringArg(args map[string]any, key, def string) string {
	if v, ok := args[key].(string); ok && v != "" {
		return v
	}
	return def
}
