package parser

import (
	"bytes"
	"crypto/md5"
	"crypto/sha1"
	"crypto/x509"
	"encoding/binary"
	"encoding/hex"
	"fmt"
	"strconv"
	"strings"
	"time"
)

// TLS handshake message types referenced by the stream-based parser below.
const (
	handshakeClientHello = 1
	handshakeServerHello = 2
	handshakeCertificate = 11
)

// TLSResult is a single piece of TLS evidence extracted from a stream.
// A Client Hello yields JA3MD5 + SNI (+ proposed TLSVersion/ALPN).
// A Server Hello yields JA3S + negotiated TLSVersion/CipherSuite/ALPN.
// A Certificate yields CertSHA1 + parsed cert details (Subject/Issuer/dates/self-signed).
type TLSResult struct {
	JA3MD5   string // Client Hello 的 JA3 MD5
	SNI      string // Client Hello 的 server_name extension
	CertSHA1 string // 服务端证书 SHA1

	// Server Hello deep params (TLS 1.2 and below; TLS 1.3 encrypts after ServerHello)
	TLSVersion  string // e.g. "TLS 1.2", "TLS 1.3" — from Server Hello or Client Hello
	CipherSuite string // negotiated cipher suite name from Server Hello
	ALPN        string // ALPN from Server Hello (negotiated) or Client Hello (proposed)
	JA3S        string // Server Hello JA3S fingerprint (MD5)

	// Certificate deep params (parsed from leaf cert DER via x509)
	CertSubject    string
	CertIssuer     string
	CertNotBefore  time.Time
	CertNotAfter   time.Time
	CertSelfSigned bool
}

// TLSRecord 表示从 TCP 字节流中切分出的单个 TLS record（已去掉 5 字节 record header）
type TLSRecord struct {
	Type byte
	Body []byte
}

// ParseTLSRecords 从缓冲区头部切分所有完整 TLS records（任意 Type），返回 records 与消费的字节数。
func ParseTLSRecords(buf []byte) (records []TLSRecord, consumed int) {
	for len(buf) >= 5 {
		recLen := int(binary.BigEndian.Uint16(buf[3:5]))
		need := 5 + recLen
		if recLen < 0 || need > len(buf) {
			break
		}
		recType := buf[0]
		body := buf[5:need]
		records = append(records, TLSRecord{Type: recType, Body: body})
		consumed += need
		buf = buf[need:]
	}
	return records, consumed
}

// ParseTLSHandshakeMessagesFromBuffer 从 Handshake 字节流（握手消息连续拼接，不含 TLS record header）
// 解析出所有完整 handshake message。支持同一个 TLS record 内多个 handshake，也支持 handshake 跨 record 分片。
func ParseTLSHandshakeMessagesFromBuffer(buf []byte) (results []TLSResult, consumed int) {
	for len(buf) >= 4 {
		handshakeType := buf[0]
		handshakeLen := int(buf[1])<<16 | int(buf[2])<<8 | int(buf[3])
		need := 4 + handshakeLen
		if handshakeLen < 0 || need > len(buf) {
			break
		}
		body := buf[4:need]
		var out TLSResult
		switch handshakeType {
		case handshakeClientHello:
			if ja3, sni, ver, alpn, err := parseClientHello(body); err == nil {
				out.JA3MD5 = ja3
				out.SNI = sni
				out.TLSVersion = ver
				out.ALPN = alpn
			}
		case handshakeServerHello:
			if ja3s, ver, cipher, alpn, err := parseServerHello(body); err == nil {
				out.JA3S = ja3s
				out.TLSVersion = ver
				out.CipherSuite = cipher
				out.ALPN = alpn
			}
		case handshakeCertificate:
			if sha1Hex, cert, err := parseCertificate(body); err == nil && sha1Hex != "" {
				out.CertSHA1 = sha1Hex
				if cert != nil {
					out.CertSubject = certSubjectCN(cert)
					out.CertIssuer = certIssuerCN(cert)
					out.CertNotBefore = cert.NotBefore
					out.CertNotAfter = cert.NotAfter
					out.CertSelfSigned = certIsSelfSigned(cert)
				}
			}
		}
		if out.JA3MD5 != "" || out.SNI != "" || out.CertSHA1 != "" || out.JA3S != "" || out.TLSVersion != "" {
			results = append(results, out)
		}
		consumed += need
		buf = buf[need:]
	}
	return results, consumed
}

