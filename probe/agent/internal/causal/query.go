// Package causal — query helpers for causal chain traversal.
//
// Provides BFS expansion from a starting transaction ID to build the full
// causal chain (DAG) up to a configurable depth.
package causal

import (
	"context"
	"fmt"
	"time"

	"github.com/ClickHouse/clickhouse-go/v2/lib/driver"
)

// ChainNode represents a node in the causal chain.
type ChainNode struct {
	TxID       uint64    `json:"tx_id"`
	TxType     string    `json:"tx_type"`
	Ts         time.Time `json:"ts"`
	SessionID  uint64    `json:"session_id"`
	RuleID     string    `json:"rule_id,omitempty"` // edge rule that led to this node
	Confidence float32   `json:"confidence,omitempty"`
	Depth      int       `json:"depth"`
}

// ChainEdge represents an edge in the causal chain.
type ChainEdge struct {
	CauseTxID  uint64  `json:"cause_tx_id"`
	EffectTxID uint64  `json:"effect_tx_id"`
	RuleID     string  `json:"rule_id"`
	Confidence float32 `json:"confidence"`
}

// CausalChain is the result of a BFS traversal.
type CausalChain struct {
	Nodes []ChainNode `json:"nodes"`
	Edges []ChainEdge `json:"edges"`
}

// ExpandChain performs a BFS from the given starting transaction ID,
// following causal edges both forward (cause→effect) and backward (effect→cause).
// Max depth limits the traversal to prevent infinite loops.
func ExpandChain(ctx context.Context, db driver.Conn, tenantID, probeID string, startTxID uint64, maxDepth int) (*CausalChain, error) {
	if maxDepth <= 0 {
		maxDepth = 10
	}

	chain := &CausalChain{
		Nodes: make([]ChainNode, 0),
		Edges: make([]ChainEdge, 0),
	}

	visited := make(map[uint64]bool)
	queue := []struct {
		txID  uint64
		depth int
	}{{startTxID, 0}}

	// Add the starting node.
	startNode, err := fetchNodeInfo(ctx, db, tenantID, probeID, startTxID)
	if err != nil {
		return nil, fmt.Errorf("fetch start node: %w", err)
	}
	if startNode != nil {
		startNode.Depth = 0
		chain.Nodes = append(chain.Nodes, *startNode)
	}
	visited[startTxID] = true

	for len(queue) > 0 {
		item := queue[0]
		queue = queue[1:]

		if item.depth >= maxDepth {
			continue
		}

		// Forward: cause → effect
		forwardEdges, err := queryEdges(ctx, db, tenantID, probeID, item.txID, true)
		if err != nil {
			return nil, fmt.Errorf("query forward edges: %w", err)
		}
		for _, e := range forwardEdges {
			chain.Edges = append(chain.Edges, ChainEdge{
				CauseTxID:  e.CauseTxID,
				EffectTxID: e.EffectTxID,
				RuleID:     e.RuleID,
				Confidence: e.Confidence,
			})
			if !visited[e.EffectTxID] {
				visited[e.EffectTxID] = true
				node, err := fetchNodeInfo(ctx, db, tenantID, probeID, e.EffectTxID)
				if err == nil && node != nil {
					node.Depth = item.depth + 1
					node.RuleID = e.RuleID
					node.Confidence = e.Confidence
					chain.Nodes = append(chain.Nodes, *node)
				}
				queue = append(queue, struct {
					txID  uint64
					depth int
				}{e.EffectTxID, item.depth + 1})
			}
		}

		// Backward: effect → cause
		backwardEdges, err := queryEdges(ctx, db, tenantID, probeID, item.txID, false)
		if err != nil {
			return nil, fmt.Errorf("query backward edges: %w", err)
		}
		for _, e := range backwardEdges {
			chain.Edges = append(chain.Edges, ChainEdge{
				CauseTxID:  e.CauseTxID,
				EffectTxID: e.EffectTxID,
				RuleID:     e.RuleID,
				Confidence: e.Confidence,
			})
			if !visited[e.CauseTxID] {
				visited[e.CauseTxID] = true
				node, err := fetchNodeInfo(ctx, db, tenantID, probeID, e.CauseTxID)
				if err == nil && node != nil {
					node.Depth = item.depth + 1
					node.RuleID = e.RuleID
					node.Confidence = e.Confidence
					chain.Nodes = append(chain.Nodes, *node)
				}
				queue = append(queue, struct {
					txID  uint64
					depth int
				}{e.CauseTxID, item.depth + 1})
			}
		}
	}

	return chain, nil
}

// queryEdges queries causal_edges for a given tx_id.
// If forward=true, queries where cause_tx_id = txID.
// If forward=false, queries where effect_tx_id = txID.
func queryEdges(ctx context.Context, db driver.Conn, tenantID, probeID string, txID uint64, forward bool) ([]Edge, error) {
	var query string
	if forward {
		query = `
			SELECT cause_tx_id, effect_tx_id, rule_id, confidence, ts,
			       cause_type, effect_type, cause_ts, effect_ts,
			       cause_session_id, effect_session_id
			FROM siteguard.causal_edges
			WHERE tenant_id = ? AND probe_id = ? AND cause_tx_id = ?
			LIMIT 50
		`
	} else {
		query = `
			SELECT cause_tx_id, effect_tx_id, rule_id, confidence, ts,
			       cause_type, effect_type, cause_ts, effect_ts,
			       cause_session_id, effect_session_id
			FROM siteguard.causal_edges
			WHERE tenant_id = ? AND probe_id = ? AND effect_tx_id = ?
			LIMIT 50
		`
	}

	rows, err := db.Query(ctx, query, tenantID, probeID, txID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var edges []Edge
	for rows.Next() {
		var e Edge
		if err := rows.Scan(
			&e.CauseTxID, &e.EffectTxID, &e.RuleID, &e.Confidence, &e.Ts,
			&e.CauseType, &e.EffectType, &e.CauseTs, &e.EffectTs,
			&e.CauseSessionID, &e.EffectSessionID,
		); err != nil {
			continue
		}
		edges = append(edges, e)
	}
	return edges, nil
}

// fetchNodeInfo tries to find transaction metadata by tx_id.
// Since tx_ids are synthesized from different tables, we try causal_edges first.
func fetchNodeInfo(ctx context.Context, db driver.Conn, tenantID, probeID string, txID uint64) (*ChainNode, error) {
	// Try to find this tx_id in causal_edges (either as cause or effect).
	row := db.QueryRow(ctx, `
		SELECT
			cause_type, cause_ts, cause_session_id,
			effect_type, effect_ts, effect_session_id
		FROM siteguard.causal_edges
		WHERE tenant_id = ? AND probe_id = ?
			AND (cause_tx_id = ? OR effect_tx_id = ?)
		LIMIT 1
	`, tenantID, probeID, txID, txID)

	var causeType, effectType string
	var causeTs, effectTs time.Time
	var causeSid, effectSid uint64

	if err := row.Scan(&causeType, &causeTs, &causeSid, &effectType, &effectTs, &effectSid); err != nil {
		return nil, nil // not found
	}

	// Determine which side matches.
	if causeType != "" && causeTs.Unix() > 0 {
		// Check if this tx is the cause.
		return &ChainNode{
			TxID:      txID,
			TxType:    causeType,
			Ts:        causeTs,
			SessionID: causeSid,
		}, nil
	}
	return &ChainNode{
		TxID:      txID,
		TxType:    effectType,
		Ts:        effectTs,
		SessionID: effectSid,
	}, nil
}
