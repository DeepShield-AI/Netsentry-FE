package feature

import (
	"strings"
	"time"

	"netsentry/probe/agent/pkg/model"
)

// HTTPFeature is the compact representation of an HTTP session.
type HTTPFeature struct {
	Timestamp   time.Time `json:"timestamp"`
	ClientIP    string    `json:"client_ip"`
	ServerIP    string    `json:"server_ip"`
	DstPort     uint16    `json:"dst_port"`
	Host        string    `json:"host,omitempty"`
	Method      string    `json:"method,omitempty"`
	Path        string    `json:"path,omitempty"`
	StatusCode  int       `json:"status_code,omitempty"`
	ContentType string    `json:"content_type,omitempty"`
	Direction   string    `json:"direction,omitempty"`

	// Enriched features
	UACategory  string  `json:"ua_category"`              // browser/bot/cli/library/empty/unknown
	PathDepth   int     `json:"path_depth"`               // number of / segments
	PathLen     int     `json:"path_len"`
	HasQuery    bool    `json:"has_query,omitempty"`       // path contains ?
	IsAPI       bool    `json:"is_api,omitempty"`          // path starts with /api/
	IsSuspPath  bool    `json:"is_susp_path,omitempty"`    // common attack patterns
	NonStdPort  bool    `json:"non_std_port,omitempty"`    // HTTP on port != 80/8080/443
	TLD         string  `json:"tld,omitempty"`
	SecondLD    string  `json:"second_ld,omitempty"`
	PathEntropy float64 `json:"path_entropy,omitempty"`    // high entropy paths (encoded payloads)
}

// ExtractHTTP produces an HTTPFeature from an HTTP model.Session.
func ExtractHTTP(s *model.Session) *HTTPFeature {
	if s == nil {
		return nil
	}

	host := strings.ToLower(s.Host)
	labels := strings.Split(host, ".")
	tld := ""
	sld := host
	if len(labels) >= 2 {
		tld = labels[len(labels)-1]
		sld = labels[len(labels)-2]
	}

	path := s.Path
	pathParts := strings.Split(strings.Trim(path, "/"), "/")
	pathDepth := 0
	if path != "" && path != "/" {
		pathDepth = len(pathParts)
	}

	port := s.FiveTuple.DstPort

	f := &HTTPFeature{
		Timestamp:   s.Timestamp,
		ClientIP:    s.FiveTuple.SrcIP,
		ServerIP:    s.FiveTuple.DstIP,
		DstPort:     port,
		Host:        host,
		Method:      s.Method,
		Path:        truncStr(path, 256),
		StatusCode:  s.StatusCode,
		ContentType: s.ContentType,
		Direction:   s.Direction,

		UACategory: classifyUA(s.UserAgent),
		PathDepth:  pathDepth,
		PathLen:    len(path),
		HasQuery:   strings.Contains(path, "?"),
		IsAPI:      strings.HasPrefix(strings.ToLower(path), "/api/"),
		IsSuspPath: isSuspiciousPath(path),
		NonStdPort: port != 80 && port != 443 && port != 8080 && port != 8443,
		TLD:        tld,
		SecondLD:   sld,
	}

	// High entropy in path can indicate encoded payloads/exploits
	if len(path) > 20 {
		f.PathEntropy = shannonEntropy(path)
	}

	return f
}

// classifyUA categorizes a User-Agent string into broad classes.
func classifyUA(ua string) string {
	if ua == "" {
		return "empty"
	}

	lower := strings.ToLower(ua)

	// Common browsers
	for _, sig := range []string{"mozilla/", "chrome/", "safari/", "firefox/", "edge/", "opera/"} {
		if strings.Contains(lower, sig) {
			return "browser"
		}
	}

	// Bots / crawlers
	for _, sig := range []string{"bot", "crawler", "spider", "slurp", "googlebot", "bingbot", "baiduspider"} {
		if strings.Contains(lower, sig) {
			return "bot"
		}
	}

	// CLI tools
	for _, sig := range []string{"curl/", "wget/", "httpie/", "powershell/"} {
		if strings.Contains(lower, sig) {
			return "cli"
		}
	}

	// HTTP libraries
	for _, sig := range []string{"python-", "java/", "go-http-client", "axios/", "node-fetch", "okhttp/", "libcurl"} {
		if strings.Contains(lower, sig) {
			return "library"
		}
	}

	return "unknown"
}

// isSuspiciousPath checks for common web attack path patterns.
func isSuspiciousPath(path string) bool {
	lower := strings.ToLower(path)

	// Path traversal
	if strings.Contains(lower, "..") || strings.Contains(lower, "%2e%2e") {
		return true
	}

	// Common attack targets
	suspPatterns := []string{
		"/wp-admin", "/wp-login", "/.env", "/phpmyadmin",
		"/admin/config", "/actuator", "/debug/", "/console",
		"/shell", "/cmd", "/exec", "/.git/",
		"/etc/passwd", "/proc/self",
		"<script", "javascript:", "onerror=",
		"union+select", "union%20select",
		"' or ", "1=1", "sleep(",
	}

	for _, p := range suspPatterns {
		if strings.Contains(lower, p) {
			return true
		}
	}

	return false
}

// truncStr truncates a string to maxLen characters.
func truncStr(s string, maxLen int) string {
	if len(s) <= maxLen {
		return s
	}
	return s[:maxLen]
}