// parseClientHello 解析 Client Hello，返回 (JA3 MD5, SNI, TLS version, ALPN, err)。
func parseClientHello(body []byte) (ja3 string, sni string, tlsVer string, alpn string, err error) {
	// ClientHello: Version(2) Random(32) SessionIDLen(1) SessionID(N) CipherSuitesLen(2) CipherSuites(N) CompressionLen(1) Compression(N) ExtensionsLen(2) Extensions(N)
	if len(body) < 2+32+1 {
		return "", "", "", "", fmt.Errorf("client hello too short")
	}
	version := binary.BigEndian.Uint16(body[0:2])
	pos := 2 + 32 // skip random
	sidLen := int(body[pos])
	pos += 1 + sidLen
	if pos+2 > len(body) {
		return "", "", "", "", fmt.Errorf("client hello truncated")
	}
	cipherLen := int(binary.BigEndian.Uint16(body[pos : pos+2]))
	pos += 2 + cipherLen
	if pos+1 > len(body) {
		return "", "", "", "", fmt.Errorf("client hello truncated")
	}
	compLen := int(body[pos])
	pos += 1 + compLen
	if pos+2 > len(body) {
		return "", "", "", "", fmt.Errorf("client hello truncated")
	}
	extLen := int(binary.BigEndian.Uint16(body[pos : pos+2]))
	pos += 2
	extEnd := pos + extLen
	if extEnd > len(body) {
		return "", "", "", "", fmt.Errorf("client hello truncated")
	}

	tlsVer = tlsVersionString(version)

	// JA3: SSLVersion, Ciphers, Extensions, EllipticCurves, EcPointFormats
	sslVer := strconv.Itoa(int(version))
	ciphers := extractCipherSuites(body[2+32+1+sidLen+2 : 2+32+1+sidLen+2+cipherLen])
	extList, curves, pointFmts, sniName, clientALPN := extractExtensions(body[pos:extEnd])
	ja3Str := strings.Join([]string{sslVer, ciphers, extList, curves, pointFmts}, ",")
	return md5Hex(ja3Str), sniName, tlsVer, clientALPN, nil
}

func extractCipherSuites(b []byte) string {
	var parts []string
	for i := 0; i+2 <= len(b); i += 2 {
		parts = append(parts, strconv.Itoa(int(binary.BigEndian.Uint16(b[i:i+2]))))
	}
	return strings.Join(parts, "-")
}

