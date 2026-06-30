package ml

// client.go — ML inference client for the probe agent.
//
// Connects to the siteguard-ml service (Python FastAPI + ONNX Runtime) via
// HTTP/JSON. Sends flow feature vectors and receives classification labels +
// confidence scores. Results are injected into flow records.
//
// The ML server exposes a simple REST API:
//   POST /v1/infer
//   {
//     "features": [
//       {"flow_hash": 12345, "vector": [0.1, 0.2, ...], "metadata": {...}}
//     ]
//   }
//   →
//   {
//     "results": [
//       {"flow_hash": 12345, "label": "web_browsing", "confidence": 0.95}
//     ]
//   }
//
// Batch inference is supported to amortize the round-trip cost.
// The client is nil-safe: when not configured, all calls are no-ops.

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"net/http"
	"sync"
	"time"
)

// FeatureVector is a single flow's feature representation sent to the ML server.
type FeatureVector struct {
	FlowHash uint64             `json:"flow_hash"`
	Vector   []float64          `json:"vector"`
	Metadata map[string]any     `json:"metadata,omitempty"`
}

// InferenceResult is the classification result for a single flow.
type InferenceResult struct {
	FlowHash   uint64  `json:"flow_hash"`
	Label      string  `json:"label"`
	Confidence float64 `json:"confidence"`
	ModelVer   string  `json:"model_version,omitempty"`
}

// inferRequest is the JSON body sent to the ML server.
type inferRequest struct {
	Features []FeatureVector `json:"features"`
}

// inferResponse is the JSON body received from the ML server.
type inferResponse struct {
	Results []InferenceResult `json:"results"`
	Model   string            `json:"model,omitempty"`
}

// Client is the ML inference HTTP client. Nil-safe.
type Client struct {
	endpoint   string
	httpClient *http.Client
	timeout    time.Duration
	batchSize  int
	logger     *slog.Logger

	mu       sync.Mutex
	pending  []FeatureVector
	flushing bool
}

// Config holds ML client configuration.
type Config struct {
	Endpoint  string        // e.g. "http://127.0.0.1:8500"
	Timeout   time.Duration // per-request timeout (default 5s)
	BatchSize int           // max features per batch (default 64)
	Logger    *slog.Logger
}

// NewClient creates an ML inference client. Returns nil if endpoint is empty
// (disabled).
func NewClient(cfg Config) *Client {
	if cfg.Endpoint == "" {
		return nil
	}
	if cfg.Timeout <= 0 {
		cfg.Timeout = 5 * time.Second
	}
	if cfg.BatchSize <= 0 {
		cfg.BatchSize = 64
	}
	if cfg.Logger == nil {
		cfg.Logger = slog.Default()
	}
	return &Client{
		endpoint:   cfg.Endpoint,
		httpClient: &http.Client{Timeout: cfg.Timeout},
		timeout:    cfg.Timeout,
		batchSize:  cfg.BatchSize,
		logger:     cfg.Logger,
	}
}

// Submit queues a feature vector for batch inference. When the batch reaches
// BatchSize, a flush is triggered automatically. The result is delivered via
// the callback (called asynchronously).
func (c *Client) Submit(fv FeatureVector, callback func(InferenceResult)) {
	if c == nil {
		return
	}

	c.mu.Lock()
	c.pending = append(c.pending, fv)
	shouldFlush := len(c.pending) >= c.batchSize
	c.mu.Unlock()

	if shouldFlush {
		go c.Flush(callback)
	}
}

// Flush sends all pending feature vectors to the ML server and invokes the
// callback for each result.
func (c *Client) Flush(callback func(InferenceResult)) {
	if c == nil {
		return
	}

	c.mu.Lock()
	if c.flushing || len(c.pending) == 0 {
		c.mu.Unlock()
		return
	}
	c.flushing = true
	batch := c.pending
	c.pending = nil
	c.mu.Unlock()

	defer func() {
		c.mu.Lock()
		c.flushing = false
		c.mu.Unlock()
	}()

	results, err := c.infer(context.Background(), batch)
	if err != nil {
		c.logger.Warn("ml inference failed", "err", err, "batch_size", len(batch))
		return
	}

	if callback != nil {
		for _, r := range results {
			callback(r)
		}
	}
}

// InferSync sends a single feature vector synchronously and returns the result.
func (c *Client) InferSync(ctx context.Context, fv FeatureVector) (InferenceResult, error) {
	if c == nil {
		return InferenceResult{}, fmt.Errorf("ml client not configured")
	}
	results, err := c.infer(ctx, []FeatureVector{fv})
	if err != nil {
		return InferenceResult{}, err
	}
	if len(results) == 0 {
		return InferenceResult{}, fmt.Errorf("no results returned")
	}
	return results[0], nil
}

// infer sends a batch to the ML server and returns the results.
func (c *Client) infer(ctx context.Context, features []FeatureVector) ([]InferenceResult, error) {
	body, err := json.Marshal(inferRequest{Features: features})
	if err != nil {
		return nil, fmt.Errorf("marshal request: %w", err)
	}

	req, err := http.NewRequestWithContext(ctx, "POST", c.endpoint+"/v1/infer", bytes.NewReader(body))
	if err != nil {
		return nil, fmt.Errorf("create request: %w", err)
	}
	req.Header.Set("Content-Type", "application/json")

	resp, err := c.httpClient.Do(req)
	if err != nil {
		return nil, fmt.Errorf("http request: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("ml server returned %d", resp.StatusCode)
	}

	var inferResp inferResponse
	if err := json.NewDecoder(resp.Body).Decode(&inferResp); err != nil {
		return nil, fmt.Errorf("decode response: %w", err)
	}

	return inferResp.Results, nil
}

// HealthCheck pings the ML server to verify connectivity.
func (c *Client) HealthCheck(ctx context.Context) error {
	if c == nil {
		return fmt.Errorf("ml client not configured")
	}
	req, err := http.NewRequestWithContext(ctx, "GET", c.endpoint+"/health", nil)
	if err != nil {
		return err
	}
	resp, err := c.httpClient.Do(req)
	if err != nil {
		return err
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("ml health check: status %d", resp.StatusCode)
	}
	return nil
}

// PendingCount returns the number of queued feature vectors awaiting inference.
func (c *Client) PendingCount() int {
	if c == nil {
		return 0
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	return len(c.pending)
}
