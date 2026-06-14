// nDPI risk → alert rule mapping.
//
// libndpi 4.12 defines 56 risks (NDPI_URL_POSSIBLE_XSS .. NDPI_OBFUSCATED_TRAFFIC).
// Each risk enum value N corresponds to bit (N-1) … no wait: the risk
// bitmap uses `NDPI_SET_BIT(risk, enum_value)`, so risk enum value 1
// (NDPI_URL_POSSIBLE_XSS) maps to bit 1 (0x2). The 0th bit is unused
// because NDPI_NO_RISK = 0.
//
// Source: /usr/local/include/ndpi/ndpi_typedefs.h (ndpi_risk_enum).
// Re-validate after upgrading libndpi.

package intel

// Severity levels mirror the alert_logs.alert_level column values.
const (
	SeverityInfo     = "info"
	SeverityWarning  = "warning"
	SeverityError    = "error"
	SeverityCritical = "critical"
)

// NdpiRisk is one entry in the risk catalogue.
type NdpiRisk struct {
	// Bit is the position in the ndpi_flow.risk uint64 (= the risk enum
	// value, since nDPI uses NDPI_SET_BIT(risk, enum_value)).
	Bit uint8
	// RuleID is a stable hash used as alert_logs.rule_id. We use the
	// enum value directly so the ID survives across libndpi upgrades
	// (assuming ntop doesn't renumber, which they've held since 4.0).
	RuleID uint64
	// RuleName is the human-readable rule identifier, also used as the
	// alert_logs.rule_name column.
	RuleName string
	// Severity is what we put in alert_logs.alert_level.
	Severity string
}

// ndpiRisks is the catalogue, indexed by enum value (= bit position).
// Order doesn't matter — we look up by Bit.
var ndpiRisks = [...]NdpiRisk{
	{1, 1001, "ndpi.url.possible_xss", SeverityCritical},
	{2, 1002, "ndpi.url.possible_sql_injection", SeverityCritical},
	{3, 1003, "ndpi.url.possible_rce_injection", SeverityCritical},
	{4, 1004, "ndpi.http.binary_application_transfer", SeverityWarning},
	{5, 1005, "ndpi.proto.known_protocol_on_non_standard_port", SeverityInfo},
	{6, 1006, "ndpi.tls.self_signed_certificate", SeverityWarning},
	{7, 1007, "ndpi.tls.obsolete_version", SeverityError},
	{8, 1008, "ndpi.tls.weak_cipher", SeverityError},
	{9, 1009, "ndpi.tls.certificate_expired", SeverityError},
	{10, 1010, "ndpi.tls.certificate_mismatch", SeverityError},
	{11, 1011, "ndpi.http.suspicious_user_agent", SeverityWarning},
	{12, 1012, "ndpi.http.numeric_ip_host", SeverityWarning},
	{13, 1013, "ndpi.http.suspicious_url", SeverityWarning},
	{14, 1014, "ndpi.http.suspicious_header", SeverityWarning},
	{15, 1015, "ndpi.tls.not_carrying_https", SeverityInfo},
	{16, 1016, "ndpi.dns.suspicious_dga_domain", SeverityError},
	{17, 1017, "ndpi.malformed_packet", SeverityWarning},
	{18, 1018, "ndpi.ssh.obsolete_client_version_or_cipher", SeverityWarning},
	{19, 1019, "ndpi.ssh.obsolete_server_version_or_cipher", SeverityWarning},
	{20, 1020, "ndpi.smb.insecure_version", SeverityError},
	{21, 1021, "ndpi.tls.suspicious_esni_usage", SeverityWarning},
	{22, 1022, "ndpi.proto.unsafe_protocol", SeverityWarning},
	{23, 1023, "ndpi.dns.suspicious_traffic", SeverityWarning},
	{24, 1024, "ndpi.tls.missing_sni", SeverityInfo},
	{25, 1025, "ndpi.http.suspicious_content", SeverityWarning},
	{26, 1026, "ndpi.risky_asn", SeverityWarning},
	{27, 1027, "ndpi.risky_domain", SeverityError},
	{28, 1028, "ndpi.malicious_fingerprint", SeverityCritical},
	{29, 1029, "ndpi.malicious_sha1_certificate", SeverityCritical},
	{30, 1030, "ndpi.desktop_or_file_sharing_session", SeverityInfo},
	{31, 1031, "ndpi.tls.uncommon_alpn", SeverityWarning},
	{32, 1032, "ndpi.tls.cert_validity_too_long", SeverityWarning},
	{33, 1033, "ndpi.tls.suspicious_extension", SeverityWarning},
	{34, 1034, "ndpi.tls.fatal_alert", SeverityWarning},
	{35, 1035, "ndpi.suspicious_entropy", SeverityWarning},
	{36, 1036, "ndpi.clear_text_credentials", SeverityCritical},
	{37, 1037, "ndpi.dns.large_packet", SeverityInfo},
	{38, 1038, "ndpi.dns.fragmented", SeverityInfo},
	{39, 1039, "ndpi.invalid_characters", SeverityWarning},
	{40, 1040, "ndpi.possible_exploit", SeverityCritical},
	{41, 1041, "ndpi.tls.certificate_about_to_expire", SeverityWarning},
	{42, 1042, "ndpi.punycode_idn", SeverityInfo},
	{43, 1043, "ndpi.error_code_detected", SeverityInfo},
	{44, 1044, "ndpi.http.crawler_bot", SeverityInfo},
	{45, 1045, "ndpi.anonymous_subscriber", SeverityWarning},
	{46, 1046, "ndpi.unidirectional_traffic", SeverityInfo},
	{47, 1047, "ndpi.http.obsolete_server", SeverityWarning},
	{48, 1048, "ndpi.periodic_flow", SeverityInfo},
	{49, 1049, "ndpi.minor_issues", SeverityInfo},
	{50, 1050, "ndpi.tcp.issues", SeverityInfo},
	{51, 1051, "ndpi.fully_encrypted", SeverityInfo},
	{52, 1052, "ndpi.tls.alpn_sni_mismatch", SeverityWarning},
	{53, 1053, "ndpi.malware_host_contacted", SeverityCritical},
	{54, 1054, "ndpi.binary_data_transfer", SeverityWarning},
	{55, 1055, "ndpi.probing_attempt", SeverityWarning},
	{56, 1056, "ndpi.obfuscated_traffic", SeverityWarning},
}

