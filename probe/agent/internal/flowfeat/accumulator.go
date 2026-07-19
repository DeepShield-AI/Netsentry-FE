// accumulator.go — per-flow online feature accumulator.
//
// Each active flow gets a FlowAccumulator that is updated once per packet on
// the hot path. When the flow is finalized (FIN/RST detected or idle timeout),
// the accumulator computes the full 113-feature vector and emits a FlowFeature.
//
// Memory budget per flow: ~5 KB (fixed stats) + ~8 B × packets (IAT buffer,
// capped at MaxIATSamples). At 100K concurrent flows with avg 200 pkts/flow,
// total ≈ 660 MB — well within a 128 GB probe host.

package flowfeat

import (
	"encoding/json"
	"fmt"
	"math"
	"strings"
	"time"

	"netsentry/probe/agent/pkg/model"
)

// Config for the online flow feature extractor.
type Config struct {
	Enabled       bool          // enable online extraction
	FFTTopN       int           // number of top FFT frequency features (default 10)
	MaxIATSamples int           // max IAT samples per direction per flow (default 10000)
	MaxFlows      int           // max concurrent tracked flows (0=unlimited)
	IdleTimeout   time.Duration // flush flows after this idle period (default 120s)
	TDigestComp   int           // t-digest compression factor (default 100)
}

// DefaultConfig returns a sensible default configuration.
func DefaultConfig() Config {
	return Config{
		Enabled:       false,
		FFTTopN:       10,
		MaxIATSamples: 10000,
		MaxFlows:      500000,
		IdleTimeout:   120 * time.Second,
		TDigestComp:   100,
	}
}

// PacketInfo is the minimal per-packet metadata the accumulator needs.
// Extracted from the raw frame by the dispatcher before calling Observe.
type PacketInfo struct {
	TsNs       uint64 // nanosecond timestamp
	FlowHash   uint64 // stable flow hash from capture engine
	SrcIP      string // interned source IP string
	DstIP      string // interned destination IP string
	SrcPort    uint16
	DstPort    uint16
	Protocol   uint8  // 6=TCP, 17=UDP, 1=ICMP
	IsV6       bool
	OrigLen    uint32 // original (wire) length
	PayloadLen uint32 // L7 payload length (0 for pure ACK / control)
	// TCP-specific (zero for non-TCP)
	TCPFlags   uint8
	TCPSeq     uint32
	TCPAck     uint32
	TCPWindow  uint16
	TCPHdrLen  uint8 // TCP data offset in bytes (20..60)
	HasSACK    bool
	SACKBlocks uint8 // number of SACK blocks in options
}

// TCP flag constants.
const (
	tcpFIN = 0x01
	tcpSYN = 0x02
	tcpRST = 0x04
	tcpPSH = 0x08
	tcpACK = 0x10
)

// directionState holds per-direction (upstream/downstream) statistics.
type directionState struct {
	// Counters
	pkts          uint64
	bytes         uint64
	ipBytes       uint64
	ackPkts       uint32
	pureAcks      uint32
	sackPkts      uint32
	dsackPkts     uint32
	maxSACKBlocks uint32
	dataBytes     uint64
	dataPkts      uint32
	uniqueBytes   uint64
	rexmtPkts     uint32
	rexmtBytes    uint64
	zwndProbePkts uint32
	zwndProbeBytes uint64
	pushPkts      uint32
	synPkts       uint32
	finPkts       uint32
	oooDataPkts   uint32

	// Welford online statistics
	pktSize    Welford
	iat        Welford
	control    Welford
	rtt        Welford

	// t-digest for quantiles (median, Q1, Q3)
	pktSizeTD *TDigest
	iatTD     *TDigest
	controlTD *TDigest
	rttTD     *TDigest

	// IAT sample buffer for FFT (ring buffer with cap)
	iatSamples    []float64
	iatSamplesFull bool
	iatWriteIdx   int

	// Sequence tracking for retransmission / OOO detection
	lastSeq      uint32
	expectedSeq  uint32
	seqInit      bool

	// RTT tracking: map seq → (timestamp, payloadLen)
	rttPending map[uint32]rttEntry

	// Timestamp of last packet in this direction (for IAT)
	lastTsNs uint64
}

type rttEntry struct {
	tsNs       uint64
	payloadLen uint32
}

