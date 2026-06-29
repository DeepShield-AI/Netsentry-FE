// Package feature provides lightweight feature extraction for protocol
// sessions. Features are compact, semantic-rich representations suitable for
// server-side baseline/anomaly detection and IOC matching — replacing raw
// session uploads to drastically reduce uplink volume while increasing
// analytical value.
package feature

import (
	"math"
	"strings"
	"time"
	"unicode"

	"siteguard/probe/agent/pkg/model"
)

// DNSFeature is the compact representation of a DNS session, enriched with
// detection-relevant signals (DGA score, entropy, etc.).
type DNSFeature struct {
	Timestamp   time.Time `json:"timestamp"`
	ClientIP    string    `json:"client_ip"`
	ServerIP    string    `json:"server_ip"`
	Domain      string    `json:"domain"`
	QueryType   string    `json:"qtype,omitempty"`
	ResponseIP  string    `json:"response_ip,omitempty"`
	ResponseIPs []string  `json:"response_ips,omitempty"`
	Rcode       int       `json:"rcode"`
	Direction   string    `json:"direction,omitempty"`

	// Enriched features
	DGAScore    float64 `json:"dga_score"`              // 0.0–1.0, higher = more suspicious
	Entropy     float64 `json:"entropy"`                // Shannon entropy of 2LD
	DomainLen   int     `json:"domain_len"`             // total length
	LabelCount  int     `json:"label_count"`            // number of labels (dots+1)
	DigitRatio  float64 `json:"digit_ratio"`            // fraction of digits in 2LD
	ConsonantR  float64 `json:"consonant_ratio"`        // fraction of consonants (non-vowel alpha)
	HasHyphen   bool    `json:"has_hyphen,omitempty"`
	IsNumericIP bool    `json:"is_numeric_ip,omitempty"` // domain looks like an IP
	TLD         string  `json:"tld"`
	SecondLD    string  `json:"second_ld"`               // second-level domain (for grouping)
}

// ExtractDNS produces a DNSFeature from a DNS model.Session.
func ExtractDNS(s *model.Session) *DNSFeature {
	if s == nil || s.Domain == "" {
		return nil
	}

	domain := strings.ToLower(s.Domain)
	labels := strings.Split(domain, ".")
	tld := ""
	sld := domain
	if len(labels) >= 2 {
		tld = labels[len(labels)-1]
		sld = labels[len(labels)-2]
	} else if len(labels) == 1 {
		sld = labels[0]
	}

	entropy := shannonEntropy(sld)
	digitR := digitRatio(sld)
	consonantR := consonantRatio(sld)

	dgaScore := computeDGAScore(sld, entropy, digitR, consonantR, len(labels))

	f := &DNSFeature{
		Timestamp:   s.Timestamp,
		ClientIP:    s.FiveTuple.SrcIP,
		ServerIP:    s.FiveTuple.DstIP,
		Domain:      domain,
		QueryType:   s.QueryType,
		ResponseIP:  s.ResponseIP,
		ResponseIPs: s.ResponseIPs,
		Rcode:       s.DNSRcode,
		Direction:   s.Direction,

		DGAScore:   dgaScore,
		Entropy:    math.Round(entropy*1000) / 1000,
		DomainLen:  len(domain),
		LabelCount: len(labels),
		DigitRatio: math.Round(digitR*1000) / 1000,
		ConsonantR: math.Round(consonantR*1000) / 1000,
		HasHyphen:  strings.Contains(sld, "-"),
		TLD:        tld,
		SecondLD:   sld,
	}

	// Check if domain looks like a raw IP address
	if isIPLike(domain) {
		f.IsNumericIP = true
	}

	return f
}

// shannonEntropy computes the Shannon entropy (bits) of a string.
func shannonEntropy(s string) float64 {
	if len(s) == 0 {
		return 0
	}
	freq := make(map[rune]int)
	for _, r := range s {
		freq[r]++
	}
	n := float64(len(s))
	var h float64
	for _, count := range freq {
		p := float64(count) / n
		if p > 0 {
			h -= p * math.Log2(p)
		}
	}
	return h
}

// digitRatio returns the fraction of characters that are digits.
func digitRatio(s string) float64 {
	if len(s) == 0 {
		return 0
	}
	digits := 0
	for _, r := range s {
		if unicode.IsDigit(r) {
			digits++
		}
	}
	return float64(digits) / float64(len(s))
}

// consonantRatio returns the fraction of alpha characters that are consonants.
func consonantRatio(s string) float64 {
	alphaCount := 0
	consonants := 0
	for _, r := range strings.ToLower(s) {
		if unicode.IsLetter(r) {
			alphaCount++
			if !isVowel(r) {
				consonants++
			}
		}
	}
	if alphaCount == 0 {
		return 0
	}
	return float64(consonants) / float64(alphaCount)
}

func isVowel(r rune) bool {
	switch r {
	case 'a', 'e', 'i', 'o', 'u':
		return true
	}
	return false
}

// computeDGAScore combines multiple signals into a single 0–1 DGA likelihood.
// This is a heuristic scorer — not ML. Weights are tuned empirically:
//   - High entropy → suspicious (DGA domains look random)
//   - High digit ratio → suspicious
//   - Very long second-level domain → suspicious
//   - Unusual consonant ratio → suspicious (natural language has ~60% consonants)
//   - Many labels (deep subdomains) → slightly suspicious
func computeDGAScore(sld string, entropy, digitR, consonantR float64, labelCount int) float64 {
	if len(sld) == 0 {
		return 0
	}

	var score float64

	// Entropy component (max 0.35): DGA domains typically have entropy > 3.5
	// Normal domains: 2.0–3.0; DGA: 3.5–4.5
	if entropy > 4.0 {
		score += 0.35
	} else if entropy > 3.5 {
		score += 0.35 * (entropy - 3.5) / 0.5
	} else if entropy > 3.0 {
		score += 0.10 * (entropy - 3.0) / 0.5
	}

	// Length component (max 0.20): DGA domains are often long (>15 chars)
	sldLen := len(sld)
	if sldLen > 25 {
		score += 0.20
	} else if sldLen > 15 {
		score += 0.20 * float64(sldLen-15) / 10.0
	}

	// Digit ratio (max 0.20): normal domains rarely have >20% digits
	if digitR > 0.5 {
		score += 0.20
	} else if digitR > 0.2 {
		score += 0.20 * (digitR - 0.2) / 0.3
	}

	// Consonant ratio anomaly (max 0.15): natural English ~60% consonants
	// DGA random strings deviate from this significantly
	consonantDev := math.Abs(consonantR - 0.60)
	if consonantDev > 0.25 {
		score += 0.15
	} else if consonantDev > 0.10 {
		score += 0.15 * (consonantDev - 0.10) / 0.15
	}

	// Subdomain depth (max 0.10): deep nesting (>4 labels) slightly suspicious
	if labelCount > 6 {
		score += 0.10
	} else if labelCount > 4 {
		score += 0.10 * float64(labelCount-4) / 2.0
	}

	// Clamp to [0, 1]
	if score > 1.0 {
		score = 1.0
	}
	return math.Round(score*1000) / 1000
}

// isIPLike checks if a string looks like an IP address (all digits and dots).
func isIPLike(s string) bool {
	if len(s) == 0 {
		return false
	}
	for _, r := range s {
		if !unicode.IsDigit(r) && r != '.' && r != ':' {
			return false
		}
	}
	return true
}
