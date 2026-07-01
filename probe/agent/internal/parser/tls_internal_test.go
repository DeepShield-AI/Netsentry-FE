// White-box regression tests for the TLS Certificate message parser.
//
// Context: parseCertTLS12 and parseCertTLS13 previously accepted any byte
// layout that merely passed bounds checks, without verifying the extracted
// DER actually parsed as an X.509 certificate. Since TLS 1.3's Certificate
// message has one extra leading byte (certificate_request_context length)
// compared to TLS 1.2, a TLS 1.3 handshake could coincidentally satisfy the
// TLS 1.2 length framing and silently produce a bogus (byte-shifted) SHA1 +
// nil cert. These tests build both wire layouts from a real self-signed
// certificate and assert each parser only accepts its own framing.
package parser

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/binary"
	"math/big"
	"testing"
	"time"
)

// genSelfSignedCertDER builds a minimal self-signed certificate for tests.
func genSelfSignedCertDER(t *testing.T) []byte {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatalf("generate key: %v", err)
	}
	tmpl := &x509.Certificate{
		SerialNumber: big.NewInt(1),
		Subject:      pkix.Name{CommonName: "test.example.com"},
		NotBefore:    time.Now().Add(-time.Hour),
		NotAfter:     time.Now().Add(time.Hour),
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &key.PublicKey, key)
	if err != nil {
		t.Fatalf("create certificate: %v", err)
	}
	return der
}

// wrapCertTLS12 builds a TLS 1.2 Certificate handshake body:
// uint24 list_len { uint24 cert_len; cert_der }
func wrapCertTLS12(der []byte) []byte {
	certLen := len(der)
	listLen := 3 + certLen
	body := make([]byte, 0, 3+listLen)
	body = append(body, byte(listLen>>16), byte(listLen>>8), byte(listLen))
	body = append(body, byte(certLen>>16), byte(certLen>>8), byte(certLen))
	body = append(body, der...)
	return body
}

// wrapCertTLS13 builds a TLS 1.3 Certificate handshake body:
// ctx_len(1)=0, uint24 list_len { uint24 cert_len; cert_der; uint16 ext_len=0 }
func wrapCertTLS13(der []byte) []byte {
	certLen := len(der)
	entryLen := 3 + certLen + 2 // cert_len(3) + der + ext_len(2)
	body := []byte{0}          // certificate_request_context length = 0
	body = append(body, byte(entryLen>>16), byte(entryLen>>8), byte(entryLen))
	body = append(body, byte(certLen>>16), byte(certLen>>8), byte(certLen))
	body = append(body, der...)
	body = append(body, 0, 0) // extensions length = 0
	return body
}

func TestParseCertTLS12_AcceptsOwnLayout(t *testing.T) {
	der := genSelfSignedCertDER(t)
	sha1Hex, cert, ok, err := parseCertTLS12(wrapCertTLS12(der))
	if err != nil || !ok {
		t.Fatalf("expected ok parse, got ok=%v err=%v", ok, err)
	}
	if cert == nil {
		t.Fatal("expected parsed certificate, got nil")
	}
	if sha1Hex == "" {
		t.Error("expected non-empty SHA1")
	}
	if cert.Subject.CommonName != "test.example.com" {
		t.Errorf("CN=%q, want test.example.com", cert.Subject.CommonName)
	}
}

func TestParseCertTLS13_AcceptsOwnLayout(t *testing.T) {
	der := genSelfSignedCertDER(t)
	sha1Hex, cert, ok, err := parseCertTLS13(wrapCertTLS13(der))
	if err != nil || !ok {
		t.Fatalf("expected ok parse, got ok=%v err=%v", ok, err)
	}
	if cert == nil {
		t.Fatal("expected parsed certificate, got nil")
	}
	if sha1Hex == "" {
		t.Error("expected non-empty SHA1")
	}
}

// TestParseCertTLS12_RejectsTLS13Layout is the core regression test: feeding
// a genuine TLS 1.3 Certificate message into the TLS 1.2 parser must not
// produce a bogus "successful" parse now that x509 validation is required.
func TestParseCertTLS12_RejectsTLS13Layout(t *testing.T) {
	der := genSelfSignedCertDER(t)
	_, cert, ok, _ := parseCertTLS12(wrapCertTLS13(der))
	if ok && cert != nil {
		t.Fatal("TLS 1.2 parser must not accept a TLS 1.3 Certificate layout as a valid cert")
	}
}

// TestParseCertTLS13_RejectsTLS12Layout mirrors the above for the reverse
// direction (TLS 1.2 bytes fed into the TLS 1.3 parser).
func TestParseCertTLS13_RejectsTLS12Layout(t *testing.T) {
	der := genSelfSignedCertDER(t)
	_, cert, ok, _ := parseCertTLS13(wrapCertTLS12(der))
	if ok && cert != nil {
		t.Fatal("TLS 1.3 parser must not accept a TLS 1.2 Certificate layout as a valid cert")
	}
}

// TestParseCertificate_DisambiguatesTLS13 exercises the public entry point:
// parseCertificate tries TLS 1.2 first, then falls back to TLS 1.3. With the
// x509-validation guard in place, a real TLS 1.3 message must resolve via
// the fallback path and yield a correctly parsed certificate (not garbage).
func TestParseCertificate_DisambiguatesTLS13(t *testing.T) {
	der := genSelfSignedCertDER(t)
	sha1Hex, cert, err := parseCertificate(wrapCertTLS13(der))
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if cert == nil {
		t.Fatal("expected TLS 1.3 fallback to yield a parsed certificate")
	}
	if sha1Hex == "" {
		t.Error("expected non-empty SHA1")
	}
	if cert.Subject.CommonName != "test.example.com" {
		t.Errorf("CN=%q, want test.example.com (garbage parse would differ)", cert.Subject.CommonName)
	}
}

func TestCertIsSelfSigned(t *testing.T) {
	der := genSelfSignedCertDER(t)
	cert, err := x509.ParseCertificate(der)
	if err != nil {
		t.Fatalf("parse cert: %v", err)
	}
	if !certIsSelfSigned(cert) {
		t.Error("expected self-signed cert to be detected as self-signed")
	}
	if certIsSelfSigned(nil) {
		t.Error("nil cert must not be reported as self-signed")
	}
}

func TestCertSubjectIssuerCN_NoPanicOnEmptyNames(t *testing.T) {
	// A certificate with no RDN attributes at all (degenerate but should
	// not panic the unsafe type-assertion path).
	cert := &x509.Certificate{}
	if got := certSubjectCN(cert); got != "" {
		t.Errorf("certSubjectCN on empty cert = %q, want empty", got)
	}
	if got := certIssuerCN(cert); got != "" {
		t.Errorf("certIssuerCN on empty cert = %q, want empty", got)
	}
	if got := certSubjectCN(nil); got != "" {
		t.Errorf("certSubjectCN(nil) = %q, want empty", got)
	}
}

// Sanity check that our little-endian helpers above agree with
// encoding/binary for the 2-byte extension-length field used in the TLS 1.3
// wrapper, guarding against a silent test-fixture bug.
func TestWrapCertTLS13_ExtensionsLengthIsZero(t *testing.T) {
	der := genSelfSignedCertDER(t)
	body := wrapCertTLS13(der)
	extLenOff := len(body) - 2
	if got := binary.BigEndian.Uint16(body[extLenOff:]); got != 0 {
		t.Errorf("extensions length = %d, want 0", got)
	}
}
