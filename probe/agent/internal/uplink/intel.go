package uplink

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"
)

// IntelLookupResult is the result of a single indicator lookup from the server.
type IntelLookupResult struct {
	Indicator  string `json:"indicator"`
	Found      bool   `json:"found"`
	Type       string `json:"type"`
	Source     string `json:"source,omitempty"`
	Severity   string `json:"severity,omitempty"`
	Tags       string `json:"tags,omitempty"`
	Confidence int    `json:"confidence,omitempty"`
}

// IntelLookupResponse is the full response from POST /api/v1/intel/lookup.
type IntelLookupResponse struct {
	Results    []IntelLookupResult `json:"results"`
	TokensUsed int                `json:"tokens_used"`
	Timestamp  string             `json:"timestamp"`
}

// IntelLookup queries the server for threat intelligence on multiple indicators.
// Each indicator consumes 1 token on the server side.
func (c *Client) IntelLookup(ctx context.Context, indicators []string, iocType string) (*IntelLookupResponse, error) {
	if len(indicators) == 0 {
		return &IntelLookupResponse{}, nil
	}

	payload := map[string]any{
		"indicators": indicators,
		"type":       iocType,
	}
	body, err := json.Marshal(payload)
	if err != nil {
		return nil, fmt.Errorf("marshal: %w", err)
	}

	reqURL := c.cfg.ServerURL + "/api/v1/intel/lookup"
	req, err := http.NewRequestWithContext(ctx, "POST", reqURL, bytes.NewReader(body))
	if err != nil {
		return nil, fmt.Errorf("new request: %w", err)
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-Api-Key", c.cfg.APIKey)
	req.Header.Set("X-Agent-ID", fmt.Sprintf("%d", c.cfg.AgentID))
	req.Header.Set("X-Org-ID", fmt.Sprintf("%d", c.cfg.OrgID))

	resp, err := c.http.Do(req)
	if err != nil {
		return nil, fmt.Errorf("http do: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode >= 300 {
		respBody, _ := io.ReadAll(resp.Body)
		return nil, fmt.Errorf("server returned %d: %s", resp.StatusCode, string(respBody))
	}

	var result IntelLookupResponse
	if err := json.NewDecoder(resp.Body).Decode(&result); err != nil {
		return nil, fmt.Errorf("decode response: %w", err)
	}
	return &result, nil
}

// IntelLookupIP queries the server for a single IP's threat intelligence.
// Consumes 1 token.
func (c *Client) IntelLookupIP(ctx context.Context, ip string) (*IntelLookupResult, int, error) {
	reqURL := c.cfg.ServerURL + "/api/v1/intel/ip?q=" + url.QueryEscape(strings.TrimSpace(ip))
	return c.singleLookup(ctx, reqURL)
}

// IntelLookupDomain queries the server for a single domain's threat intelligence.
// Consumes 1 token.
func (c *Client) IntelLookupDomain(ctx context.Context, domain string) (*IntelLookupResult, int, error) {
	reqURL := c.cfg.ServerURL + "/api/v1/intel/domain?q=" + url.QueryEscape(strings.TrimSpace(domain))
	return c.singleLookup(ctx, reqURL)
}

func (c *Client) singleLookup(ctx context.Context, reqURL string) (*IntelLookupResult, int, error) {
	if ctx == nil {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
	}

	req, err := http.NewRequestWithContext(ctx, "GET", reqURL, nil)
	if err != nil {
		return nil, 0, fmt.Errorf("new request: %w", err)
	}
	req.Header.Set("X-Api-Key", c.cfg.APIKey)
	req.Header.Set("X-Agent-ID", fmt.Sprintf("%d", c.cfg.AgentID))
	req.Header.Set("X-Org-ID", fmt.Sprintf("%d", c.cfg.OrgID))

	resp, err := c.http.Do(req)
	if err != nil {
		return nil, 0, fmt.Errorf("http do: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode >= 300 {
		respBody, _ := io.ReadAll(resp.Body)
		return nil, 0, fmt.Errorf("server returned %d: %s", resp.StatusCode, string(respBody))
	}

	var out struct {
		Result     IntelLookupResult `json:"result"`
		TokensUsed int               `json:"tokens_used"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&out); err != nil {
		return nil, 0, fmt.Errorf("decode: %w", err)
	}
	return &out.Result, out.TokensUsed, nil
}
