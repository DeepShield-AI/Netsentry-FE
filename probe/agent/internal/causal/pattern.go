package causal

// pattern.go — Causal chain pattern matching (Causal-P4).
//
// A pattern is a sequence of transaction types connected by expected rule IDs.
// The matcher traverses the causal DAG from a root node and checks if the
// pattern sequence appears as a path in the graph.
//
// Example pattern: DNS → TCP → HTTP (rule R1 for DNS→TCP, R8 for TCP→HTTP)
// This matches the common "DNS resolution followed by HTTP request" chain.

import (
	"context"
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/ClickHouse/clickhouse-go/v2/lib/driver"
)

// PatternStep represents one node in a causal chain pattern.
type PatternStep struct {
	TxType  string // e.g. "dns_query", "http_request", "tls_handshake"
	RuleID  string // expected rule on the edge leading TO this step (empty = any)
	MaxGapS int    // max seconds between previous step and this one (0 = unlimited)
}

// Pattern is a sequence of steps to match against the causal DAG.
type Pattern struct {
	Name  string
	Steps []PatternStep
}

// PatternMatch is a successful match of a pattern against the causal graph.
type PatternMatch struct {
	PatternName string
	TxIDs       []uint64    // ordered transaction IDs matching each step
	Timestamps  []time.Time // timestamps for each step
	Confidence  float32     // min confidence across all edges
}

// MatchPattern traverses the causal DAG starting from rootTxID and checks
// if the given pattern appears as a path. Returns all matches found.
func MatchPattern(ctx context.Context, db driver.Conn, tenantID, probeID string, rootTxID uint64, pattern Pattern) ([]PatternMatch, error) {
	if len(pattern.Steps) == 0 {
		return nil, nil
	}

	// Build adjacency list from the full expanded chain.
	chain, err := ExpandChain(ctx, db, tenantID, probeID, rootTxID, 20)
	if err != nil {
		return nil, fmt.Errorf("expand chain: %w", err)
	}

	// Build adjacency: txID → list of (effectTxID, ruleID, confidence, ts)
	type edgeTarget struct {
		txID       uint64
		ruleID     string
		confidence float32
		ts         time.Time
	}
	adj := make(map[uint64][]edgeTarget)
	for _, e := range chain.Edges {
		adj[e.CauseTxID] = append(adj[e.CauseTxID], edgeTarget{
			txID:       e.EffectTxID,
			ruleID:     e.RuleID,
			confidence: e.Confidence,
		})
	}

	// Build node type lookup
	nodeType := make(map[uint64]string)
	nodeTs := make(map[uint64]time.Time)
	for _, n := range chain.Nodes {
		nodeType[n.TxID] = n.TxType
		nodeTs[n.TxID] = n.Ts
	}

	// DFS from root, matching pattern steps sequentially.
	var matches []PatternMatch
	var dfs func(txID uint64, stepIdx int, path []uint64, minConf float32)
	dfs = func(txID uint64, stepIdx int, path []uint64, minConf float32) {
		// Check if current node matches the current step
		step := pattern.Steps[stepIdx]
		if nodeType[txID] != step.TxType {
			return
		}

		newPath := append(path, txID)
		newConf := minConf
		if stepIdx > 0 {
			// Check the edge rule and gap
			prevStep := pattern.Steps[stepIdx-1]
			prevTs := nodeTs[path[len(path)-1]]
			curTs := nodeTs[txID]
			if prevStep.MaxGapS > 0 {
				gap := curTs.Sub(prevTs).Seconds()
				if gap > float64(prevStep.MaxGapS) {
					return
				}
			}
			// Check rule on the edge from prev to current
			if step.RuleID != "" {
				found := false
				for _, e := range adj[path[len(path)-1]] {
					if e.txID == txID && e.ruleID == step.RuleID {
						if e.confidence < newConf {
							newConf = e.confidence
						}
						found = true
						break
					}
				}
				if !found {
					return
				}
			}
		}

		// If this is the last step, we have a match
		if stepIdx == len(pattern.Steps)-1 {
			timestamps := make([]time.Time, len(newPath))
			for i, id := range newPath {
				timestamps[i] = nodeTs[id]
			}
			matches = append(matches, PatternMatch{
				PatternName: pattern.Name,
				TxIDs:       append([]uint64{}, newPath...),
				Timestamps:  timestamps,
				Confidence:  newConf,
			})
			return
		}

		// Continue to next step via outgoing edges
		for _, e := range adj[txID] {
			dfs(e.txID, stepIdx+1, newPath, newConf)
		}
	}

	// Try matching from root with the first step
	dfs(rootTxID, 0, nil, 1.0)

	// Also try from any node that matches the first step (in case root is not the start)
	for _, n := range chain.Nodes {
		if n.TxID != rootTxID && n.TxType == pattern.Steps[0].TxType {
			dfs(n.TxID, 0, nil, 1.0)
		}
	}

	// Sort by confidence descending
	sort.Slice(matches, func(i, j int) bool {
		return matches[i].Confidence > matches[j].Confidence
	})

	return matches, nil
}

// PredefinedPatterns are common attack chain patterns.
var PredefinedPatterns = []Pattern{
	{
		Name: "DNS → TCP → HTTP (web browsing)",
		Steps: []PatternStep{
			{TxType: "dns_query"},
			{TxType: "tcp_connect", RuleID: "R1", MaxGapS: 10},
			{TxType: "http_request", RuleID: "R8", MaxGapS: 30},
		},
	},
	{
		Name: "DNS → TLS (secure browsing)",
		Steps: []PatternStep{
			{TxType: "dns_query"},
			{TxType: "tls_handshake", RuleID: "R1", MaxGapS: 10},
		},
	},
	{
		Name: "DNS → TCP → HTTP → TLS (upgrade)",
		Steps: []PatternStep{
			{TxType: "dns_query"},
			{TxType: "tcp_connect", RuleID: "R1", MaxGapS: 10},
			{TxType: "http_request", RuleID: "R8", MaxGapS: 30},
			{TxType: "tls_handshake", RuleID: "R8", MaxGapS: 30},
		},
	},
}

// FormatMatch returns a human-readable description of a pattern match.
func FormatMatch(m PatternMatch) string {
	ids := make([]string, len(m.TxIDs))
	for i, id := range m.TxIDs {
		ids[i] = fmt.Sprintf("#%d", id)
	}
	return fmt.Sprintf("%s: %s (confidence: %.0f%%)",
		m.PatternName, strings.Join(ids, " → "), m.Confidence*100)
}
