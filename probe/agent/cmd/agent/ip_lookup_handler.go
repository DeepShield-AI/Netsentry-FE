package main

import (
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"strings"
	"sync"
	"time"
)

// ── IP Lookup handler ─────────────────────────────────────────────
//
// GET /api/ip/lookup?ip=1.2.3.4
//
// Returns geolocation + ISP + AS info for a public IP address.
// Results are cached in-memory (up to 2000 entries, TTL 1h).
// Uses the free ip-api.com JSON endpoint (no key required, 45 req/min).

type ipInfo struct {
	IP          string `json:"ip"`
	Country     string `json:"country"`
	CountryCode string `json:"country_code"`
	Region      string `json:"region"`
	City        string `json:"city"`
	Lat         float64 `json:"lat"`
	Lon         float64 `json:"lon"`
	ISP         string `json:"isp"`
	Org         string `json:"org"`
	AS          string `json:"as"`
	ASName      string `json:"as_name"`
	Reverse     string `json:"reverse"`
	IsPrivate   bool   `json:"is_private"`
	Timezone    string `json:"timezone"`
	Cached      bool   `json:"cached"`
}

type ipCacheEntry struct {
	info    ipInfo
	fetched time.Time
}

var (
	ipCache   = make(map[string]ipCacheEntry)
	ipCacheMu sync.RWMutex
	ipCacheMax = 2000
	ipCacheTTL = 1 * time.Hour
	ipClient   = &http.Client{Timeout: 5 * time.Second}
)

func ipLookupHandler(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	ip := strings.TrimSpace(r.URL.Query().Get("ip"))
	if ip == "" {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "missing ?ip= parameter"})
		return
	}

	// Strip ::ffff: prefix
	ip = strings.TrimPrefix(ip, "::ffff:")

	// Check private IP
	parsed := net.ParseIP(ip)
	if parsed == nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid IP address"})
		return
	}
	if isPrivate(parsed) {
		info := ipInfo{
			IP:        ip,
			IsPrivate: true,
			Org:       classifyPrivateIP(ip),
		}
		writeJSON(w, http.StatusOK, info)
		return
	}

	// Check cache
	ipCacheMu.RLock()
	entry, ok := ipCache[ip]
	ipCacheMu.RUnlock()
	if ok && time.Since(entry.fetched) < ipCacheTTL {
		info := entry.info
		info.Cached = true
		writeJSON(w, http.StatusOK, info)
		return
	}

	// Fetch from ip-api.com
	info, err := fetchIPInfo(ip)
	if err != nil {
		slog.Warn("ip-api lookup failed", "ip", ip, "err", err)
		writeJSON(w, http.StatusBadGateway, map[string]string{"error": "upstream lookup failed: " + err.Error()})
		return
	}

	// Store in cache
	ipCacheMu.Lock()
	if len(ipCache) >= ipCacheMax {
		// Evict oldest entry
		var oldestKey string
		var oldestTime time.Time
		for k, v := range ipCache {
			if oldestKey == "" || v.fetched.Before(oldestTime) {
				oldestKey = k
				oldestTime = v.fetched
			}
		}
		delete(ipCache, oldestKey)
	}
	ipCache[ip] = ipCacheEntry{info: info, fetched: time.Now()}
	ipCacheMu.Unlock()

	writeJSON(w, http.StatusOK, info)
}

func fetchIPInfo(ip string) (ipInfo, error) {
	url := fmt.Sprintf("http://ip-api.com/json/%s?fields=status,message,country,countryCode,regionName,city,lat,lon,timezone,isp,org,as,asname,reverse,query", ip)
	resp, err := ipClient.Get(url)
	if err != nil {
		return ipInfo{}, err
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, 8192))
	if err != nil {
		return ipInfo{}, err
	}

	var raw struct {
		Status      string  `json:"status"`
		Message     string  `json:"message"`
		Country     string  `json:"country"`
		CountryCode string  `json:"countryCode"`
		RegionName  string  `json:"regionName"`
		City        string  `json:"city"`
		Lat         float64 `json:"lat"`
		Lon         float64 `json:"lon"`
		Timezone    string  `json:"timezone"`
		ISP         string  `json:"isp"`
		Org         string  `json:"org"`
		AS          string  `json:"as"`
		ASName      string  `json:"asname"`
		Reverse     string  `json:"reverse"`
		Query       string  `json:"query"`
	}
	if err := json.Unmarshal(body, &raw); err != nil {
		return ipInfo{}, fmt.Errorf("json decode: %w", err)
	}
	if raw.Status != "success" {
		return ipInfo{}, fmt.Errorf("ip-api: %s", raw.Message)
	}

	return ipInfo{
		IP:          ip,
		Country:     raw.Country,
		CountryCode: raw.CountryCode,
		Region:      raw.RegionName,
		City:        raw.City,
		Lat:         raw.Lat,
		Lon:         raw.Lon,
		ISP:         raw.ISP,
		Org:         raw.Org,
		AS:          raw.AS,
		ASName:      raw.ASName,
		Reverse:     raw.Reverse,
		Timezone:    raw.Timezone,
	}, nil
}

func isPrivate(ip net.IP) bool {
	privateRanges := []string{
		"10.0.0.0/8",
		"172.16.0.0/12",
		"192.168.0.0/16",
		"127.0.0.0/8",
		"169.254.0.0/16",
		"fc00::/7",
		"fe80::/10",
		"::1/128",
	}
	for _, cidr := range privateRanges {
		_, network, _ := net.ParseCIDR(cidr)
		if network.Contains(ip) {
			return true
		}
	}
	return false
}

func classifyPrivateIP(ip string) string {
	if strings.HasPrefix(ip, "10.") {
		return "内网 (10.0.0.0/8)"
	}
	if strings.HasPrefix(ip, "172.") {
		return "内网 (172.16.0.0/12)"
	}
	if strings.HasPrefix(ip, "192.168.") {
		return "内网 (192.168.0.0/16)"
	}
	if strings.HasPrefix(ip, "127.") {
		return "本机回环 (127.0.0.0/8)"
	}
	if strings.HasPrefix(ip, "169.254.") {
		return "链路本地 (169.254.0.0/16)"
	}
	return "私有地址"
}