// FlowAccumulator holds all per-flow state for online feature extraction.
type FlowAccumulator struct {
	flowHash uint64
	uid      string // generated UID

	// 5-tuple
	srcIP    string
	dstIP    string
	srcPort  uint16
	dstPort  uint16
	protocol string

	// Connection metadata
	service   string
	connState string
	history   strings.Builder

	// Timestamps
	firstTsNs uint64
	lastTsNs  uint64

	// Direction states
	up   directionState // client → server (initiator = src of first packet)
	down directionState // server → client

	// TCP state tracking
	synSeen    bool
	synAckSeen bool
	finSeen    bool
	rstSeen    bool
	dataSeen   bool

	// Bulk transfer mode tracking
	inBulkMode        bool
	bulkModeStartNs   uint64
	bulkTransitions   uint32
	timeInBulkNs      uint64
	consecutiveSameDir uint32
	lastPktDirUp      bool
	lastPktHadData    bool

	// Host pair time tracking (set externally by Manager)
	timeSinceLastConn float64

	// Whole-flow IAT samples for flow-level FFT
	flowIATSamples    []float64
	flowIATFull       bool
	flowIATWriteIdx   int
	flowLastTsNs      uint64

	// Config reference
	fftTopN       int
	maxIATSamples int
	tdigestComp   int
}

func newDirState(tdigestComp int) directionState {
	return directionState{
		pktSizeTD:  NewTDigest(tdigestComp),
		iatTD:      NewTDigest(tdigestComp),
		controlTD:  NewTDigest(tdigestComp),
		rttTD:      NewTDigest(tdigestComp),
		rttPending: make(map[uint32]rttEntry, 16),
	}
}

// NewAccumulator creates a fresh accumulator for a new flow.
func NewAccumulator(flowHash uint64, pi *PacketInfo, cfg Config) *FlowAccumulator {
	proto := "TCP"
	switch pi.Protocol {
	case 17:
		proto = "UDP"
	case 1:
		proto = "ICMP"
	case 58:
		proto = "ICMPv6"
	}
	a := &FlowAccumulator{
		flowHash:      flowHash,
		uid:           fmt.Sprintf("C%x", flowHash),
		srcIP:         pi.SrcIP,
		dstIP:         pi.DstIP,
		srcPort:       pi.SrcPort,
		dstPort:       pi.DstPort,
		protocol:      proto,
		firstTsNs:     pi.TsNs,
		lastTsNs:      pi.TsNs,
		flowLastTsNs:  pi.TsNs,
		up:            newDirState(cfg.TDigestComp),
		down:          newDirState(cfg.TDigestComp),
		fftTopN:       cfg.FFTTopN,
		maxIATSamples: cfg.MaxIATSamples,
		tdigestComp:   cfg.TDigestComp,
	}
	a.up.iatSamples = make([]float64, 0, min(256, cfg.MaxIATSamples))
	a.down.iatSamples = make([]float64, 0, min(256, cfg.MaxIATSamples))
	a.flowIATSamples = make([]float64, 0, min(256, cfg.MaxIATSamples))
	return a
}

// Observe processes a single packet and updates all accumulators.
// Called on the hot path — must be fast.
func (a *FlowAccumulator) Observe(pi *PacketInfo) {
	a.lastTsNs = pi.TsNs

	// Determine direction: upstream if src matches the flow's originator.
	isUp := (pi.SrcIP == a.srcIP && pi.SrcPort == a.srcPort)

	// Record flow-level IAT
	if a.flowLastTsNs > 0 && pi.TsNs > a.flowLastTsNs {
		iat := float64(pi.TsNs-a.flowLastTsNs) / 1e9
		a.appendFlowIAT(iat)
	}
	a.flowLastTsNs = pi.TsNs

	var ds *directionState
	if isUp {
		ds = &a.up
	} else {
		ds = &a.down
	}

	origLen := float64(pi.OrigLen)
	payloadLen := float64(pi.PayloadLen)
	controlLen := origLen - payloadLen

	// ── Basic counters ──
	ds.pkts++
	ds.bytes += uint64(pi.OrigLen)
	ds.ipBytes += uint64(pi.OrigLen) // simplified: same as OrigLen in most cases

	// ── Packet size stats ──
	ds.pktSize.Add(origLen)
	ds.pktSizeTD.Add(origLen)

	// ── Control field stats ──
	if controlLen >= 0 {
		ds.control.Add(controlLen)
		ds.controlTD.Add(controlLen)
	}

	// ── IAT ──
	if ds.lastTsNs > 0 && pi.TsNs > ds.lastTsNs {
		iat := float64(pi.TsNs-ds.lastTsNs) / 1e9
		ds.iat.Add(iat)
		ds.iatTD.Add(iat)
		a.appendDirIAT(ds, iat)
	}
	ds.lastTsNs = pi.TsNs

	// ── TCP-specific features ──
	if pi.Protocol == 6 {
		a.observeTCP(pi, ds, isUp)
	}

	// ── Bulk transfer mode tracking ──
	hasData := pi.PayloadLen > 0
	a.updateBulkMode(isUp, hasData, pi.TsNs)
}

