// Package alert — server-pushed alert rule store.
//
// Holds alert rules distributed by the server via ConfigSync. The dispatcher
// can query these rules to evaluate against live traffic. Rules are keyed by
// RuleID and can be hot-updated without agent restart.
package alert

import (
	"sync"
)

// ServerRule is an alert rule pushed from the server.
type ServerRule struct {
	ID             uint32  `json:"id"`
	Name           string  `json:"name"`
	RuleType       string  `json:"rule_type"`        // e.g. "threshold", "pattern", "ioc"
	ConditionField string  `json:"condition_field"`  // e.g. "dns.domain", "http.host"
	ConditionOp    string  `json:"condition_operator"` // e.g. "eq", "contains", "regex"
	ConditionValue string  `json:"condition_value"`
	AlertLevel     string  `json:"alert_level"`      // info, warning, error, critical
	Enabled        bool    `json:"enabled"`
}

// RuleStore holds server-pushed alert rules, safe for concurrent access.
type RuleStore struct {
	mu    sync.RWMutex
	rules map[uint32]*ServerRule // keyed by rule ID
}

// NewRuleStore creates an empty rule store.
func NewRuleStore() *RuleStore {
	return &RuleStore{
		rules: make(map[uint32]*ServerRule),
	}
}

// Update replaces all rules in the store with the given set.
// Called by ConfigSync.OnAlertRules callback.
func (s *RuleStore) Update(rules []ServerRule) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.rules = make(map[uint32]*ServerRule, len(rules))
	for i := range rules {
		r := rules[i]
		s.rules[r.ID] = &r
	}
}

// All returns all enabled rules.
func (s *RuleStore) All() []*ServerRule {
	s.mu.RLock()
	defer s.mu.RUnlock()
	result := make([]*ServerRule, 0, len(s.rules))
	for _, r := range s.rules {
		if r.Enabled {
			result = append(result, r)
		}
	}
	return result
}

// Get returns a rule by ID, or nil if not found.
func (s *RuleStore) Get(id uint32) *ServerRule {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.rules[id]
}

// Count returns the total number of rules (enabled or not).
func (s *RuleStore) Count() int {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return len(s.rules)
}

// EnabledCount returns the number of enabled rules.
func (s *RuleStore) EnabledCount() int {
	s.mu.RLock()
	defer s.mu.RUnlock()
	count := 0
	for _, r := range s.rules {
		if r.Enabled {
			count++
		}
	}
	return count
}
