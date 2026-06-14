package intel

import "testing"

// IterNdpiRisks must visit exactly the bits set in the risk mask, in
// ascending bit order, and look up the right rule names.
func TestIterNdpiRisks_KnownBits(t *testing.T) {
	// bit 6 = NDPI_TLS_SELFSIGNED_CERTIFICATE (rule 1006, "warning")
	// bit 36 = NDPI_CLEAR_TEXT_CREDENTIALS    (rule 1036, "critical")
	mask := uint64(1)<<6 | uint64(1)<<36

	var got []NdpiRisk
	IterNdpiRisks(mask, func(r NdpiRisk) bool {
		got = append(got, r)
		return true
	})
	if len(got) != 2 {
		t.Fatalf("expected 2 risks, got %d: %+v", len(got), got)
	}
	if got[0].RuleID != 1006 || got[0].RuleName != "ndpi.tls.self_signed_certificate" {
		t.Errorf("first risk wrong: %+v", got[0])
	}
	if got[1].RuleID != 1036 || got[1].RuleName != "ndpi.clear_text_credentials" {
		t.Errorf("second risk wrong: %+v", got[1])
	}
	if got[1].Severity != SeverityCritical {
		t.Errorf("ClearTextCreds should be critical, got %q", got[1].Severity)
	}
}

func TestIterNdpiRisks_EmptyMask(t *testing.T) {
	count := 0
	IterNdpiRisks(0, func(NdpiRisk) bool { count++; return true })
	if count != 0 {
		t.Errorf("empty mask should yield 0 risks, got %d", count)
	}
}

// IterNdpiRisks must skip unknown bits silently (forward-compat with newer
// libndpi that defines more risks than this build of the agent knows).
func TestIterNdpiRisks_UnknownBitsSkipped(t *testing.T) {
	mask := uint64(1) << 62 // far beyond defined risk enum range
	count := 0
	IterNdpiRisks(mask, func(NdpiRisk) bool { count++; return true })
	if count != 0 {
		t.Errorf("unknown bit should be skipped, got %d calls", count)
	}
}

func TestNdpiProto_KnownAndUnknown(t *testing.T) {
	if got := NdpiProto(91); got != "TLS" {
		t.Errorf("NdpiProto(91)=%q want TLS", got)
	}
	if got := NdpiProto(7); got != "HTTP" {
		t.Errorf("NdpiProto(7)=%q want HTTP", got)
	}
	if got := NdpiProto(0); got != "" {
		t.Errorf("NdpiProto(0)=%q want empty string", got)
	}
	// Unknown high id → numeric fallback.
	if got := NdpiProto(65000); got != "65000" {
		t.Errorf("NdpiProto(65000)=%q want numeric fallback", got)
	}
}

func TestNdpiCategory_Known(t *testing.T) {
	// MEDIA = 1 in the libndpi 4.12 enum.
	if got := NdpiCategory(1); got != "MEDIA" {
		t.Errorf("NdpiCategory(1)=%q want MEDIA", got)
	}
}