// observeTCP updates TCP-specific counters and state.
func (a *FlowAccumulator) observeTCP(pi *PacketInfo, ds *directionState, isUp bool) {
	flags := pi.TCPFlags

	// ── Flag tracking ──
	if flags&tcpSYN != 0 {
		ds.synPkts++
		if !a.synSeen {
			a.synSeen = true
			a.appendHistory('S', isUp)
		}
		if flags&tcpACK != 0 && !a.synAckSeen {
			a.synAckSeen = true
			a.appendHistory('H', isUp) // SYN-ACK = 'h' in Zeek convention
		}
	}
	if flags&tcpFIN != 0 {
		ds.finPkts++
		if !a.finSeen {
			a.finSeen = true
			a.appendHistory('F', isUp)
		}
	}
	if flags&tcpRST != 0 {
		if !a.rstSeen {
			a.rstSeen = true
			a.appendHistory('R', isUp)
		}
	}
	if flags&tcpACK != 0 {
		ds.ackPkts++
		a.appendHistory('A', isUp)
	}
	if flags&tcpPSH != 0 && pi.PayloadLen > 0 {
		ds.pushPkts++
	}

	// ── Pure ACK detection ──
	if flags&tcpACK != 0 && pi.PayloadLen == 0 &&
		flags&(tcpSYN|tcpFIN|tcpRST) == 0 {
		ds.pureAcks++
	}

	// ── SACK tracking ──
	if pi.HasSACK {
		ds.sackPkts++
		if uint32(pi.SACKBlocks) > ds.maxSACKBlocks {
			ds.maxSACKBlocks = uint32(pi.SACKBlocks)
		}
	}

	// ── Data packet tracking ──
	if pi.PayloadLen > 0 {
		ds.dataPkts++
		ds.dataBytes += uint64(pi.PayloadLen)
		if !a.dataSeen {
			a.dataSeen = true
			a.appendHistory('D', isUp)
		}
	}

	// ── Sequence tracking for retransmission + OOO detection ──
	if pi.PayloadLen > 0 && ds.seqInit {
		seq := pi.TCPSeq
		expectedSeq := ds.expectedSeq
		endSeq := seq + uint32(pi.PayloadLen)

		if seq == expectedSeq {
			// Normal in-order data
			ds.expectedSeq = endSeq
			ds.uniqueBytes += uint64(pi.PayloadLen)
		} else if seqLT(seq, expectedSeq) {
			// Retransmission (seq < expected)
			ds.rexmtPkts++
			ds.rexmtBytes += uint64(pi.PayloadLen)
		} else {
			// Out-of-order (seq > expected)
			ds.oooDataPkts++
			ds.uniqueBytes += uint64(pi.PayloadLen)
			if seqLT(expectedSeq, endSeq) {
				ds.expectedSeq = endSeq
			}
		}
	} else if pi.PayloadLen > 0 && !ds.seqInit {
		// Initialize sequence tracking
		ds.seqInit = true
		ds.expectedSeq = pi.TCPSeq + uint32(pi.PayloadLen)
		ds.uniqueBytes += uint64(pi.PayloadLen)
	}
	if pi.PayloadLen > 0 || (flags&tcpSYN != 0) {
		ds.lastSeq = pi.TCPSeq
	}

	// ── Zero window probe detection ──
	if pi.TCPWindow == 0 && pi.PayloadLen == 1 {
		ds.zwndProbePkts++
		ds.zwndProbeBytes += uint64(pi.PayloadLen)
	}

	// ── RTT tracking: record outgoing data for ACK matching ──
	if pi.PayloadLen > 0 {
		ds.rttPending[pi.TCPSeq+uint32(pi.PayloadLen)] = rttEntry{
			tsNs:       pi.TsNs,
			payloadLen: pi.PayloadLen,
		}
		// Bound the pending map size
		if len(ds.rttPending) > 512 {
			// Evict oldest entries
			for k := range ds.rttPending {
				delete(ds.rttPending, k)
				if len(ds.rttPending) <= 256 {
					break
				}
			}
		}
	}

	// ── RTT matching: incoming ACK matches outgoing data on OTHER direction ──
	if flags&tcpACK != 0 {
		var otherDS *directionState
		if isUp {
			otherDS = &a.down
		} else {
			otherDS = &a.up
		}
		ackNum := pi.TCPAck
		if entry, ok := otherDS.rttPending[ackNum]; ok {
			if pi.TsNs > entry.tsNs {
				rttSec := float64(pi.TsNs-entry.tsNs) / 1e9
				if rttSec > 0 && rttSec < 30 { // sanity: RTT < 30s
					otherDS.rtt.Add(rttSec)
					otherDS.rttTD.Add(rttSec)
				}
			}
			delete(otherDS.rttPending, ackNum)
		}
	}
}