func extractExtensions(b []byte) (extList string, curves string, pointFmts string, sni string, alpn string) {
	var extIDs []string
	for i := 0; i+4 <= len(b); {
		extID := binary.BigEndian.Uint16(b[i : i+2])
		extLen := int(binary.BigEndian.Uint16(b[i+2 : i+4]))
		extIDs = append(extIDs, strconv.Itoa(int(extID)))
		if i+4+extLen > len(b) {
			i += 4 + extLen
			continue
		}
		extData := b[i+4 : i+4+extLen]
		switch extID {
		case 0x0000: // server_name (SNI)
			// server_name_list_length(2) + list[ name_type(1) + name_length(2) + name ]
			if len(extData) >= 5 {
				listEnd := 2 + int(binary.BigEndian.Uint16(extData[0:2]))
				if listEnd > len(extData) {
					listEnd = len(extData)
				}
				j := 2
				for j+3 <= listEnd {
					nameType := extData[j]
					nameLen := int(binary.BigEndian.Uint16(extData[j+1 : j+3]))
					j += 3
					if j+nameLen > listEnd {
						break
					}
					if nameType == 0 && nameLen > 0 { // host_name
						sni = strings.ToLower(string(extData[j : j+nameLen]))
						break
					}
					j += nameLen
				}
			}
		case 0x000a: // supported_groups (curves)
			if len(extData) >= 2 {
				groupLen := int(binary.BigEndian.Uint16(extData[0:2]))
				var grps []string
				for j := 2; j+2 <= 2+groupLen && j+2 <= len(extData); j += 2 {
					grps = append(grps, strconv.Itoa(int(binary.BigEndian.Uint16(extData[j:j+2]))))
				}
				curves = strings.Join(grps, "-")
			}
		case 0x000b: // ec_point_formats
			if len(extData) >= 1 {
				n := int(extData[0])
				var fmts []string
				for j := 1; j < 1+n && j < len(extData); j++ {
					fmts = append(fmts, strconv.Itoa(int(extData[j])))
				}
				pointFmts = strings.Join(fmts, "-")
			}
		case 0x0010: // ALPN
			if len(extData) >= 2 {
				alpnListLen := int(binary.BigEndian.Uint16(extData[0:2]))
				j := 2
				var protos []string
				for j+1 <= 2+alpnListLen && j+1 <= len(extData) {
					pLen := int(extData[j])
					j++
					if j+pLen > len(extData) {
						break
					}
					protos = append(protos, string(extData[j:j+pLen]))
					j += pLen
				}
				alpn = strings.Join(protos, ",")
			}
		}
		i += 4 + extLen
	}
	extList = strings.Join(extIDs, "-")
	return extList, curves, pointFmts, sni, alpn
}

// parseCertificate extracts the leaf certificate's SHA1 and parses it
// via x509 to populate Subject/Issuer/validity/self-signed. Tries TLS 1.2
// layout first, then TLS 1.3.
func parseCertificate(body []byte) (sha1Hex string, cert *x509.Certificate, err error) {
	// Try TLS 1.2 first (most common in older pcaps)
	if sha1Hex, cert, ok, e := parseCertTLS12(body); e == nil && ok {
		return sha1Hex, cert, nil
	}
	// Fallback TLS 1.3 layout
	if sha1Hex, cert, ok, e := parseCertTLS13(body); e == nil && ok {
		return sha1Hex, cert, nil
	}
	return "", nil, nil
}

func parseCertTLS12(body []byte) (sha1Hex string, cert *x509.Certificate, ok bool, err error) {
	if len(body) < 3 {
		return "", nil, false, fmt.Errorf("tls12 certificate message too short")
	}
	listLen := int(body[0])<<16 | int(body[1])<<8 | int(body[2])
	if listLen < 3 || len(body) < 3+listLen {
		return "", nil, false, fmt.Errorf("tls12 certificate list truncated")
	}
	rest := body[3 : 3+listLen]
	if len(rest) < 3 {
		return "", nil, false, nil
	}
	firstCertLen := int(rest[0])<<16 | int(rest[1])<<8 | int(rest[2])
	if firstCertLen <= 0 || len(rest) < 3+firstCertLen {
		return "", nil, false, nil
	}
	certDER := rest[3 : 3+firstCertLen]
	// Require a successful x509 parse before accepting this layout. Without
	// this, a TLS 1.3 Certificate message (which has an extra 1-byte
	// certificate_request_context prefix) can structurally satisfy the TLS
	// 1.2 length framing by coincidence — all bounds checks above pass, but
	// the resulting "certDER" slice is byte-shifted garbage. Requiring the
	// DER to actually parse disambiguates the two layouts instead of
	// silently emitting a bogus SHA1/cert for every TLS 1.3 handshake.
	c, perr := x509.ParseCertificate(certDER)
	if perr != nil {
		return "", nil, false, nil
	}
	h := sha1.Sum(certDER)
	return hex.EncodeToString(h[:]), c, true, nil
}

