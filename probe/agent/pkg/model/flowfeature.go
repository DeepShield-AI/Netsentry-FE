package model

import "time"

// FlowFeature is one connection's rich feature vector produced by the lzprobe
// flow-feature extractor (probe/flowfeat/) over stored full-traffic PCAP
// segments. The agent's flowfeat worker parses lzprobe's conn.log NDJSON,
// computes the capture-compatible FlowHash from the 5-tuple, and pushes one
// FlowFeature per connection into the flow_features ClickHouse table.
//
// High-value scalar features are promoted to typed fields for querying; the
// complete lzprobe conn record (size/IAT/RTT distributions, FFT, TCP-flag
// stats, …) is preserved verbatim in Features as a JSON string so the schema
// stays stable as the feature set evolves and ML consumers get the full vector.
type FlowFeature struct {
	Timestamp time.Time `json:"timestamp"`
	FlowHash  uint64    `json:"flow_hash"`
	UID       string    `json:"uid"`

	// 5-tuple. SrcIP/SrcPort are the upstream (originator) endpoint, DstIP/
	// DstPort the downstream (responder) endpoint, per lzprobe's convention.
	SrcIP    string `json:"src_ip"`
	DstIP    string `json:"dst_ip"`
	SrcPort  uint16 `json:"src_port"`
	DstPort  uint16 `json:"dst_port"`
	Protocol string `json:"protocol"`

	Service   string  `json:"service"`
	ConnState string  `json:"conn_state"`
	History   string  `json:"history"`
	Duration  float64 `json:"duration"`
	UpBytes   uint64  `json:"up_bytes"`
	DownBytes uint64  `json:"down_bytes"`
	UpPkts    uint64  `json:"up_pkts"`
	DownPkts  uint64  `json:"down_pkts"`

	// Promoted statistical features (queryable columns).
	UpIatSkewness        float64 `json:"up_iat_skewness"`
	DownIatSkewness      float64 `json:"down_iat_skewness"`
	UpRttAvg             float64 `json:"up_rtt_avg"`
	DownRttAvg           float64 `json:"down_rtt_avg"`
	UpRexmtDataPkts      uint32  `json:"up_rexmt_data_pkts"`
	DownRexmtDataPkts    uint32  `json:"down_rexmt_data_pkts"`
	BulkTransTransitions uint32  `json:"bulk_trans_transitions"`
	TimeSpentInBulk      float64 `json:"time_spent_in_bulk"`

	// Features is the raw lzprobe conn.log JSON object for this connection.
	Features string `json:"features"`
	// SegFile is the source PCAP segment basename (provenance).
	SegFile string `json:"seg_file"`
}