// updateBulkMode implements the bulk transfer state machine.
func (a *FlowAccumulator) updateBulkMode(isUp bool, hasData bool, tsNs uint64) {
	if !hasData {
		a.lastPktHadData = false
		return
	}

	if a.lastPktHadData && isUp == a.lastPktDirUp {
		a.consecutiveSameDir++
	} else {
		a.consecutiveSameDir = 1
	}
	a.lastPktDirUp = isUp
	a.lastPktHadData = true

	// Transition to bulk mode after 3 consecutive same-direction data packets.
	const bulkThreshold = 3
	wasBulk := a.inBulkMode
	if a.consecutiveSameDir >= bulkThreshold {
		a.inBulkMode = true
		if !wasBulk {
			a.bulkModeStartNs = tsNs
			a.bulkTransitions++
		}
	} else {
		a.inBulkMode = false
		if wasBulk && a.bulkModeStartNs > 0 {
			a.timeInBulkNs += tsNs - a.bulkModeStartNs
		}
	}
}

// appendHistory appends a flag character to the history string.
func (a *FlowAccumulator) appendHistory(ch byte, isUp bool) {
	if isUp {
		a.history.WriteByte(ch)
	} else {
		// Lowercase for responder direction (Zeek convention).
		a.history.WriteByte(ch + 32) // 'S'→'s', 'A'→'a', etc.
	}
}

func (a *FlowAccumulator) appendDirIAT(ds *directionState, iat float64) {
	if ds.iatSamplesFull {
		ds.iatSamples[ds.iatWriteIdx] = iat
		ds.iatWriteIdx = (ds.iatWriteIdx + 1) % a.maxIATSamples
	} else {
		ds.iatSamples = append(ds.iatSamples, iat)
		if len(ds.iatSamples) >= a.maxIATSamples {
			ds.iatSamplesFull = true
			ds.iatWriteIdx = 0
		}
	}
}

func (a *FlowAccumulator) appendFlowIAT(iat float64) {
	if a.flowIATFull {
		a.flowIATSamples[a.flowIATWriteIdx] = iat
		a.flowIATWriteIdx = (a.flowIATWriteIdx + 1) % a.maxIATSamples
	} else {
		a.flowIATSamples = append(a.flowIATSamples, iat)
		if len(a.flowIATSamples) >= a.maxIATSamples {
			a.flowIATFull = true
			a.flowIATWriteIdx = 0
		}
	}
}