func parseCertTLS13(body []byte) (sha1Hex string, cert *x509.Certificate, ok bool, err error) {
	if len(body) < 1+3 {
		return "", nil, false, fmt.Errorf("tls13 certificate message too short")
	}
	ctxLen := int(body[0])
	pos := 1 + ctxLen
	if pos+3 > len(body) {
		return "", nil, false, fmt.Errorf("tls13 certificate context truncated")
	}
	listLen := int(body[pos])<<16 | int(body[pos+1])<<8 | int(body[pos+2])
	pos += 3
	if listLen < 3 || pos+listLen > len(body) {
		return "", nil, false, fmt.Errorf("tls13 certificate list truncated")
	}
	rest := body[pos : pos+listLen]
	if len(rest) < 3 {
		return "", nil, false, nil
	}
	firstCertLen := int(rest[0])<<16 | int(rest[1])<<8 | int(rest[2])
	i := 3
	if firstCertLen <= 0 || i+firstCertLen > len(rest) {
		return "", nil, false, nil
	}
	certDER := rest[i : i+firstCertLen]
	i += firstCertLen
	// Skip extensions (2 bytes length + data)
	if i+2 > len(rest) {
		return "", nil, false, nil
	}
	extLen := int(binary.BigEndian.Uint16(rest[i : i+2]))
	i += 2
	if i+extLen > len(rest) {
		return "", nil, false, nil
	}
	// See parseCertTLS12 for why a successful x509 parse is required here.
	c, perr := x509.ParseCertificate(certDER)
	if perr != nil {
		return "", nil, false, nil
	}
	h := sha1.Sum(certDER)
	return hex.EncodeToString(h[:]), c, true, nil
}

func md5Hex(s string) string {
	h := md5.Sum([]byte(s))
	return hex.EncodeToString(h[:])
}

// parseServerHello parses a Server Hello handshake message body, returning
// (JA3S MD5, TLS version, cipher suite name, ALPN, error).
// ServerHello: Version(2) Random(32) SessionIDLen(1) SessionID(N) CipherSuite(2) CompressionMethod(1) ExtensionsLen(2) Extensions(N)
func parseServerHello(body []byte) (ja3s string, tlsVer string, cipher string, alpn string, err error) {
	if len(body) < 2+32+1 {
		return "", "", "", "", fmt.Errorf("server hello too short")
	}
	version := binary.BigEndian.Uint16(body[0:2])
	pos := 2 + 32 // skip random
	sidLen := int(body[pos])
	pos += 1 + sidLen
	if pos+3 > len(body) {
		return "", "", "", "", fmt.Errorf("server hello truncated")
	}
	cipherCode := binary.BigEndian.Uint16(body[pos : pos+2])
	pos += 2
	compMethod := body[pos]
	pos += 1

	// Extensions (optional in TLS 1.2, required for some in TLS 1.3)
	var extList, _, _, _, serverALPN string
	if pos+2 <= len(body) {
		extLen := int(binary.BigEndian.Uint16(body[pos : pos+2]))
		pos += 2
		extEnd := pos + extLen
		if extEnd > len(body) {
			extEnd = len(body)
		}
		extList, _, _, _, serverALPN = extractExtensions(body[pos:extEnd])
	}

	tlsVer = tlsVersionString(version)
	cipher = cipherSuiteName(cipherCode)
	alpn = serverALPN

	// JA3S: SSLVersion, CipherSuite, Extensions (no curves/point formats in ServerHello)
	ja3sStr := strings.Join([]string{
		strconv.Itoa(int(version)),
		strconv.Itoa(int(cipherCode)),
		extList,
	}, ",")
	ja3s = md5Hex(ja3sStr)

	_ = compMethod // compression method is always 0 in modern TLS
	return ja3s, tlsVer, cipher, alpn, nil
}

