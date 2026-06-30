package ml

// worker.go — Background batch flusher for the ML inference client.
//
// Runs a ticker that periodically flushes pending feature vectors to the ML
// server, even if BatchSize hasn't been reached. This ensures low-traffic
// probes still get inference results in a timely manner.

import (
	"context"
	"time"
)

// RunFlusher starts a background goroutine that periodically flushes pending
// features to the ML server. Calls callback for each result. Blocks until
// ctx is cancelled.
func (c *Client) RunFlusher(ctx context.Context, interval time.Duration, callback func(InferenceResult)) {
	if c == nil || interval <= 0 {
		return
	}
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			// Final flush on shutdown.
			c.Flush(callback)
			return
		case <-ticker.C:
			c.Flush(callback)
		}
	}
}
