package ja3

// ja4.go — JA4 fingerprint calculation.
//
// JA4 format: <t><version><sni><ciphers_count>-<extensions_count>-<alpn>
// followed by _<cipher_hashes>-<extension_hashes>
//
// This is a simplified JA4 implementation that produces the "JA4_a" prefix
// (the first segment). Full JA4 with sorted extension/cipher hashes requires
// the raw ClientHello fields, which the agent's TLS parser already extracts
// for JA3.
//
// Reference: https://github.com/FoxIO-LLC/ja4

import (
	"crypto/md5"
	"fmt"
	"sort"
	"strconv"
	"strings"
)

// ClientHelloFields contains the raw fields extracted from a TLS ClientHello
// needed to compute JA3 and JA4 fingerprints.
type ClientHelloFields struct {
	Version        uint16   // e.g. 0x0303 for TLS 1.2, 0x0304 for TLS 1.3
	CipherSuites   []uint16 // in order of appearance
	Extensions     []uint16 // extension type codes in order of appearance
	SNI            string   // server_name extension value (empty if absent)
	ALPN           string   // first ALPN protocol (empty if absent)
	EllipticCurves []uint16 // supported_groups extension
	EcPointFormats []uint8  // ec_point_formats extension
}

// ComputeJA3 returns the JA3 MD5 hash (32-char lowercase hex) from the
// ClientHello fields. This is the same algorithm used in the parser.
func ComputeJA3(f ClientHelloFields) string {
	ver := strconv.Itoa(int(f.Version))
	ciphers := joinUint16(f.CipherSuites, "-")
	exts := joinUint16(stripSNIExtension(f.Extensions, f.SNI != ""), "-")
	curves := joinUint16(f.EllipticCurves, "-")
	points := joinUint8(f.EcPointFormats, "-")
	ja3Str := strings.Join([]string{ver, ciphers, exts, curves, points}, ",")
	sum := md5.Sum([]byte(ja3Str))
	return fmt.Sprintf("%x", sum)
}

// ComputeJA4 returns the JA4 fingerprint string.
// Format: <t><ver><sni><cipher_count>-<ext_count>-<alpn>
//         _<sorted_cipher_hash>-<sorted_ext_hash>
func ComputeJA4(f ClientHelloFields) string {
	// Transport: always 't' for TCP (we only handle TCP TLS)
	transport := "t"

	// Version: map to two-digit code
	ver := ja4Version(f.Version)

	// SNI: 'd' if domain SNI present, 'i' if IP SNI, '0' if no SNI
	sni := ja4SNI(f.SNI)

	// Counts
	cipherCount := fmt.Sprintf("%02d", len(f.CipherSuites))
	extCount := fmt.Sprintf("%02d", len(stripSNIExtension(f.Extensions, f.SNI != "")))

	// ALPN
	alpn := ja4ALPN(f.ALPN)

	// First segment: t13d01a01a (example)
	ja4a := fmt.Sprintf("%s%s%s%s%s%s%s", transport, ver, sni, cipherCount, extCount, alpn, "")

	// Sort ciphers and extensions for hash
	sortedCiphers := make([]uint16, len(f.CipherSuites))
	copy(sortedCiphers, f.CipherSuites)
	sort.Slice(sortedCiphers, func(i, j int) bool { return sortedCiphers[i] < sortedCiphers[j] })

	sortedExts := stripSNIExtension(f.Extensions, f.SNI != "")
	sortedExtsCopy := make([]uint16, len(sortedExts))
	copy(sortedExtsCopy, sortedExts)
	sort.Slice(sortedExtsCopy, func(i, j int) bool { return sortedExtsCopy[i] < sortedExtsCopy[j] })

	cipherHash := hashUint16(sortedCiphers)
	extHash := hashUint16(sortedExtsCopy)

	// Full JA4: t13d01a01a_55b7b8c8c8a8c8a8
	ja4a = fmt.Sprintf("%s%s%s%s%s%s", transport, ver, sni, cipherCount, extCount, alpn)
	return fmt.Sprintf("%s_%s-%s", ja4a, cipherHash, extHash)
}

func ja4Version(v uint16) string {
	switch v {
	case 0x0301:
		return "10"
	case 0x0302:
		return "11"
	case 0x0303:
		return "12"
	case 0x0304:
		return "13"
	default:
		return "00"
	}
}

func ja4SNI(sni string) string {
	if sni == "" {
		return "0"
	}
	// Check if SNI is an IP address
	if isIP(sni) {
		return "i"
	}
	return "d"
}

func ja4ALPN(alpn string) string {
	if alpn == "" {
		return "0"
	}
	// Use first 2 chars of ALPN, lowercased
	a := strings.ToLower(alpn)
	if len(a) >= 2 {
		return a[:2]
	}
	return a
}

func isIP(s string) bool {
	// Simple check: contains only digits and dots (IPv4) or colons (IPv6)
	hasDigit := false
	for _, c := range s {
		if c >= '0' && c <= '9' {
			hasDigit = true
		} else if c != '.' && c != ':' && !(c >= 'a' && c <= 'f') && !(c >= 'A' && c <= 'F') {
			return false
		}
	}
	return hasDigit
}

// stripSNIExtension removes the SNI extension (0x0000) from the list
// when SNI is present, per JA4 spec.
func stripSNIExtension(exts []uint16, hasSNI bool) []uint16 {
	if !hasSNI {
		return exts
	}
	out := make([]uint16, 0, len(exts))
	for _, e := range exts {
		if e != 0x0000 {
			out = append(out, e)
		}
	}
	return out
}

func joinUint16(vals []uint16, sep string) string {
	parts := make([]string, len(vals))
	for i, v := range vals {
		parts[i] = strconv.Itoa(int(v))
	}
	return strings.Join(parts, sep)
}

func joinUint8(vals []uint8, sep string) string {
	parts := make([]string, len(vals))
	for i, v := range vals {
		parts[i] = strconv.Itoa(int(v))
	}
	return strings.Join(parts, sep)
}

func hashUint16(vals []uint16) string {
	if len(vals) == 0 {
		return "000000000000"
	}
	s := joinUint16(vals, ",")
	sum := md5.Sum([]byte(s))
	return fmt.Sprintf("%x", sum[:6])
}