// tlsVersionString converts the 2-byte TLS version to a human-readable string.
func tlsVersionString(v uint16) string {
	switch v {
	case 0x0301:
		return "TLS 1.0"
	case 0x0302:
		return "TLS 1.1"
	case 0x0303:
		return "TLS 1.2"
	case 0x0304:
		return "TLS 1.3"
	case 0x0300:
		return "SSL 3.0"
	default:
		return fmt.Sprintf("0x%04x", v)
	}
}

// cipherSuiteName maps common cipher suite codes to their IETF names.
// Returns a hex string for unrecognised codes.
func cipherSuiteName(code uint16) string {
	names := map[uint16]string{
		0x002f: "TLS_RSA_WITH_AES_128_CBC_SHA",
		0x0035: "TLS_RSA_WITH_AES_256_CBC_SHA",
		0x003c: "TLS_RSA_WITH_AES_128_CBC_SHA256",
		0x003d: "TLS_RSA_WITH_AES_256_CBC_SHA256",
		0x009c: "TLS_RSA_WITH_AES_128_GCM_SHA256",
		0x009d: "TLS_RSA_WITH_AES_256_GCM_SHA384",
		0xc02f: "TLS_ECDHE_RSA_WITH_AES_128_GCM_SHA256",
		0xc030: "TLS_ECDHE_RSA_WITH_AES_256_GCM_SHA384",
		0xc02b: "TLS_ECDHE_ECDSA_WITH_AES_128_GCM_SHA256",
		0xc02c: "TLS_ECDHE_ECDSA_WITH_AES_256_GCM_SHA384",
		0xcca9: "TLS_ECDHE_ECDSA_WITH_CHACHA20_POLY1305_SHA256",
		0xcca8: "TLS_ECDHE_RSA_WITH_CHACHA20_POLY1305_SHA256",
		0x1301: "TLS_AES_128_GCM_SHA256",
		0x1302: "TLS_AES_256_GCM_SHA384",
		0x1303: "TLS_CHACHA20_POLY1305_SHA256",
	}
	if name, ok := names[code]; ok {
		return name
	}
	return fmt.Sprintf("0x%04x", code)
}

// certSubjectCN extracts the Common Name from a certificate's Subject.
func certSubjectCN(cert *x509.Certificate) string {
	if cert == nil {
		return ""
	}
	for _, attr := range cert.Subject.Names {
		if attr.Type.Equal([]int{2, 5, 4, 3}) { // OID for commonName
			if s, ok := attr.Value.(string); ok {
				return s
			}
			break // non-string CN (malformed/exotic ASN.1) — fall through to full DN
		}
	}
	if len(cert.Subject.Names) == 0 && cert.Subject.CommonName != "" {
		return cert.Subject.CommonName
	}
	return cert.Subject.String()
}

// certIssuerCN extracts the Common Name from a certificate's Issuer.
func certIssuerCN(cert *x509.Certificate) string {
	if cert == nil {
		return ""
	}
	for _, attr := range cert.Issuer.Names {
		if attr.Type.Equal([]int{2, 5, 4, 3}) { // OID for commonName
			if s, ok := attr.Value.(string); ok {
				return s
			}
			break
		}
	}
	if len(cert.Issuer.Names) == 0 && cert.Issuer.CommonName != "" {
		return cert.Issuer.CommonName
	}
	return cert.Issuer.String()
}

// certIsSelfSigned reports whether cert's Subject and Issuer DNs are
// byte-identical (the standard heuristic for self-signed certificates,
// used ahead of/without a full signature check). Comparing raw DER DNs
// avoids false positives from certSubjectCN/certIssuerCN's CN-only
// comparison, which would incorrectly flag two *different* certs that
// both lack a CN (common on modern SAN-only certs) as self-signed.
func certIsSelfSigned(cert *x509.Certificate) bool {
	if cert == nil {
		return false
	}
	return bytes.Equal(cert.RawSubject, cert.RawIssuer)
}