// Finalize computes the full feature vector and returns a FlowFeature for
// ClickHouse insertion. Called once when the flow is closed.
func (a *FlowAccumulator) Finalize() *model.FlowFeature {
	// Finalize bulk mode
	if a.inBulkMode && a.bulkModeStartNs > 0 {
		a.timeInBulkNs += a.lastTsNs - a.bulkModeStartNs
	}

	durSec := float64(a.lastTsNs-a.firstTsNs) / 1e9

	// Detect connection state
	connState := a.detectConnState()

	// Detect service
	service := detectService(a.protocol, a.dstPort)

	// Compute FFT features for IAT sequences
	upFFT := FFTTopFeatures(a.up.iatSamples, a.fftTopN)
	downFFT := FFTTopFeatures(a.down.iatSamples, a.fftTopN)
	flowFFT := FFTTopFeatures(a.flowIATSamples, a.fftTopN)

	// Build the full JSON features object (all 113 features).
	features := a.buildFeaturesJSON(durSec, connState, service, upFFT, downFFT, flowFFT)

	ts := time.Unix(0, int64(a.firstTsNs)).UTC()
	return &model.FlowFeature{
		Timestamp:            ts,
		FlowHash:             a.flowHash,
		UID:                  a.uid,
		SrcIP:                a.srcIP,
		DstIP:                a.dstIP,
		SrcPort:              a.srcPort,
		DstPort:              a.dstPort,
		Protocol:             a.protocol,
		Service:              service,
		ConnState:            connState,
		History:              a.history.String(),
		Duration:             durSec,
		UpBytes:              a.up.bytes,
		DownBytes:            a.down.bytes,
		UpPkts:               a.up.pkts,
		DownPkts:             a.down.pkts,
		UpIatSkewness:        a.up.iat.Skewness(),
		DownIatSkewness:      a.down.iat.Skewness(),
		UpRttAvg:             a.up.rtt.Mean(),
		DownRttAvg:           a.down.rtt.Mean(),
		UpRexmtDataPkts:      a.up.rexmtPkts,
		DownRexmtDataPkts:    a.down.rexmtPkts,
		BulkTransTransitions: a.bulkTransitions,
		TimeSpentInBulk:      float64(a.timeInBulkNs) / 1e9,
		Features:             features,
		SegFile:              "online", // indicates online extraction
	}
}

// detectConnState returns a Zeek-compatible connection state string.
func (a *FlowAccumulator) detectConnState() string {
	if a.protocol != "TCP" {
		if a.up.pkts > 0 && a.down.pkts > 0 {
			return "SF"
		}
		if a.up.pkts > 0 {
			return "S0"
		}
		return "OTH"
	}
	switch {
	case a.synSeen && a.synAckSeen && a.finSeen && !a.rstSeen:
		return "SF"
	case a.synSeen && !a.synAckSeen && !a.rstSeen:
		return "S0"
	case a.synSeen && !a.synAckSeen && a.rstSeen:
		return "REJ"
	case a.synSeen && a.synAckSeen && a.rstSeen:
		if a.dataSeen {
			return "RSTO"
		}
		return "RSTR"
	case a.synSeen && a.synAckSeen && !a.finSeen && !a.rstSeen:
		return "S1"
	case !a.synSeen:
		return "OTH"
	default:
		return "OTH"
	}
}

// detectService returns a service name based on well-known ports.
func detectService(proto string, dstPort uint16) string {
	switch dstPort {
	case 80, 8080, 8000, 8888:
		return "http"
	case 443, 8443:
		return "ssl"
	case 53:
		return "dns"
	case 22:
		return "ssh"
	case 21:
		return "ftp"
	case 23:
		return "telnet"
	case 25, 587:
		return "smtp"
	case 110:
		return "pop3"
	case 143:
		return "imap"
	case 3306:
		return "mysql"
	case 5432:
		return "postgres"
	case 6379:
		return "redis"
	case 27017:
		return "mongodb"
	}
	return ""
}