// ndpiRiskByBit is the catalogue indexed by bit number for O(1) lookup
// in the hot path. Initialised once at package load.
var ndpiRiskByBit = func() map[uint8]NdpiRisk {
	m := make(map[uint8]NdpiRisk, len(ndpiRisks))
	for _, r := range ndpiRisks {
		m[r.Bit] = r
	}
	return m
}()

// IterNdpiRisks invokes fn for every set bit in the risk bitmap. Stops
// iterating if fn returns false.
//
// O(popcount(risk)) — typically 0–3 calls per flow.
func IterNdpiRisks(risk uint64, fn func(NdpiRisk) bool) {
	r := risk
	for r != 0 {
		bit := uint8(trailingZeros64(r)) // 0..63
		r &= r - 1                       // clear lowest set bit
		if rule, ok := ndpiRiskByBit[bit]; ok {
			if !fn(rule) {
				return
			}
		}
	}
}

// trailingZeros64 mirrors math/bits.TrailingZeros64 but avoids the import
// (and keeps this file dependency-free).
func trailingZeros64(x uint64) int {
	if x == 0 {
		return 64
	}
	// Use a De Bruijn sequence trick — same as math/bits internal impl.
	const deBruijn64 = 0x03f79d71b4ca8b09
	var deBruijnIdx = [64]int{
		0, 1, 56, 2, 57, 49, 28, 3,
		61, 58, 42, 50, 38, 29, 17, 4,
		62, 47, 59, 36, 45, 43, 51, 22,
		53, 39, 33, 30, 24, 18, 12, 5,
		63, 55, 48, 27, 60, 41, 37, 16,
		46, 35, 44, 21, 52, 32, 23, 11,
		54, 26, 40, 15, 34, 20, 31, 10,
		25, 14, 19, 9, 13, 8, 7, 6,
	}
	return deBruijnIdx[((x&-x)*deBruijn64)>>58]
}
