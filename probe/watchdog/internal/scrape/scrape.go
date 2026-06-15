// Package scrape fetches agent pipeline and store stats via HTTP,
// providing the watchdog with capture/agent metrics for health persistence.
package scrape

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"time"
)

// AgentStats is the merged result of /stats + /store/stats scrape.
type AgentStats struct {
	OK bool // false if agent is unreachable

	// Pipeline stats (from /stats)
	Packets          uint64  `json:"packets"`
	Bytes            uint64  `json:"bytes"`
	Flows            uint64  `json:"flows"`
	ParseErrors      uint64  `json:"parse_errors"`
	AlertsEmitted    uint64  `json:"alerts_emitted"`
	CaptureRxPackets uint64  `json:"capture_rx_packets"`
	CaptureRxBytes   uint64  `json:"capture_rx_bytes"`
	CaptureIpcPushed uint64  `json:"capture_ipc_pushed"`
	CaptureIpcDrops  uint64  `json:"capture_ipc_drops"`
	CaptureFlowCount uint64  `json:"capture_flow_count"`
	IpcDropRate      float64 `json:"ipc_drop_rate"`

	// Resilience counters (from /stats, forwarded from capture heartbeat)
	WorkerRestarts   uint64 `json:"worker_restarts,omitempty"`
	WorkerStalls     uint64 `json:"worker_stalls,omitempty"`
	IfaceDownSeconds uint64 `json:"iface_down_seconds,omitempty"`
	PcapSkipped      uint64 `json:"pcap_skipped,omitempty"`
	IpcBackpressure  uint64 `json:"ipc_backpressure,omitempty"`
	FlowEvictions    uint64 `json:"flow_evictions,omitempty"`

	// Store stats (from /store/stats)
	StorePushed    uint64 `json:"store_pushed"`
	StoreDropped   uint64 `json:"store_dropped"`
	StoreInserted  uint64 `json:"store_inserted"`
	StoreBatchFail uint64 `json:"store_batch_fail"`
}

// Scraper periodically fetches agent stats.
type Scraper struct {
	baseURL string
	client  *http.Client
}

// New creates a Scraper targeting the given agent base URL (e.g. "http://127.0.0.1:7080").
func New(agentBaseURL string) *Scraper {
	return &Scraper{
		baseURL: agentBaseURL,
		client:  &http.Client{Timeout: 3 * time.Second},
	}
}

// Fetch scrapes /stats and /store/stats from the agent. Returns AgentStats
// with OK=false if the agent is unreachable.
func (s *Scraper) Fetch(ctx context.Context) AgentStats {
	var as AgentStats

	// Scrape /stats
	pipelineStats, err := s.getJSON(ctx, s.baseURL+"/stats")
	if err != nil {
		return as // OK=false
	}

	// Scrape /store/stats
	storeStats, err := s.getJSON(ctx, s.baseURL+"/store/stats")
	if err != nil {
		// Agent alive but store endpoint failed — still partially ok
		as.OK = true
		s.parsePipeline(&as, pipelineStats)
		return as
	}

	as.OK = true
	s.parsePipeline(&as, pipelineStats)
	s.parseStore(&as, storeStats)
	return as
}

func (s *Scraper) getJSON(ctx context.Context, url string) (map[string]any, error) {
	req, err := http.NewRequestWithContext(ctx, "GET", url, nil)
	if err != nil {
		return nil, err
	}
	resp, err := s.client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 400 {
		return nil, fmt.Errorf("HTTP %d", resp.StatusCode)
	}
	var m map[string]any
	if err := json.NewDecoder(resp.Body).Decode(&m); err != nil {
		return nil, err
	}
	return m, nil
}

func (s *Scraper) parsePipeline(as *AgentStats, m map[string]any) {
	as.Packets = jsonUint64(m, "packets")
	as.Bytes = jsonUint64(m, "bytes")
	as.Flows = jsonUint64(m, "flows")
	as.ParseErrors = jsonUint64(m, "parse_errors")
	as.AlertsEmitted = jsonUint64(m, "alerts_emitted")
	as.CaptureRxPackets = jsonUint64(m, "capture_rx_packets")
	as.CaptureRxBytes = jsonUint64(m, "capture_rx_bytes")
	as.CaptureIpcPushed = jsonUint64(m, "capture_ipc_pushed")
	as.CaptureIpcDrops = jsonUint64(m, "capture_ipc_drops")
	as.CaptureFlowCount = jsonUint64(m, "capture_flow_count")
	as.IpcDropRate = jsonFloat64(m, "ipc_drop_rate")
	as.WorkerRestarts = jsonUint64(m, "worker_restarts")
	as.WorkerStalls = jsonUint64(m, "worker_stalls")
	as.IfaceDownSeconds = jsonUint64(m, "iface_down_seconds")
	as.PcapSkipped = jsonUint64(m, "pcap_skipped")
	as.IpcBackpressure = jsonUint64(m, "ipc_backpressure")
	as.FlowEvictions = jsonUint64(m, "flow_evictions")
}

func (s *Scraper) parseStore(as *AgentStats, m map[string]any) {
	as.StorePushed = jsonUint64(m, "pushed")
	as.StoreDropped = jsonUint64(m, "dropped")
	as.StoreInserted = jsonUint64(m, "inserted")
	as.StoreBatchFail = jsonUint64(m, "batch_fail")
}

func jsonUint64(m map[string]any, key string) uint64 {
	v, ok := m[key]
	if !ok {
		return 0
	}
	switch n := v.(type) {
	case float64:
		return uint64(n)
	case json.Number:
		i, _ := n.Int64()
		return uint64(i)
	default:
		return 0
	}
}

func jsonFloat64(m map[string]any, key string) float64 {
	v, ok := m[key]
	if !ok {
		return 0
	}
	switch n := v.(type) {
	case float64:
		return n
	case json.Number:
		f, _ := n.Float64()
		return f
	default:
		return 0
	}
}