// buildFeaturesJSON constructs the full JSON string matching lzprobe's conn.log
// format so downstream consumers (ML, dashboard) work unchanged.
func (a *FlowAccumulator) buildFeaturesJSON(dur float64, connState, service string,
	upFFT, downFFT, flowFFT []float64) string {

	m := map[string]any{
		"ts":          float64(a.firstTsNs) / 1e9,
		"uid":         a.uid,
		"up_ip":       a.srcIP,
		"up_port":     a.srcPort,
		"down_ip":     a.dstIP,
		"down_port":   a.dstPort,
		"proto":       strings.ToLower(a.protocol),
		"service":     orDash(service),
		"duration":    dur,
		"up_bytes":    a.up.bytes,
		"down_bytes":  a.down.bytes,
		"conn_state":  connState,
		"missed_bytes": 0,
		"history":     a.history.String(),
		"up_pkts":     a.up.pkts,
		"up_ip_bytes": a.up.ipBytes,
		"down_pkts":   a.down.pkts,
		"down_ip_bytes": a.down.ipBytes,
		"ip_proto":    a.protoNum(),

		// Upstream packet size stats
		"up_pkt_count":      a.up.pktSize.N,
		"up_total_bytes":    a.up.bytes,
		"up_min_size":       a.up.pktSize.Min,
		"up_max_size":       a.up.pktSize.Max,
		"up_avg_size":       a.up.pktSize.Mean(),
		"up_median_size":    a.up.pktSizeTD.Quantile(0.5),
		"up_first_quartile": a.up.pktSizeTD.Quantile(0.25),
		"up_third_quartile": a.up.pktSizeTD.Quantile(0.75),
		"up_size_skewness":  a.up.pktSize.Skewness(),
		"up_size_kurtosis":  a.up.pktSize.Kurtosis(),

		// Upstream IAT stats
		"up_min_iat":             a.up.iat.Min,
		"up_max_iat":             a.up.iat.Max,
		"up_avg_iat":             a.up.iat.Mean(),
		"up_median_iat":          a.up.iatTD.Quantile(0.5),
		"up_first_quartile_iat":  a.up.iatTD.Quantile(0.25),
		"up_third_quartile_iat":  a.up.iatTD.Quantile(0.75),
		"up_iat_skewness":        a.up.iat.Skewness(),
		"up_iat_kurtosis":        a.up.iat.Kurtosis(),
		"up_iat_fft_features":    upFFT,

		// Downstream packet size stats
		"down_pkt_count":      a.down.pktSize.N,
		"down_total_bytes":    a.down.bytes,
		"down_min_size":       a.down.pktSize.Min,
		"down_max_size":       a.down.pktSize.Max,
		"down_avg_size":       a.down.pktSize.Mean(),
		"down_median_size":    a.down.pktSizeTD.Quantile(0.5),
		"down_first_quartile": a.down.pktSizeTD.Quantile(0.25),
		"down_third_quartile": a.down.pktSizeTD.Quantile(0.75),
		"down_size_skewness":  a.down.pktSize.Skewness(),
		"down_size_kurtosis":  a.down.pktSize.Kurtosis(),

		// Downstream IAT stats
		"down_min_iat":             a.down.iat.Min,
		"down_max_iat":             a.down.iat.Max,
		"down_avg_iat":             a.down.iat.Mean(),
		"down_median_iat":          a.down.iatTD.Quantile(0.5),
		"down_first_quartile_iat":  a.down.iatTD.Quantile(0.25),
		"down_third_quartile_iat":  a.down.iatTD.Quantile(0.75),
		"down_iat_skewness":        a.down.iat.Skewness(),
		"down_iat_kurtosis":        a.down.iat.Kurtosis(),
		"down_iat_fft_features":    downFFT,

		// Upstream control field stats
		"up_control_pkt_count":      a.up.control.N,
		"up_control_total_bytes":    uint64(a.up.control.Mean() * float64(a.up.control.N)),
		"up_control_min_size":       a.up.control.Min,
		"up_control_max_size":       a.up.control.Max,
		"up_control_avg_size":       a.up.control.Mean(),
		"up_control_median_size":    a.up.controlTD.Quantile(0.5),
		"up_control_first_quartile": a.up.controlTD.Quantile(0.25),
		"up_control_third_quartile": a.up.controlTD.Quantile(0.75),
		"up_control_skewness":       a.up.control.Skewness(),
		"up_control_kurtosis":       a.up.control.Kurtosis(),

		// Downstream control field stats
		"down_control_pkt_count":      a.down.control.N,
		"down_control_total_bytes":    uint64(a.down.control.Mean() * float64(a.down.control.N)),
		"down_control_min_size":       a.down.control.Min,
		"down_control_max_size":       a.down.control.Max,
		"down_control_avg_size":       a.down.control.Mean(),
		"down_control_median_size":    a.down.controlTD.Quantile(0.5),
		"down_control_first_quartile": a.down.controlTD.Quantile(0.25),
		"down_control_third_quartile": a.down.controlTD.Quantile(0.75),
		"down_control_skewness":       a.down.control.Skewness(),
		"down_control_kurtosis":       a.down.control.Kurtosis(),

		// Upstream RTT stats
		"up_rtt_samples":         a.up.rtt.N,
		"up_rtt_min":             a.up.rtt.Min,
		"up_rtt_max":             a.up.rtt.Max,
		"up_rtt_avg":             a.up.rtt.Mean(),
		"up_rtt_median":          a.up.rttTD.Quantile(0.5),
		"up_rtt_first_quartile":  a.up.rttTD.Quantile(0.25),
		"up_rtt_third_quartile":  a.up.rttTD.Quantile(0.75),
		"up_rtt_skewness":        a.up.rtt.Skewness(),
		"up_rtt_kurtosis":        a.up.rtt.Kurtosis(),

		// Downstream RTT stats
		"down_rtt_samples":         a.down.rtt.N,
		"down_rtt_min":             a.down.rtt.Min,
		"down_rtt_max":             a.down.rtt.Max,
		"down_rtt_avg":             a.down.rtt.Mean(),
		"down_rtt_median":          a.down.rttTD.Quantile(0.5),
		"down_rtt_first_quartile":  a.down.rttTD.Quantile(0.25),
		"down_rtt_third_quartile":  a.down.rttTD.Quantile(0.75),
		"down_rtt_skewness":        a.down.rtt.Skewness(),
		"down_rtt_kurtosis":        a.down.rtt.Kurtosis(),

		// TCP features
		"up_ack_pkts":           a.up.ackPkts,
		"down_ack_pkts":         a.down.ackPkts,
		"up_pure_acks":          a.up.pureAcks,
		"down_pure_acks":        a.down.pureAcks,
		"up_sack_pkts":          a.up.sackPkts,
		"down_sack_pkts":        a.down.sackPkts,
		"up_dsack_pkts":         a.up.dsackPkts,
		"down_dsack_pkts":       a.down.dsackPkts,
		"up_max_sack_blks":      a.up.maxSACKBlocks,
		"down_max_sack_blks":    a.down.maxSACKBlocks,
		"up_actual_data_pkts":   a.up.dataPkts,
		"down_actual_data_pkts": a.down.dataPkts,
		"up_actual_data_bytes":  a.up.dataBytes,
		"down_actual_data_bytes": a.down.dataBytes,
		"up_unique_bytes":       a.up.uniqueBytes,
		"down_unique_bytes":     a.down.uniqueBytes,
		"up_rexmt_data_pkts":    a.up.rexmtPkts,
		"down_rexmt_data_pkts":  a.down.rexmtPkts,
		"up_rexmt_data_bytes":   a.up.rexmtBytes,
		"down_rexmt_data_bytes": a.down.rexmtBytes,
		"up_zwnd_probe_pkts":    a.up.zwndProbePkts,
		"down_zwnd_probe_pkts":  a.down.zwndProbePkts,
		"up_zwnd_probe_bytes":   a.up.zwndProbeBytes,
		"down_zwnd_probe_bytes": a.down.zwndProbeBytes,
		"up_pushed_data_pkts":   a.up.pushPkts,
		"down_pushed_data_pkts": a.down.pushPkts,
		"up_syn_pkts":           a.up.synPkts,
		"down_syn_pkts":         a.down.synPkts,
		"up_fin_pkts":           a.up.finPkts,
		"down_fin_pkts":         a.down.finPkts,
		"up_out_of_order_pkts":  a.up.oooDataPkts,
		"down_out_of_order_pkts": a.down.oooDataPkts,

		// Flow-level features
		"time_since_last_conn":   a.timeSinceLastConn,
		"bulk_trans_transitions": a.bulkTransitions,
		"time_spent_in_bulk":     float64(a.timeInBulkNs) / 1e9,
		"flow_iat_fft_features":  flowFFT,
	}

	b, _ := json.Marshal(m)
	return string(b)
}

func (a *FlowAccumulator) protoNum() uint8 {
	switch a.protocol {
	case "TCP":
		return 6
	case "UDP":
		return 17
	case "ICMP":
		return 1
	case "ICMPv6":
		return 58
	}
	return 0
}

// IsClosed returns true if the flow has terminated (FIN or RST seen for TCP,
// or any criterion indicating the flow is done).
func (a *FlowAccumulator) IsClosed() bool {
	if a.protocol != "TCP" {
		return false // UDP/ICMP flows use idle timeout only
	}
	return a.finSeen || a.rstSeen
}

// LastSeenNs returns the timestamp of the most recent packet.
func (a *FlowAccumulator) LastSeenNs() uint64 { return a.lastTsNs }

func orDash(s string) string {
	if s == "" {
		return "-"
	}
	return s
}

// seqLT returns true if a < b in TCP sequence number space (wrapping).
func seqLT(a, b uint32) bool {
	return int32(a-b) < 0
}

func min(a, b int) int {
	if a < b {
		return a
	}
	return b
}

// NaN-safe helpers for JSON.
func sanitize(f float64) float64 {
	if math.IsNaN(f) || math.IsInf(f, 0) {
		return 0
	}
	return f
}
