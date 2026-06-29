package uplink

import (
	"context"
	"fmt"
	"log/slog"
	"sync"
	"time"
)

// FlowSummary is the aggregated representation of multiple raw flows sharing
// the same group key. Uploaded as table "flow_summaries" to the server.
type FlowSummary struct {
	WindowStart time.Time `json:"window_start"`
	WindowEnd   time.Time `json:"window_end"`
	SrcIP       string    `json:"src_ip"`
	DstIP       string    `json:"dst_ip"`
	DstPort     uint16    `json:"dst_port"`
	Protocol    string    `json:"protocol"`
	// Aggregated metrics
	TotalBytes   uint64 `json:"total_bytes"`
	TotalPackets uint64 `json:"total_packets"`
	FlowCount    uint32 `json:"flow_count"`
	MaxDuration  uint32 `json:"max_duration_ms"`
	// Top app info
	TopAppProto    string `json:"top_app_proto,omitempty"`
	TopHost        string `json:"top_host,omitempty"`
	TopSessionType string `json:"top_session_type,omitempty"`
	// Risk summary
	MaxNdpiRisk uint64 `json:"max_ndpi_risk"`
	HasAlert    bool   `json:"has_alert"`
}

// flowKey is the aggregation group key.
type flowKey struct {
	SrcIP    string
	DstIP    string
	DstPort  uint16
	Protocol string
}

// flowAccum accumulates metrics for a single flow key.
type flowAccum struct {
	totalBytes   uint64
	totalPackets uint64
	flowCount    uint32
	maxDuration  uint32
	maxNdpiRisk  uint64
	topApp       string
	topHost      string
	topSession   string
}

// Aggregator collects raw flow rows, aggregates them over a time window,
// and emits FlowSummary rows to the Batcher.
type Aggregator struct {
	mu       sync.Mutex
	window   time.Duration
	buckets  map[flowKey]*flowAccum
	batcher  *Batcher
	windowStart time.Time
}

// NewAggregator creates a flow aggregator with the given window duration.
func NewAggregator(window time.Duration, batcher *Batcher) *Aggregator {
	if window <= 0 {
		window = 5 * time.Minute
	}
	return &Aggregator{
		window:      window,
		buckets:     make(map[flowKey]*flowAccum),
		batcher:     batcher,
		windowStart: time.Now().Truncate(window),
	}
}

// AddFlow ingests a raw flow row (as map from MarshalRow) into the aggregator.
func (a *Aggregator) AddFlow(row map[string]any) {
	if row == nil {
		return
	}
	key := flowKey{
		SrcIP:    stringField(row, "five_tuple", "src_ip"),
		DstIP:    stringField(row, "five_tuple", "dst_ip"),
		DstPort:  uint16Field(row, "five_tuple", "dst_port"),
		Protocol: stringField(row, "five_tuple", "protocol"),
	}
	// If five_tuple is flattened to a JSON string, fall back to top-level fields
	if key.SrcIP == "" {
		key.SrcIP = topStringField(row, "src_ip")
		key.DstIP = topStringField(row, "dst_ip")
		key.DstPort = topUint16Field(row, "dst_port")
		key.Protocol = topStringField(row, "protocol")
	}

	a.mu.Lock()
	defer a.mu.Unlock()

	acc, ok := a.buckets[key]
	if !ok {
		acc = &flowAccum{}
		a.buckets[key] = acc
	}

	acc.flowCount++
	acc.totalBytes += uint64Field(row, "bytes_count")
	acc.totalPackets += uint64Field(row, "packet_count")
	if dur := uint32Field(row, "duration_ms"); dur > acc.maxDuration {
		acc.maxDuration = dur
	}
	if risk := uint64Field(row, "ndpi_risk"); risk > acc.maxNdpiRisk {
		acc.maxNdpiRisk = risk
	}
	if app := topStringField(row, "app_proto"); app != "" {
		acc.topApp = app
	}
	if host := topStringField(row, "host"); host != "" {
		acc.topHost = host
	}
	if st := topStringField(row, "session_type"); st != "" {
		acc.topSession = st
	}
}

// Run starts the periodic flush loop for the aggregator.
func (a *Aggregator) Run(ctx context.Context) {
	ticker := time.NewTicker(a.window)
	defer ticker.Stop()

	for {
		select {
		case <-ctx.Done():
			a.Flush()
			return
		case <-ticker.C:
			a.Flush()
		}
	}
}

// Flush emits all accumulated summaries to the batcher and resets.
func (a *Aggregator) Flush() {
	a.mu.Lock()
	buckets := a.buckets
	windowStart := a.windowStart
	a.buckets = make(map[flowKey]*flowAccum)
	a.windowStart = time.Now().Truncate(a.window)
	a.mu.Unlock()

	if len(buckets) == 0 {
		return
	}

	windowEnd := windowStart.Add(a.window)
	count := 0

	for key, acc := range buckets {
		summary := FlowSummary{
			WindowStart:    windowStart,
			WindowEnd:      windowEnd,
			SrcIP:          key.SrcIP,
			DstIP:          key.DstIP,
			DstPort:        key.DstPort,
			Protocol:       key.Protocol,
			TotalBytes:     acc.totalBytes,
			TotalPackets:   acc.totalPackets,
			FlowCount:      acc.flowCount,
			MaxDuration:    acc.maxDuration,
			TopAppProto:    acc.topApp,
			TopHost:        acc.topHost,
			TopSessionType: acc.topSession,
			MaxNdpiRisk:    acc.maxNdpiRisk,
		}
		if a.batcher != nil {
			a.batcher.Push("flow_summaries", MarshalRow(summary))
			count++
		}
	}

	slog.Info("uplink: aggregator flushed",
		"summaries", count,
		"window_start", windowStart.Format(time.RFC3339),
		"unique_flows", len(buckets))
}

// Stats returns the current aggregation state for status display.
func (a *Aggregator) Stats() (bucketCount int, windowStart time.Time) {
	a.mu.Lock()
	defer a.mu.Unlock()
	return len(a.buckets), a.windowStart
}

// --- field extraction helpers ---

func stringField(row map[string]any, outer, inner string) string {
	if m, ok := row[outer].(map[string]any); ok {
		if v, ok := m[inner].(string); ok {
			return v
		}
	}
	return ""
}

func topStringField(row map[string]any, key string) string {
	if v, ok := row[key].(string); ok {
		return v
	}
	return ""
}

func topUint16Field(row map[string]any, key string) uint16 {
	switch v := row[key].(type) {
	case float64:
		return uint16(v)
	case int:
		return uint16(v)
	}
	return 0
}

func uint16Field(row map[string]any, outer, inner string) uint16 {
	if m, ok := row[outer].(map[string]any); ok {
		switch v := m[inner].(type) {
		case float64:
			return uint16(v)
		case int:
			return uint16(v)
		}
	}
	return 0
}

func uint64Field(row map[string]any, key string) uint64 {
	switch v := row[key].(type) {
	case float64:
		return uint64(v)
	case int:
		return uint64(v)
	case int64:
		return uint64(v)
	}
	return 0
}

func uint32Field(row map[string]any, key string) uint32 {
	switch v := row[key].(type) {
	case float64:
		return uint32(v)
	case int:
		return uint32(v)
	}
	return 0
}

// Ensure Aggregator is not accidentally used with format string.
var _ fmt.Stringer = (*Aggregator)(nil)

func (a *Aggregator) String() string {
	n, start := a.Stats()
	return fmt.Sprintf("Aggregator(buckets=%d, window_start=%s)", n, start.Format(time.RFC3339))
}
