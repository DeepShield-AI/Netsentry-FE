package feature

import (
	"strings"
	"time"

	"siteguard/probe/agent/pkg/model"
)

// TLSFeature is the compact representation of a TLS session.
type TLSFeature struct {
	Timestamp time.Time `json:"timestamp"`
	ClientIP  string    `json:"client_ip"`
	ServerIP  string    `json:"server_ip"`
	DstPort   uint16    `json:"dst_port"`
	SNI       string    `json:"sni,omitempty"`
	JA3       string    `json:"ja3,omitempty"`
	CertSHA1  string    `json:"cert_sha1,omitempty"`
	Direction string    `json:"direction,omitempty"`

	// Enriched features
	IsSelfSigned bool   `json:"is_self_signed,omitempty"` // placeholder — needs cert chain
	SNIMatchCert bool   `json:"sni_match_cert"`           // SNI present == cert present
	HasSNI       bool   `json:"has_sni"`
	HasJA3       bool   `json:"has_ja3"`
	HasCert      bool   `json:"has_cert"`
	NonStdPort   bool   `json:"non_std_port,omitempty"`   // TLS on port != 443/8443
	TLD          string `json:"tld,omitempty"`
	SecondLD     string `json:"second_ld,omitempty"`
}

// ExtractTLS produces a TLSFeature from a TLS model.Session.
func ExtractTLS(s *model.Session) *TLSFeature {
	if s == nil {
		return nil
	}

	sni := strings.ToLower(s.SNI)
	labels := strings.Split(sni, ".")
	tld := ""
	sld := sni
	if len(labels) >= 2 {
		tld = labels[len(labels)-1]
		sld = labels[len(labels)-2]
	}

	port := s.FiveTuple.DstPort

	f := &TLSFeature{
		Timestamp: s.Timestamp,
		ClientIP:  s.FiveTuple.SrcIP,
		ServerIP:  s.FiveTuple.DstIP,
		DstPort:   port,
		SNI:       sni,
		JA3:       s.JA3,
		CertSHA1:  s.CertSHA1,
		Direction: s.Direction,

		HasSNI:       sni != "",
		HasJA3:       s.JA3 != "",
		HasCert:      s.CertSHA1 != "",
		SNIMatchCert: (sni != "") == (s.CertSHA1 != ""),
		NonStdPort:   port != 443 && port != 8443,
		TLD:          tld,
		SecondLD:     sld,
	}

	return f
}
