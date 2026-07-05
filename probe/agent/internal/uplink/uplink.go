// Package uplink implements the SiteGuard → DeepShield Server data forwarding
// layer. It provides:
//
//   - Client: an HTTP client that sends batched probe data to /api/v1/probe/data
//   - Batcher: per-table accumulation with periodic flush
//   - TeeStore: a store.Store wrapper that writes to both the local ClickHouse
//     store and the uplink batcher (the "tee" pattern)
//   - Heartbeat: periodic registration + heartbeat + config sync
//
// The uplink is designed to be failure-tolerant: if the server is unreachable,
// failed batches are persisted to a disk-backed WAL (Write-Ahead Log) and
// retried with exponential backoff. Backpressure is applied when in-memory
// pending rows or WAL entries exceed configured limits, dropping new rows to
// prevent OOM. The local ClickHouse store remains the source of truth; the
// uplink is a best-effort mirror for central visibility.
package uplink

import (
	"bytes"
	"compress/gzip"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"sync/atomic"
	"time"
)

// Config controls the uplink HTTP client behaviour.
type Config struct {
	ServerURL string // e.g. "http://172.19.108.186:30417"
	APIKey    string // X-Api-Key header value
	AgentID   uint32 // allocated by the server at registration
	OrgID     uint16 // org scope (defaults to 1)
	ProbeID   string // local probe identifier

	// Batching
	BatchRows     int           // max rows per table before flush (default 500)
	FlushInterval time.Duration // max time between flushes (default 5s)

	// HTTP
	Timeout time.Duration // per-request timeout (default 10s)

	// Compression: gzip the request body to save bandwidth.
	Gzip bool
}

// Client sends probe data batches to the DeepShield Server.
type Client struct {
	cfg            Config
	http           *http.Client
	sent           atomic.Uint64
	failed         atomic.Uint64
	totalBytesSent atomic.Uint64
	lastSentBytes  atomic.Uint64
}

// NewClient creates an HTTP uplink client. The URL should include the scheme
// and port but no path (the path is appended per endpoint).
func NewClient(cfg Config) *Client {
	if cfg.Timeout <= 0 {
		cfg.Timeout = 10 * time.Second
	}
	if cfg.FlushInterval <= 0 {
		cfg.FlushInterval = 5 * time.Second
	}
	if cfg.BatchRows <= 0 {
		cfg.BatchRows = 500
	}
	return &Client{
		cfg:  cfg,
		http: &http.Client{Timeout: cfg.Timeout},
	}
}

// probeDataPayload is the JSON body sent to /api/v1/probe/data.
type probeDataPayload struct {
	AgentID uint32                      `json:"agent_id"`
	OrgID   uint16                      `json:"org_id"`
	ProbeID string                      `json:"probe_id"`
	Tables  map[string][]map[string]any `json:"tables"`
}

// SendProbeData posts a batch of table→rows to the server's /api/v1/probe/data.
// Each table's rows are JSON objects keyed by column name. The server creates
// tables lazily based on the first batch.
func (c *Client) SendProbeData(ctx context.Context, tables map[string][]map[string]any) error {
	if len(tables) == 0 {
		return nil
	}

	payload := probeDataPayload{
		AgentID: c.cfg.AgentID,
		OrgID:   c.cfg.OrgID,
		ProbeID: c.cfg.ProbeID,
		Tables:  tables,
	}

	body, err := json.Marshal(payload)
	if err != nil {
		return fmt.Errorf("marshal payload: %w", err)
	}

	url := c.cfg.ServerURL + "/api/v1/probe/data"

	var bodyReader io.Reader = bytes.NewReader(body)
	actualLen := len(body)
	if c.cfg.Gzip {
		var gz bytes.Buffer
		gw := gzip.NewWriter(&gz)
		if _, err := gw.Write(body); err != nil {
			return fmt.Errorf("gzip write: %w", err)
		}
		if err := gw.Close(); err != nil {
			return fmt.Errorf("gzip close: %w", err)
		}
		bodyReader = &gz
		actualLen = gz.Len()
	}

	req, err := http.NewRequestWithContext(ctx, "POST", url, bodyReader)
	if err != nil {
		return fmt.Errorf("new request: %w", err)
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-Api-Key", c.cfg.APIKey)
	if c.cfg.Gzip {
		req.Header.Set("Content-Encoding", "gzip")
	}

	resp, err := c.http.Do(req)
	if err != nil {
		c.failed.Add(1)
		return fmt.Errorf("http do: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode >= 300 {
		c.failed.Add(1)
		respBody, _ := io.ReadAll(resp.Body)
		return fmt.Errorf("server returned %d: %s", resp.StatusCode, string(respBody))
	}

	c.sent.Add(1)
	c.lastSentBytes.Store(uint64(actualLen))
	c.totalBytesSent.Add(uint64(actualLen))
	return nil
}

// Sent returns the number of successful probe data uploads.
func (c *Client) Sent() uint64 { return c.sent.Load() }

// Failed returns the number of failed upload attempts.
func (c *Client) Failed() uint64 { return c.failed.Load() }

// TotalBytesSent returns the total bytes sent across all successful uploads.
func (c *Client) TotalBytesSent() uint64 { return c.totalBytesSent.Load() }

// LastSentBytes returns the bytes sent in the most recent successful upload.
func (c *Client) LastSentBytes() uint64 { return c.lastSentBytes.Load() }

// SetAgentID updates the agent ID after registration.
func (c *Client) SetAgentID(id uint32) {
	c.cfg.AgentID = id
}
